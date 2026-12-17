package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	batchSize = 500
	maxErrors = 50
)

type agentState struct {
	Sent map[string]map[string]string `json:"sent"`
	// Per feed (orders, products, customers), what the shop software was offered in the outbox,
	// by the key it confirms with (an order's number, else the online id): the feed record and
	// version to acknowledge when it does.
	Waiting map[string]map[string]feedRecord `json:"waiting,omitempty"`
}

type feedRecord struct {
	ID      int64 `json:"id"`
	Version int64 `json:"version"`
}

type result struct {
	Key    any    `json:"key"`
	Result string `json:"result"`
	Error  string `json:"error"`
}

type resultsResponse struct {
	Results []result `json:"results"`
}

// Engine runs one sync cycle between EcomVision (API) and the shop software, which calls the
// agent (localserver.go): it sends what the shop software posted to the inbox, and fills the
// outbox with what is waiting for it. Both folders sit next to StatePath.
type Engine struct {
	API       *API
	StatePath string
	Version   string
	Now       func() time.Time // the agent's clock, for the status it reports; time.Now when nil
	LocalURL  string           // where the shop software calls the agent, reported for the panel
	Release   string           // the release number ("1.4.4"), reported for the panel
	Build     string           // which build: amd64, 386, amd64-win7 or 386-win7

	state  agentState
	errors []string
	counts map[string]int
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (e *Engine) fail(format string, args ...any) {
	if len(e.errors) < maxErrors {
		text := fmt.Sprintf(format, args...)
		if len(text) > 900 {
			text = text[:900]
		}
		e.errors = append(e.errors, text)
	}
}

func (e *Engine) step(name string, work func() error) {
	if err := work(); err != nil {
		e.fail("%s: %v", name, err)
	}
}

// Run performs one cycle and reports the outcome to the server.
func (e *Engine) Run() error {
	e.counts = map[string]int{}
	e.errors = nil
	message := "Sync complete."

	err := e.cycle(&message)
	if err != nil {
		e.fail("%v", err)
		// Unless the cycle said why itself (the shop software did not answer, say).
		if message == "Sync complete." {
			message = "Sync stopped early."
		}
	}

	reportErrors := e.errors
	if reportErrors == nil {
		reportErrors = []string{}
	}
	report := map[string]any{
		"agent_version": e.Version,
		"ok":            len(e.errors) == 0,
		"message":       message,
		"counts":        e.counts,
		"errors":        reportErrors,
	}
	if e.LocalURL != "" {
		report["local_api_url"] = e.LocalURL
	}
	if e.Release != "" {
		report["agent_release"] = e.Release
		report["agent_build"] = e.Build
	}
	// When the shop software last called the agent (localserver.go), for the panel.
	if data, err := os.ReadFile(filepath.Join(e.agentDir(), lastCallFile)); err == nil {
		if at, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data))); err == nil {
			report["shop_software_last_call"] = at.Format(time.RFC3339)
		}
	}
	// The last program refused for not being the one the store allows (localserver.go).
	if data, err := os.ReadFile(filepath.Join(e.agentDir(), refusedCallerFile)); err == nil {
		var refused struct {
			Program string `json:"program"`
			At      string `json:"at"`
		}
		if json.Unmarshal(data, &refused) == nil && refused.Program != "" {
			report["refused_caller"] = refused.Program
			report["refused_caller_at"] = refused.At
		}
	}

	// The answer says which programs the store lets call the agent: kept for the service.
	var answer struct {
		AllowedPrograms *[]string `json:"allowed_programs"`
	}
	reportErr := e.API.Call("POST", "agent/report", report, &answer)
	if reportErr == nil && answer.AllowedPrograms != nil {
		e.keepAllowedPrograms(*answer.AllowedPrograms)
	}
	if err != nil {
		return err
	}
	return reportErr
}

// keepAllowedPrograms writes the store's list for the service to check each call against, whole,
// so a call never reads half of it. An empty list lets any program on this PC call.
func (e *Engine) keepAllowedPrograms(names []string) {
	clean := []string{}
	for _, name := range names {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			clean = append(clean, name)
		}
	}
	data, _ := json.Marshal(clean)
	file := filepath.Join(e.agentDir(), allowedProgramsFile)
	if current, err := os.ReadFile(file); err == nil && string(current) == string(data) {
		return
	}
	if os.WriteFile(file+".tmp", data, 0o600) == nil {
		_ = os.Rename(file+".tmp", file)
	}
}

func (e *Engine) cycle(message *string) error {
	e.readState()
	return e.localCycle(message)
}

// ---- State ------------------------------------------------------------------------------

func (e *Engine) readState() {
	e.state = agentState{Sent: map[string]map[string]string{}}
	if data, err := os.ReadFile(e.StatePath); err == nil {
		_ = json.Unmarshal(data, &e.state)
	}
	if e.state.Sent == nil {
		e.state.Sent = map[string]map[string]string{}
	}
	if e.state.Waiting == nil {
		e.state.Waiting = map[string]map[string]feedRecord{}
	}
}

