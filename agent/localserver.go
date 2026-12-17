package main

// The agent's API for the shop software (docs/LOCAL-API.md). The shop software makes every call:
// it sends its products, stock, customers and fulfilment, gets the web orders and what was made
// on the website, and confirms what it saved. It needs no key: the agent handles every sign-in,
// to EcomVision with its own token.
//
//   POST /ecom/v1/{products|stock|customers|order-status}    {"items": [...]}   saved for the next sync
//   GET  /ecom/v1/{orders|online-products|online-customers}                     waiting for the shop
//   POST /ecom/v1/{orders|online-products|online-customers}/received  {"items": [...]}
//   GET  /ecom/v1/status, /ecom/v1/health
//
// It runs in the service, which never updates itself, so it does as little as it can: it checks
// the call, saves what was posted to the inbox folder and answers GETs from the outbox folder.
// The worker (Engine.Run) does the rest every cycle, and is updated like the rest of the sync.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The agent's address, the same on every shop PC and never changed: the shop software is given
// it once (docs/LOCAL-API.md). It is a loopback address of its own (Windows answers the whole
// 127.x.x.x range on the PC itself) rather than 127.0.0.1, so another program on port 8766 at
// 127.0.0.1, or on all addresses, does not stand in its way: Windows gives a call to this
// address to the program bound to it. Only one that reserves the port on every address
// (SO_EXCLUSIVEADDRUSE) can block it, and then the panel names that program.
const (
	localHostIP = "127.83.66.1"
	localPort   = 8766
)

// localAddress is where the shop software calls the agent.
var localAddress = fmt.Sprintf("%s:%d", localHostIP, localPort)

// extraLocalAddresses are answered too when they are free, for software that calls
// 127.0.0.1:8766 or localhost (agents before 1.4.6 had no address of their own). Nothing is
// reported when another program has them: the address above is the one that counts.
var extraLocalAddresses = []string{fmt.Sprintf("127.0.0.1:%d", localPort), fmt.Sprintf("[::1]:%d", localPort)}

// localURL is the address the shop software calls, as the docs, the registry and the panel show
// it.
func localURL() string {
	return "http://" + localAddress + "/ecom/v1"
}

const (
	localPrefix    = "/ecom/v1/"
	inboxFolder    = "inbox"
	outboxFolder   = "outbox"
	localMaxBytes  = 10 << 20
	localMaxItems  = 1000
	statusFileName = "status"
)

// What the shop software may send: the path, and the inbox name the worker reads it by.
var localPosts = map[string]string{
	"products": "products", "stock": "stock", "customers": "customers", "order-status": "order_status",
	"orders/received": "orders_received", "online-products/received": "online_products_received",
	"online-customers/received": "online_customers_received",
}

// What it may get: the path, and the outbox file the worker writes for it.
var localGets = map[string]string{
	"orders": "orders", "online-products": "online_products", "online-customers": "online_customers",
	statusFileName: statusFileName,
}

func localAnswer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func localRefuse(w http.ResponseWriter, status int, message string) {
	localAnswer(w, status, map[string]any{"error": message})
}

// localHost is whether the call names this PC: a page on the internet can make a browser reach
// 127.0.0.1 under its own name (DNS rebinding), and is refused by this.
func localHost(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	return host == localHostIP || host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// lastCallFile holds when the shop software last called the agent (RFC 3339), written by the
// service and reported by the worker, so the store's panel shows whether the shop software
// really reaches the agent on that PC. /health is left out: setup calls it to check.
const lastCallFile = "shop-software-last-call.txt"

// callMarker writes lastCallFile, at most once a minute however often the shop software calls.
type callMarker struct {
	dir  string
	mu   sync.Mutex
	last time.Time
}

func (m *callMarker) mark() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if now.Sub(m.last) < time.Minute {
		return
	}
	m.last = now
	_ = os.WriteFile(filepath.Join(m.dir, lastCallFile), []byte(now.Format(time.RFC3339)), 0o600)
}

// ---- Which program may call --------------------------------------------------------------------

// allowedProgramsFile lists the programs the store lets call the agent (["msaccess.exe"]), as the
// worker last got it from the store's panel. Missing or empty: any program on this PC may call.
// refusedCallerFile notes the last program refused, for the worker to report, so the panel shows
// which program to allow when the shop software is not the one expected.
const (
	allowedProgramsFile = "allowed-programs.json"
	refusedCallerFile   = "refused-caller.json"
)

// whoCalls names the program behind a connection (callerProgram); tests replace it.
var whoCalls = callerProgram

