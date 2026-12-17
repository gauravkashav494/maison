package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// localFixture is the agent as the shop software sees it: its local API on dir, and the engine
// syncing dir with a fake EcomVision.
type localFixture struct {
	t      *testing.T
	engine *Engine
	fake   *fakeServer
	dir    string
	api    http.Handler
}

func newLocalFixture(t *testing.T) *localFixture {
	t.Helper()
	fake := &fakeServer{reject: map[string]bool{}, received: map[string][]map[string]any{}, down: map[string]bool{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	dir := t.TempDir()
	clock := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	engine := &Engine{
		API: NewAPI(server.URL, "t"), StatePath: filepath.Join(dir, "state.json"), Version: "v",
		Now: func() time.Time { return clock },
	}
	return &localFixture{t: t, engine: engine, fake: fake, dir: dir, api: localHandler(dir)}
}

// call makes one call to the agent's API as the shop software does.
func (f *localFixture) call(method, path string, body any) (int, map[string]any) {
	f.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, "http://127.0.0.1:8766/ecom/v1/"+path, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	f.api.ServeHTTP(recorder, request)
	var answer map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &answer)
	return recorder.Code, answer
}

func (f *localFixture) post(path string, items ...map[string]any) {
	f.t.Helper()
	if items == nil {
		items = []map[string]any{}
	}
	if code, answer := f.call("POST", path, map[string]any{"items": items}); code != http.StatusAccepted {
		f.t.Fatalf("POST %s: %d %v", path, code, answer)
	}
}

func (f *localFixture) get(path string) []any {
	f.t.Helper()
	code, answer := f.call("GET", path, nil)
	if code != http.StatusOK {
		f.t.Fatalf("GET %s: %d %v", path, code, answer)
	}
	items, _ := answer["items"].([]any)
	return items
}

func readOutbox(t *testing.T, dir, name string) []any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, outboxFolder, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Items []any `json:"items"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	return body.Items
}

func lastReport(t *testing.T, fake *fakeServer) map[string]any {
	t.Helper()
	if len(fake.reports) == 0 {
		t.Fatal("no report was sent")
	}
	return fake.reports[len(fake.reports)-1]
}

func inboxFiles(t *testing.T, dir string) []string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, inboxFolder, "*.json"))
	return files
}

func TestLocalAPIOnlyAnswersProgramsOnThisPC(t *testing.T) {
	f := newLocalFixture(t)
	send := func(method, host, path, contentType, origin, body string) int {
		request := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		recorder := httptest.NewRecorder()
		f.api.ServeHTTP(recorder, request)
		return recorder.Code
	}
	items := `{"items":[]}`

	cases := []struct {
		name                                 string
		method, host, path, ctype, origin, b string
		want                                 int
	}{
		{"health", "GET", "127.0.0.1:8766", "/ecom/v1/health", "", "", "", 200},
		{"localhost by name", "GET", "localhost:8766", "/ecom/v1/orders", "", "", "", 200},
		{"IPv6 loopback", "GET", "[::1]:8766", "/ecom/v1/orders", "", "", "", 200},
		{"a web page", "POST", "127.0.0.1:8766", "/ecom/v1/stock", "application/json", "https://evil.example", items, 403},
		{"another name for this PC (DNS rebinding)", "GET", "evil.example:8766", "/ecom/v1/orders", "", "", "", 403},
		{"a form, not JSON", "POST", "127.0.0.1:8766", "/ecom/v1/stock", "text/plain", "", items, 415},
		{"not a list", "POST", "127.0.0.1:8766", "/ecom/v1/stock", "application/json", "", `{"rows":[]}`, 422},
		{"unknown call", "POST", "127.0.0.1:8766", "/ecom/v1/invoices", "application/json", "", items, 404},
		{"unknown list", "GET", "127.0.0.1:8766", "/ecom/v1/secrets", "", "", "", 404},
		{"outside the prefix", "GET", "127.0.0.1:8766", "/orders", "", "", "", 404},
		{"a get list cannot be posted", "POST", "127.0.0.1:8766", "/ecom/v1/orders", "application/json", "", items, 404},
	}
	for _, c := range cases {
		if got := send(c.method, c.host, c.path, c.ctype, c.origin, c.b); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}

	many := make([]map[string]any, localMaxItems+1)
	for i := range many {
		many[i] = map[string]any{"sku": "X"}
	}
	if code, _ := f.call("POST", "stock", map[string]any{"items": many}); code != 422 {
		t.Errorf("too many items: %d", code)
	}
	if len(inboxFiles(t, f.dir)) != 0 {
		t.Fatal("a refused call was kept")
	}
	// Before the first sync, the lists are empty, not an error.
	if items := f.get("orders"); len(items) != 0 {
		t.Fatalf("orders: %v", items)
	}
}

// The agent has one address, the same on every shop PC, given to the shop software once.
func TestTheAgentHasOneFixedAddress(t *testing.T) {
	if localURL() != "http://127.83.66.1:8766/ecom/v1" || localAddress != "127.83.66.1:8766" {
		t.Fatalf("address: %s %s", localURL(), localAddress)
	}
	if len(extraLocalAddresses) != 2 || extraLocalAddresses[0] != "127.0.0.1:8766" || extraLocalAddresses[1] != "[::1]:8766" {
		t.Fatalf("extra addresses: %v", extraLocalAddresses)
	}
	// Answered under its own name, and the older ones.
	handler := localHandler(t.TempDir())
	for _, host := range []string{"127.83.66.1:8766", "127.0.0.1:8766", "localhost:8766", "[::1]:8766"} {
		request := httptest.NewRequest("GET", "http://"+host+"/ecom/v1/health", nil)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Errorf("%s: %d", host, recorder.Code)
		}
	}
}

// serveAt answers at address with handler until the test ends.
func serveAt(t *testing.T, listener net.Listener, handler http.Handler) {
	t.Helper()
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
}

func answerFrom(t *testing.T, url string) string {
	t.Helper()
	response, err := http.Get(url)
	if err != nil {
		t.Fatalf("%s: %v", url, err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return string(body)
}

// Why the agent has an address of its own: another program on its port, at 127.0.0.1 or on every
// address, neither stops the agent nor gets its calls.
func TestAnotherProgramOnThePortDoesNotStandInTheAgentsWay(t *testing.T) {
	other := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "other program") })
	for _, otherOn := range []string{"127.0.0.1:0", "0.0.0.0:0"} {
		listener, err := net.Listen("tcp", otherOn)
		if err != nil {
			t.Fatal(err)
		}
		serveAt(t, listener, other)
		port := portOf(listener.Addr().String())

		agent, err := net.Listen("tcp", fmt.Sprintf("%s:%d", localHostIP, port))
		if err != nil {
			t.Fatalf("other program on %s: the agent cannot start: %v", otherOn, err)
		}
		serveAt(t, agent, localHandler(t.TempDir()))

		if body := answerFrom(t, fmt.Sprintf("http://%s:%d/ecom/v1/health", localHostIP, port)); !strings.Contains(body, "EcomVision Sync Agent") {
			t.Fatalf("other program on %s: the agent's address answered %q", otherOn, body)
		}
		if body := answerFrom(t, fmt.Sprintf("http://127.0.0.1:%d/", port)); body != "other program" {
			t.Fatalf("other program on %s: 127.0.0.1 answered %q", otherOn, body)
		}
	}
}

// takenPort holds a free 127.0.0.1 port with something that is not the agent, as another program
// would, and returns its address and how to let it go.
func takenPort(t *testing.T) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.NotFoundHandler()}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return listener.Addr().String(), func() { server.Close() }
}

func TestSetupNamesTheProgramOnTheAddressButNotTheAgentItself(t *testing.T) {
	address, release := takenPort(t)

	// The test binary holds it here, so that is the program named.
	if who := addressUser(address); !strings.HasPrefix(who, "agent.test") {
		t.Fatalf("who: %q", who)
	}
	release()
	if who := addressUser(address); who != "" {
		t.Fatalf("a free address: %q", who)
	}
	// Run again where the agent already answers (a reinstall): that is no problem.
	listener, _ := net.Listen("tcp", address)
	agent := &http.Server{Handler: localHandler(t.TempDir())}
	go agent.Serve(listener)
	defer agent.Close()
	if who := addressUser(address); who != "" {
		t.Fatalf("the agent itself: %q", who)
	}
}

func TestTheServiceKeepsTryingATakenAddressAndSaysSoMeanwhile(t *testing.T) {
	saved := localRetry
	localRetry = 50 * time.Millisecond
	t.Cleanup(func() { localRetry = saved })

	address, release := takenPort(t)
	dir := t.TempDir()
	problemFile := filepath.Join(dir, localProblemFile)
	logged := make(chan string, 10)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go keepServing(ctx, address, true, dir, localHandler(dir), func(format string, args ...any) { logged <- fmt.Sprintf(format, args...) })

	waitFor := func(what string, done func() bool) {
		t.Helper()
		for i := 0; i < 100 && !done(); i++ {
			time.Sleep(20 * time.Millisecond)
		}
		if !done() {
			t.Fatalf("never: %s", what)
		}
	}
	waitFor("the problem is written", func() bool { _, err := os.Stat(problemFile); return err == nil })
	data, _ := os.ReadFile(problemFile)
	if !strings.HasPrefix(string(data), "The shop software can't reach the agent. Port 8766 at 127.83.66.1") || !strings.Contains(string(data), "keeps trying") {
		t.Fatalf("problem: %s", data)
	}

	// The other program goes away: the agent takes the address, answers, and the problem is gone.
	release()
	waitFor("the agent answers", func() bool { return agentAnswersAt(address) })
	if _, err := os.Stat(problemFile); !os.IsNotExist(err) {
		t.Fatal("the problem is still there")
	}
	// Logged once when it went wrong and once when it came back, not every minute.
	if first, second := <-logged, <-logged; !strings.Contains(first, "can't reach") || !strings.Contains(second, "again") || len(logged) != 0 {
		t.Fatalf("log: %q, %q, %d more", first, second, len(logged))
	}
}

// An extra address another program has is only logged: the store is not told of a problem.
func TestATakenExtraAddressIsNoProblem(t *testing.T) {
	saved := localRetry
	localRetry = 20 * time.Millisecond
	t.Cleanup(func() { localRetry = saved })

	address, _ := takenPort(t)
	dir := t.TempDir()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { keepServing(ctx, address, false, dir, localHandler(dir), func(string, ...any) {}); close(done) }()
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, localProblemFile)); !os.IsNotExist(err) {
		t.Fatal("a taken extra address was reported as a problem")
	}
	stop()
	<-done
}

// The panel shows when the shop software last called, so a shop whose software never reaches the
// agent is seen from the panel. Setup's own /health check does not count.
func TestTheStorePanelSeesWhenTheShopSoftwareLastCalled(t *testing.T) {
	f := newLocalFixture(t)
	f.get("health")
	cleanRun(t, f.engine, f.fake)
	if _, has := lastReport(t, f.fake)["shop_software_last_call"]; has {
		t.Fatal("reported a call before the shop software made one")
	}

	before := time.Now().Add(-time.Second)
	f.get("orders")
	cleanRun(t, f.engine, f.fake)
	reported, _ := lastReport(t, f.fake)["shop_software_last_call"].(string)
	at, err := time.Parse(time.RFC3339, reported)
	if err != nil || at.Before(before) || at.After(time.Now().Add(time.Second)) {
		t.Fatalf("last call: %q %v", reported, err)
	}

	// Written at most once a minute, however often it calls.
	os.Remove(filepath.Join(f.dir, lastCallFile))
	f.post("stock")
	if _, err := os.Stat(filepath.Join(f.dir, lastCallFile)); !os.IsNotExist(err) {
		t.Fatal("written again within the minute")
	}
}

// The store can let only its billing software call the agent: the list comes with the answer to
// a report, and the service checks each call's program against it.
func TestOnlyTheProgramTheStoreAllowsMayCall(t *testing.T) {
	f := newLocalFixture(t)
	caller := "MSACCESS.EXE"
	saved := whoCalls
	whoCalls = func(string) string { return caller }
	t.Cleanup(func() { whoCalls = saved })

	// Until the store names a program, any program on the PC may call.
	f.post("stock")
	cleanRun(t, f.engine, f.fake)
	if _, err := os.Stat(filepath.Join(f.dir, allowedProgramsFile)); !os.IsNotExist(err) {
		t.Fatal("a list was kept before the store sent one")
	}

	f.fake.allowed = []string{"MSACCESS.EXE"}
	cleanRun(t, f.engine, f.fake)
	if got := allowedPrograms(f.dir); len(got) != 1 || got[0] != "msaccess.exe" {
		t.Fatalf("kept: %v", got)
	}
	f.post("stock") // the billing software, in any case

	caller = "python.exe"
	code, answer := f.call("POST", "stock", map[string]any{"items": []any{}})
	if code != http.StatusForbidden || !strings.Contains(fmt.Sprint(answer["error"]), "came from python.exe") {
		t.Fatalf("another program: %d %v", code, answer)
	}
	if code, _ := f.call("GET", "orders", nil); code != http.StatusForbidden {
		t.Fatalf("another program reading orders: %d", code)
	}
	// /health shows nothing and stays open, for setup's check.
	if code, _ := f.call("GET", "health", nil); code != http.StatusOK {
		t.Fatalf("health: %d", code)
	}
	// A program Windows can't name is refused too.
	caller = ""
	if code, _ := f.call("GET", "orders", nil); code != http.StatusForbidden {
		t.Fatalf("an unnamed program: %d", code)
	}

	// The panel is told which program was refused, so the shop knows what to allow.
	caller = "python.exe"
	refusedNoted.Lock()
	refusedNoted.program = ""
	refusedNoted.Unlock()
	f.call("GET", "orders", nil)
	cleanRun(t, f.engine, f.fake)
	if got := lastReport(t, f.fake)["refused_caller"]; got != "python.exe" {
		t.Fatalf("refused caller reported: %v", got)
	}

	// The store clears the list: any program may call again.
	f.fake.allowed = []string{}
	cleanRun(t, f.engine, f.fake)
	if code, _ := f.call("GET", "orders", nil); code != http.StatusOK {
		t.Fatalf("after clearing: %d", code)
	}
}

// The real lookup: a call over the network stack is traced to the program that made it, here the
// test program itself, over IPv4 and IPv6.
func TestWindowsNamesTheProgramThatCalls(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	self, _ := os.Executable()
	for _, network := range []string{"127.0.0.1:0", "[::1]:0"} {
		listener, err := net.Listen("tcp", network)
		if err != nil {
			t.Logf("%s: %v", network, err)
			continue
		}
		seen := make(chan string, 1)
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen <- callerProgram(r.RemoteAddr) })}
		go server.Serve(listener)
		response, err := http.Get("http://" + listener.Addr().String() + "/")
		if err == nil {
			response.Body.Close()
		}
		server.Close()
		if got := <-seen; !strings.EqualFold(got, filepath.Base(self)) {
			t.Fatalf("%s: caller %q, want %q", network, got, filepath.Base(self))
		}
	}
}

func TestTheStorePanelIsToldWhenTheShopSoftwareCannotReachTheAgent(t *testing.T) {
	f := newLocalFixture(t)
	os.WriteFile(filepath.Join(f.dir, localProblemFile), []byte("The shop software can't reach the agent. Port 8766 is used by xyz.exe."), 0o600)

	_ = f.engine.Run()
	report := lastReport(t, f.fake)
	if report["ok"] != false || !strings.Contains(fmt.Sprint(report["errors"]), "xyz.exe") {
		t.Fatalf("report: %v", report)
	}

	os.Remove(filepath.Join(f.dir, localProblemFile))
	cleanRun(t, f.engine, f.fake)

	// Every report says where the shop software calls the agent, for the panel.
	f.engine.LocalURL = localURL()
	cleanRun(t, f.engine, f.fake)
	if url := lastReport(t, f.fake)["local_api_url"]; url != "http://127.83.66.1:8766/ecom/v1" {
		t.Fatalf("local_api_url: %v", url)
	}
	if _, has := lastReport(t, f.fake)["agent_release"]; has {
		t.Fatal("a build without a release number reports none")
	}

	// And which release and build it is, in words a person reads.
	f.engine.Release, f.engine.Build = "1.4.4", "amd64-win7"
	cleanRun(t, f.engine, f.fake)
	if report := lastReport(t, f.fake); report["agent_release"] != "1.4.4" || report["agent_build"] != "amd64-win7" {
		t.Fatalf("release: %v %v", report["agent_release"], report["agent_build"])
	}
}

func TestWhatTheShopSendsGoesToEcomVisionInEcomVisionsFields(t *testing.T) {
	f := newLocalFixture(t)
	f.post("products",
		map[string]any{"external_id": "1001", "name": "Soap", "brand": "Lux", "mrp": 50, "tax_rate": 18, "hsn_code": "3401",
			"price_incl_tax": 45, "price_excl_tax": 38.135, "sku": "SOAP", "is_active": true, "unit": "pcs"},
		map[string]any{"external_id": "1002", "name": "Tee", "price_incl_tax": 499, "sku": "TEE",
			"variants": []any{map[string]any{"options": map[string]any{"Size": " M "}, "sku": "TEE-M", "price_excl_tax": 475.24}}},
	)
	f.post("stock", map[string]any{"sku": "SOAP", "on_hand": 7.0, "reason": "sale", "note": "Bill 1"})
	f.post("customers", map[string]any{"external_id": "501", "name": "Priya", "phone": "9876543210", "gstin": "X"})
	f.post("order-status", map[string]any{"number": "ME-1", "status": "shipped", "carrier": "DTDC", "tracking_number": "D1"})
	if len(inboxFiles(t, f.dir)) != 4 {
		t.Fatal("each call is kept until the next sync")
	}

	cleanRun(t, f.engine, f.fake)

	products := f.fake.received["/products"]
	if len(products) != 2 {
		t.Fatalf("products: %v", products)
	}
	soap := products[0]
	if soap["compare_at_price"] != 50.0 || soap["price_excl_tax"] != 38.14 || soap["hsn_code"] != "3401" || soap["is_active"] != nil || soap["unit"] != nil {
		t.Fatalf("soap: %v", soap)
	}
	variant := products[1]["variants"].([]any)[0].(map[string]any)
	if variant["sku"] != "TEE-M" || variant["options"].(map[string]any)["Size"] != "M" {
		t.Fatalf("variant: %v", variant)
	}
	stock := f.fake.received["/stock"]
	if len(stock) != 1 || stock[0]["on_hand"] != 7.0 || stock[0]["reason"] != "sale" || stock[0]["note"] != "Bill 1" {
		t.Fatalf("stock: %v", stock)
	}
	if customers := f.fake.received["/customers"]; len(customers) != 1 || customers[0]["gstin"] != nil {
		t.Fatalf("customers: %v", customers)
	}
	if status := f.fake.received["/orders/status"]; len(status) != 1 || status[0]["tracking_number"] != "D1" {
		t.Fatalf("order status: %v", status)
	}
	if len(inboxFiles(t, f.dir)) != 0 {
		t.Fatal("sent calls were kept")
	}

	// The same products again change nothing, so they are not resent; stock always is.
	f.post("products", map[string]any{"external_id": "1001", "name": "Soap", "brand": "Lux", "mrp": 50, "tax_rate": 18, "hsn_code": "3401",
		"price_incl_tax": 45, "price_excl_tax": 38.135, "sku": "SOAP"})
	f.post("stock", map[string]any{"sku": "SOAP", "on_hand": 7.0, "reason": "sale"})
	cleanRun(t, f.engine, f.fake)
	if len(f.fake.received["/products"]) != 2 || len(f.fake.received["/stock"]) != 2 {
		t.Fatalf("resent: %d products, %d stock", len(f.fake.received["/products"]), len(f.fake.received["/stock"]))
	}
}

func TestTheStockGivenWithAProductIsSentOnceEcomVisionHasIt(t *testing.T) {
	f := newLocalFixture(t)
	f.fake.reject["1009"] = true
	f.post("products",
		map[string]any{"external_id": "1001", "name": "Soap", "price_incl_tax": 45, "on_hand": 12.0}, // no SKU
		map[string]any{"external_id": "1002", "name": "Tee", "price_incl_tax": 499, "sku": "TEE", "on_hand": 99.0,
			"variants": []any{
				map[string]any{"options": map[string]any{"Size": "M"}, "sku": "TEE-M", "on_hand": 4.0},
				map[string]any{"options": map[string]any{"Size": "L"}, "sku": "TEE-L"},
			}},
		map[string]any{"external_id": "1003", "name": "Oil", "price_incl_tax": 200, "sku": "OIL"},
		map[string]any{"external_id": "1009", "name": "Bad", "price_incl_tax": 1, "sku": "BAD", "on_hand": 5.0},
	)
	// A stock row may name the item by its own id alone.
	f.post("stock", map[string]any{"item_external_id": "1003", "on_hand": 7.0, "reason": "received"})

	_ = f.engine.Run() // the rejected product is reported, not fatal

	rows := []string{}
	for _, row := range f.fake.received["/stock"] {
		rows = append(rows, fmt.Sprintf("%v|%v|%v|%v", row["external_id"], row["sku"], row["on_hand"], row["reason"]))
	}
	want := []string{"1001|<nil>|12|<nil>", "1002|TEE-M|4|<nil>", "1003|<nil>|7|received"}
	if strings.Join(rows, ",") != strings.Join(want, ",") {
		t.Fatalf("stock: %v", rows)
	}
	for _, product := range f.fake.received["/products"] {
		if _, has := product["on_hand"]; has {
			t.Fatalf("product: %v", product)
		}
	}
}

func TestWebOrdersWaitForTheShopUntilItConfirmsThem(t *testing.T) {
	f := newLocalFixture(t)
	order := webOrder("confirmed")
	order["customer_external_id"] = "501"
	order["shipping_name"] = "Priya"
	order["items"] = []any{map[string]any{"sku": "TEE", "variant_sku": "TEE-M", "product_external_id": "1002", "qty": float64(1), "price": float64(499)}}
	cancelled := webOrder("cancelled")
	cancelled["id"], cancelled["number"] = float64(8), "ME-2"
	f.fake.orders = []map[string]any{order, cancelled}

	cleanRun(t, f.engine, f.fake)

	// ME-2 was cancelled before the shop had it: confirmed by the agent and never offered.
	if len(f.fake.acks) != 1 || f.fake.acks[0]["id"] != 8.0 || f.fake.acks[0]["external_id"] != nil {
		t.Fatalf("acks: %v", f.fake.acks)
	}
	orders := f.get("orders")
	if len(orders) != 1 {
		t.Fatalf("orders: %v", orders)
	}
	got := orders[0].(map[string]any)
	customer := got["customer"].(map[string]any)
	line := got["lines"].([]any)[0].(map[string]any)
	if got["number"] != "ME-1" || got["local_id"] != nil || customer["external_id"] != "501" || line["sku"] != "TEE-M" || line["item_external_id"] != "1002" {
		t.Fatalf("order: %v", got)
	}

	// Not confirmed yet: offered again, not acked.
	cleanRun(t, f.engine, f.fake)
	if len(f.fake.acks) != 2 || len(f.get("orders")) != 1 {
		t.Fatalf("acks %v, orders %v", f.fake.acks, f.get("orders"))
	}

	// The shop saves it as its bill 7001 and confirms, twice (it saw it again before the agent
	// synced); EcomVision now has it, so it is gone. The second confirmation is harmless.
	f.post("orders/received", map[string]any{"number": "ME-1", "local_id": " 7001 "})
	f.post("orders/received", map[string]any{"number": "ME-1", "local_id": "7001"})
	f.fake.orders = nil
	cleanRun(t, f.engine, f.fake)
	last := f.fake.acks[len(f.fake.acks)-1]
	if len(f.fake.acks) != 3 || last["id"] != 7.0 || last["version"] != 1.0 || last["external_id"] != "7001" {
		t.Fatalf("acks: %v", f.fake.acks)
	}
	if counts := lastReport(t, f.fake)["counts"].(map[string]any); counts["confirmed_again.orders"] != 1.0 {
		t.Fatalf("counts: %v", counts)
	}
	if len(f.get("orders")) != 0 {
		t.Fatal("a confirmed order is still offered")
	}
}

func TestProductsAndCustomersMadeOnlineAreOfferedWithTheirOnlineID(t *testing.T) {
	f := newLocalFixture(t)
	f.fake.products = []map[string]any{
		{"id": float64(1), "version": float64(2), "external_id": nil, "name": "Mug", "brand": "Acme",
			"category": "Home", "category_2": "Kitchen", "compare_at_price": 300, "price_incl_tax": 250, "sku": "MUG",
			"variants": []any{map[string]any{"options": map[string]any{"Colour": "Red"}, "sku": "MUG-R", "is_active": true}}},
	}
	f.fake.customers = []map[string]any{
		{"id": float64(4), "version": float64(1), "external_id": nil, "name": "Asha", "email": "asha@example.com", "phone": "9000000000", "is_active": true},
	}

	cleanRun(t, f.engine, f.fake)

	products := f.get("online-products")
	customers := f.get("online-customers")
	if len(products) != 1 || len(customers) != 1 {
		t.Fatalf("products %v, customers %v", products, customers)
	}
	mug := products[0].(map[string]any)
	if mug["online_id"] != 1.0 || mug["mrp"] != 300.0 || mug["category_2"] != "Kitchen" || mug["variants"].([]any)[0].(map[string]any)["sku"] != "MUG-R" {
		t.Fatalf("mug: %v", mug)
	}
	if asha := customers[0].(map[string]any); asha["online_id"] != 4.0 || asha["email"] != "asha@example.com" {
		t.Fatalf("asha: %v", asha)
	}

	f.post("online-products/received", map[string]any{"online_id": 1, "local_id": "1050"})
	f.post("online-customers/received", map[string]any{"online_id": "4", "local_id": "620"})
	f.fake.products, f.fake.customers = []map[string]any{}, []map[string]any{}
	cleanRun(t, f.engine, f.fake)

	acks := []string{}
	for _, ack := range f.fake.acks {
		acks = append(acks, fmt.Sprintf("%v/%v=%v", ack["id"], ack["version"], ack["external_id"]))
	}
	if strings.Join(acks, ",") != "1/2=1050,4/1=620" {
		t.Fatalf("acks: %v", acks)
	}
	if len(f.get("online-products")) != 0 || len(f.get("online-customers")) != 0 {
		t.Fatal("confirmed records are still offered")
	}
}

func TestWhatTheShopSentWaitsWhileEcomVisionCannotBeReached(t *testing.T) {
	f := newLocalFixture(t)
	f.post("stock", map[string]any{"sku": "SOAP", "on_hand": 3})
	f.post("customers", map[string]any{"external_id": "501", "name": "Priya"})
	f.fake.down["/stock"] = true

	if err := f.engine.Run(); err != nil {
		t.Fatal(err)
	}
	// Neither call is lost, and the customers are not sent ahead of the stock.
	if len(inboxFiles(t, f.dir)) != 2 || len(f.fake.received["/customers"]) != 0 {
		t.Fatalf("inbox %v, customers %v", inboxFiles(t, f.dir), f.fake.received["/customers"])
	}
	_, status := f.call("GET", "status", nil)
	if status["ok"] != false || status["last_sync"] != "2026-11-23T15:00:00Z" || len(status["errors"].([]any)) == 0 {
		t.Fatalf("status: %v", status)
	}

	f.fake.down = map[string]bool{}
	cleanRun(t, f.engine, f.fake)
	if len(inboxFiles(t, f.dir)) != 0 || len(f.fake.received["/stock"]) != 1 || len(f.fake.received["/customers"]) != 1 {
		t.Fatalf("not sent once EcomVision was back: %v", f.fake.received)
	}
	if _, status := f.call("GET", "status", nil); status["ok"] != true {
		t.Fatalf("status: %v", status)
	}
}