func (e *Engine) saveState() error {
	data, err := json.Marshal(e.state)
	if err != nil {
		return err
	}
	temporary := e.StatePath + ".new"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, e.StatePath)
}

func hashText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// ---- Values -------------------------------------------------------------------------------

func filled(value any) bool {
	return value != nil && strings.TrimSpace(text(value)) != ""
}

func text(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case []byte:
		return string(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case time.Time:
		return v.Format(time.RFC3339)
	default:
		return fmt.Sprint(v)
	}
}

func number(value any) (float64, error) {
	switch v := value.(type) {
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case int32:
		return float64(v), nil
	case int:
		return float64(v), nil
	default:
		return strconv.ParseFloat(strings.TrimSpace(text(value)), 64)
	}
}

// ---- Local to EcomVision ----------------------------------------------------------------

func apiValue(field string, value any) (any, error) {
	if !filled(value) {
		return nil, nil
	}
	switch field {
	case "price", "price_incl_tax", "price_excl_tax", "compare_at_price", "tax_rate":
		// Rupees and paise (the server keeps two decimals), never below zero.
		parsed, err := number(value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field, err)
		}
		return math.Max(0, math.Round(parsed*100)/100), nil
	case "on_hand":
		parsed, err := number(value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field, err)
		}
		return int64(math.Max(0, math.Round(parsed))), nil
	default:
		return strings.TrimSpace(text(value)), nil
	}
}

func itemHash(item map[string]any) string {
	parts := make([]string, 0, len(item))
	for _, key := range sortedKeys(item) {
		parts = append(parts, key+"="+text(item[key]))
	}
	return hashText(strings.Join(parts, "\n"))
}

// sendBatches posts items to EcomVision in batches and remembers, in sent, each one it accepted.
func (e *Engine) sendBatches(name, endpoint, keyField string, pending []map[string]any, sent map[string]string) error {
	for start := 0; start < len(pending); start += batchSize {
		end := start + batchSize
		if end > len(pending) {
			end = len(pending)
		}
		batch := pending[start:end]

		var response resultsResponse
		if err := e.API.Call("POST", endpoint, map[string]any{"items": batch}, &response); err != nil {
			return err
		}

		accepted := map[string]bool{}
		for _, outcome := range response.Results {
			e.counts[name+"."+outcome.Result]++
			if outcome.Result == "rejected" {
				e.fail("%s %s: %s", name, text(outcome.Key), outcome.Error)
			} else {
				accepted[text(outcome.Key)] = true
			}
		}
		for _, item := range batch {
			if key := text(item[keyField]); accepted[key] {
				sent[key] = itemHash(item)
			}
		}
	}
	return nil
}

// ---- EcomVision to local ----------------------------------------------------------------

// fetchFeed reads every record of a feed that EcomVision has for the shop (changes/{resource}),
// without acknowledging any: a record stays in the feed until the shop software confirms it.
func (e *Engine) fetchFeed(resource string) ([]map[string]any, error) {
	rows := []map[string]any{}
	after := int64(0)
	for {
		var page struct {
			Data    []map[string]any `json:"data"`
			HasMore bool             `json:"has_more"`
		}
		if err := e.API.Call("GET", fmt.Sprintf("changes/%s?limit=100&after_id=%d", resource, after), nil, &page); err != nil {
			return nil, err
		}
		for _, row := range page.Data {
			id, _ := number(row["id"])
			after = int64(id)
			rows = append(rows, row)
		}
		if !page.HasMore || len(page.Data) == 0 {
			return rows, nil
		}
	}
}

// ackFeed tells EcomVision the shop now has these records: each is {id, version, external_id?},
// external_id being the shop software's own id for it.
func (e *Engine) ackFeed(resource string, acks []map[string]any) error {
	for start := 0; start < len(acks); start += batchSize {
		end := start + batchSize
		if end > len(acks) {
			end = len(acks)
		}
		var response resultsResponse
		if err := e.API.Call("POST", "changes/"+resource+"/ack", map[string]any{"items": acks[start:end]}, &response); err != nil {
			return err
		}
		for _, outcome := range response.Results {
			if outcome.Result == "rejected" {
				e.fail("%s confirm %s: %s", resource, text(outcome.Key), outcome.Error)
			}
		}
	}
	return nil
}

func lineSku(line map[string]any) string {
	if filled(line["variant_sku"]) {
		return text(line["variant_sku"])
	}
	return text(line["sku"])
}

func orderLines(order map[string]any) []map[string]any {
	raw, _ := order["items"].([]any)
	lines := make([]map[string]any, 0, len(raw))
	for _, entry := range raw {
		if line, ok := entry.(map[string]any); ok {
			lines = append(lines, line)
		}
	}
	return lines
}