func allowedPrograms(dir string) []string {
	data, err := os.ReadFile(filepath.Join(dir, allowedProgramsFile))
	if err != nil {
		return nil
	}
	var names []string
	if json.Unmarshal(data, &names) != nil {
		return nil
	}
	return names
}

var refusedNoted struct {
	sync.Mutex
	program string
	at      time.Time
}

// callerRefusal is why the program behind remote may not call, or "" when it may.
func callerRefusal(dir, remote string) string {
	allowed := allowedPrograms(dir)
	if len(allowed) == 0 {
		return ""
	}
	who := whoCalls(remote)
	for _, name := range allowed {
		if who != "" && strings.EqualFold(name, who) {
			return ""
		}
	}
	if who == "" {
		who = "a program Windows could not name"
	}

	// Noted at most once a minute per program, however often it calls.
	refusedNoted.Lock()
	if who != refusedNoted.program || time.Since(refusedNoted.at) >= time.Minute {
		refusedNoted.program, refusedNoted.at = who, time.Now()
		data, _ := json.Marshal(map[string]string{"program": who, "at": time.Now().Format(time.RFC3339)})
		_ = os.WriteFile(filepath.Join(dir, refusedCallerFile), data, 0o600)
	}
	refusedNoted.Unlock()

	return fmt.Sprintf("Only the shop's billing software may call the agent: the store allows %s, and this call came from %s. The store's panel can allow it under Shop software sync.",
		strings.Join(allowed, ", "), who)
}

// localHandler answers the shop software from dir: inbox for what it sends, outbox for what it
// gets.
func localHandler(dir string) http.Handler {
	calls := &callMarker{dir: dir}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only programs on this PC, never a web page: browsers send Origin on the calls a page
		// makes, and the shop software sends none.
		if r.Header.Get("Origin") != "" || !localHost(r.Host) {
			localRefuse(w, http.StatusForbidden, "Only programs on this PC may call the agent")
			return
		}
		if !strings.HasPrefix(r.URL.Path, localPrefix) {
			localRefuse(w, http.StatusNotFound, "Not here: the agent's API is under "+localPrefix)
			return
		}
		path := strings.Trim(strings.TrimPrefix(r.URL.Path, localPrefix), "/")
		if path != "health" {
			// Only the program the store allows, when it named one (callerRefusal). /health
			// stays open: it shows nothing, and setup and the shop software check with it.
			if refusal := callerRefusal(dir, r.RemoteAddr); refusal != "" {
				localRefuse(w, http.StatusForbidden, refusal)
				return
			}
			calls.mark()
		}

		if r.Method == http.MethodGet {
			if path == "health" {
				localAnswer(w, http.StatusOK, map[string]any{"ok": true, "software": "EcomVision Sync Agent"})
				return
			}
			name, known := localGets[path]
			if !known {
				localRefuse(w, http.StatusNotFound, "No such list: get orders, online-products, online-customers or status")
				return
			}
			data, err := os.ReadFile(filepath.Join(dir, outboxFolder, name+".json"))
			if err != nil {
				// Nothing fetched yet (the agent has not synced since it was installed).
				if name == statusFileName {
					localAnswer(w, http.StatusOK, map[string]any{"last_sync": nil})
				} else {
					localAnswer(w, http.StatusOK, map[string]any{"items": []any{}})
				}
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(data)
			return
		}

		name, known := localPosts[path]
		if r.Method != http.MethodPost || !known {
			localRefuse(w, http.StatusNotFound, "No such call: see docs/LOCAL-API.md")
			return
		}
		// A browser form cannot send JSON, so this also keeps web pages out.
		if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
			localRefuse(w, http.StatusUnsupportedMediaType, "Send JSON with Content-Type: application/json")
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, localMaxBytes+1))
		if err != nil || len(body) > localMaxBytes {
			localRefuse(w, http.StatusRequestEntityTooLarge, "At most 10 MB a call")
			return
		}
		var request struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(body, &request); err != nil || request.Items == nil {
			localRefuse(w, http.StatusUnprocessableEntity, `Send JSON: {"items": [ ... ]}`)
			return
		}
		if len(request.Items) > localMaxItems {
			localRefuse(w, http.StatusUnprocessableEntity, fmt.Sprintf("At most %d items a call", localMaxItems))
			return
		}
		if err := saveToInbox(dir, name, request.Items); err != nil {
			localRefuse(w, http.StatusInternalServerError, "The agent could not save it: "+err.Error())
			return
		}
		localAnswer(w, http.StatusAccepted, map[string]any{"result": "accepted", "items": len(request.Items)})
	})
}

// saveToInbox keeps one call as its own file, written whole before it is named .json, so the
// worker never reads half of one. Names sort in arrival order.
func saveToInbox(dir, name string, items []map[string]any) error {
	folder := filepath.Join(dir, inboxFolder)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(map[string]any{"list": name, "items": items})
	if err != nil {
		return err
	}
	file := filepath.Join(folder, fmt.Sprintf("%020d-%s", time.Now().UnixNano(), name))
	if err := os.WriteFile(file+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file+".json")
}

// ---- When another program has the port ---------------------------------------------------------

// localProblemFile is written by the service while the shop software can't reach it, and read by
// the worker, which reports it so the store's panel shows the problem. It is removed once the
// agent answers again.
const localProblemFile = "local-api-problem.txt"

// localRetry is how long the service waits before trying a taken port again.
var localRetry = time.Minute

// addressTakenMessage says which program holds the agent's address, for the person to close it,
// and then what happens next.
func addressTakenMessage(next string) string {
	who := programOnPort(localPort)
	if who == "" {
		who = "another program"
	}
	return fmt.Sprintf("Port %d at %s on this PC is held by %s, and the shop software reaches the agent there. Close %s or move it to another port; %s", localPort, localHostIP, who, who, next)
}

// agentAnswersAt is whether an EcomVision agent already answers at address, as when setup is run
// again on a PC that has one.
func agentAnswersAt(address string) bool {
	client := http.Client{Timeout: 3 * time.Second}
	response, err := client.Get("http://" + address + localPrefix + "health")
	if err != nil {
		return false
	}
	defer response.Body.Close()
	var health struct {
		Software string `json:"software"`
	}
	return json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&health) == nil && health.Software == "EcomVision Sync Agent"
}

// addressUser names who keeps the agent from its address, for setup: "" when it is free or this
// agent already has it (setup run again), else the program ("xyz.exe", or "another program").
func addressUser(address string) string {
	listener, err := net.Listen("tcp", address)
	if err == nil {
		listener.Close()
		return ""
	}
	if agentAnswersAt(address) {
		return ""
	}
	if who := programOnPort(portOf(address)); who != "" {
		return who
	}
	return "another program"
}

func portOf(address string) int {
	_, port, _ := net.SplitHostPort(address)
	number := 0
	fmt.Sscan(port, &number)
	return number
}

// serveLocal answers the shop software at localAddress, and at extraLocalAddresses when they are
// free, until ctx ends.
func serveLocal(ctx context.Context, dir string, handler http.Handler, logf func(string, ...any)) {
	for _, address := range extraLocalAddresses {
		go keepServing(ctx, address, false, dir, handler, logf)
	}
	keepServing(ctx, localAddress, true, dir, handler, logf)
}

// keepServing answers the shop software at address until ctx ends. When the address is taken it
// tries again every localRetry. For the main address (localAddress) it leaves localProblemFile in
// dir meanwhile, so the worker reports it; an extra one is only logged. Each change is logged
// once.
func keepServing(ctx context.Context, address string, main bool, dir string, handler http.Handler, logf func(string, ...any)) {
	failing := false
	for {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			if main {
				message := "The shop software can't reach the agent. " + addressTakenMessage("the agent keeps trying every minute.")
				_ = os.WriteFile(filepath.Join(dir, localProblemFile), []byte(message), 0o600)
				if !failing {
					logf("%s", message)
				}
			} else if !failing {
				// Another program on 127.0.0.1:8766, or IPv6 turned off: the agent's own address
				// still answers.
				logf("the agent is not also on %s (%v); it answers at %s", address, err, localURL())
			}
			failing = true
			select {
			case <-ctx.Done():
				return
			case <-time.After(localRetry):
			}
			continue
		}

		if main {
			_ = os.Remove(filepath.Join(dir, localProblemFile))
		}
		if failing {
			logf("the agent answers on %s again", address)
		}
		failing = false

		server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
		stopped := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				server.Close()
			case <-stopped:
			}
		}()
		err = server.Serve(listener)
		close(stopped)
		if ctx.Err() != nil {
			return
		}
		logf("the agent's API on %s stopped (%v); starting it again", address, err)
	}
}

// writeOutbox replaces one file the shop software gets, whole, so a GET never reads half of it.
func writeOutbox(dir, name string, body any) error {
	folder := filepath.Join(dir, outboxFolder)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	file := filepath.Join(folder, name+".json")
	if err := os.WriteFile(file+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}
