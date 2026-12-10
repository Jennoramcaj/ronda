package envelope

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// productionLimits mirrors docs/architecture.md: 1 MB per item.
var productionLimits = Limits{MaxItems: 1000, MaxItemSize: 1 << 20}

const spanV2ContentType = "application/vnd.sentry.items.span.v2+json"

// TestFixturesMeetPhase0Gate parses every promoted fixture, checks the span
// v2, transaction, check_in and log contracts and checks the fixture gates:
// event, transaction, client_report, check_in and log from sentry-laravel;
// the same plus span v2 from the JavaScript SDK, without check-ins.
func TestFixturesMeetPhase0Gate(t *testing.T) {
	root := filepath.Join("..", "..", "..", "fixtures", "envelopes")

	var files []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".envelope") {
			files = append(files, path)
		}
		return nil
	})
	if len(files) == 0 {
		t.Skipf("no fixtures in %s: the phase 0 gate is not met yet (see fixtures/README.md)", root)
	}

	types := map[string]map[string]bool{"laravel": {}, "javascript": {}}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		env, err := Parse(data, productionLimits)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}

		// The directory holds the SDK name: client_report envelopes from the
		// browser SDK have an empty header, so the recorder took the name
		// from the sentry_client query parameter.
		rel, _ := filepath.Rel(root, f)
		var sdk string
		switch name, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); {
		case name == "sentry.php.laravel":
			sdk = "laravel"
		case strings.HasPrefix(name, "sentry.javascript."):
			sdk = "javascript"
		default:
			continue
		}
		for _, it := range env.Items {
			typ := it.Type
			if it.Type == "span" {
				if err := checkSpanV2(it); err != nil {
					t.Errorf("%s: span item: %v", f, err)
					continue
				}
				typ = "span v2"
			}
			if it.Type == "transaction" {
				if err := checkTransaction(it); err != nil {
					t.Errorf("%s: transaction item: %v", f, err)
				}
			}
			if it.Type == "check_in" {
				if err := checkCheckIn(it); err != nil {
					t.Errorf("%s: check_in item: %v", f, err)
				}
			}
			if it.Type == "log" {
				if err := checkLog(it); err != nil {
					t.Errorf("%s: log item: %v", f, err)
				}
			}
			types[sdk][typ] = true
		}
	}

	want := map[string][]string{
		"laravel":    {"event", "transaction", "client_report", "check_in", "log"},
		"javascript": {"event", "transaction", "span v2", "client_report", "log"},
	}
	for _, sdk := range []string{"laravel", "javascript"} {
		for _, item := range want[sdk] {
			if !types[sdk][item] {
				t.Errorf("no %s item in the %s fixtures", item, sdk)
			}
		}
	}
}

// checkSpanV2 checks the span streaming contract the ingestion will rely on
// (docs/architecture.md, "Due formati per le trace").
func checkSpanV2(it Item) error {
	var h struct {
		ContentType string `json:"content_type"`
		ItemCount   *int   `json:"item_count"`
	}
	if err := json.Unmarshal(it.Header, &h); err != nil {
		return err
	}
	if h.ContentType != spanV2ContentType {
		return fmt.Errorf("content_type %q, want %q", h.ContentType, spanV2ContentType)
	}
	if h.ItemCount == nil {
		return errors.New("header has no item_count")
	}

	var p struct {
		Version *int                         `json:"version"`
		Items   []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return fmt.Errorf("payload is not a JSON object with an items array: %v", err)
	}
	if p.Version == nil || *p.Version != 2 {
		return errors.New("payload version is not 2")
	}
	if len(p.Items) != *h.ItemCount {
		return fmt.Errorf("%d spans in the payload, item_count says %d", len(p.Items), *h.ItemCount)
	}
	for i, span := range p.Items {
		for _, field := range []string{"span_id", "trace_id", "start_timestamp", "end_timestamp"} {
			if v, ok := span[field]; !ok || string(v) == "null" {
				return fmt.Errorf("span %d has no %s", i, field)
			}
		}
	}
	return nil
}

// checkTransaction checks the transaction contract of phase 2: the root span
// in contexts.trace and every child span with the fields a trace needs.
func checkTransaction(it Item) error {
	var p struct {
		Contexts struct {
			Trace map[string]json.RawMessage `json:"trace"`
		} `json:"contexts"`
		Spans []map[string]json.RawMessage `json:"spans"`
	}
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return err
	}
	trace := p.Contexts.Trace
	required := []string{"span_id", "op", "status"}
	// sentry-php leaves status unset on a transaction the app starts by hand
	// (the console-command scenario): parsers must not rely on it.
	if string(trace["op"]) == `"console.command"` {
		required = required[:2]
	}
	for _, field := range required {
		if v, ok := trace[field]; !ok || string(v) == "null" {
			return fmt.Errorf("contexts.trace has no %s", field)
		}
	}
	for i, span := range p.Spans {
		for _, field := range []string{"span_id", "parent_span_id", "op", "start_timestamp", "timestamp"} {
			if v, ok := span[field]; !ok || string(v) == "null" {
				return fmt.Errorf("span %d has no %s", i, field)
			}
		}
	}
	return nil
}

func TestCheckTransaction(t *testing.T) {
	const span = `{"span_id":"b","parent_span_id":"a","op":"db.sql.query","start_timestamp":1,"timestamp":2}`
	for _, tt := range []struct {
		name, payload string
		ok            bool
	}{
		{"valid", `{"contexts":{"trace":{"span_id":"a","op":"http.server","status":"ok"}},"spans":[` + span + `]}`, true},
		{"no status", `{"contexts":{"trace":{"span_id":"a","op":"http.server"}},"spans":[]}`, false},
		{"manual command without status", `{"contexts":{"trace":{"span_id":"a","op":"console.command"}},"spans":[]}`, true},
		{"no span_id", `{"contexts":{"trace":{"op":"http.server","status":"ok"}}}`, false},
		{"span without parent", `{"contexts":{"trace":{"span_id":"a","op":"x","status":"ok"}},"spans":[{"span_id":"b","op":"x","start_timestamp":1,"timestamp":2}]}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkTransaction(Item{Type: "transaction", Payload: []byte(tt.payload)}); (err == nil) != tt.ok {
				t.Fatalf("err = %v, want ok = %v", err, tt.ok)
			}
		})
	}
}

func TestCheckSpanV2(t *testing.T) {
	const header = `{"type":"span","item_count":1,"content_type":"application/vnd.sentry.items.span.v2+json"}`
	const span = `{"span_id":"a","trace_id":"b","start_timestamp":1,"end_timestamp":2}`
	tests := []struct {
		name, header, payload string
		ok                    bool
	}{
		{"valid", header, `{"version":2,"items":[` + span + `]}`, true},
		{"wrong content type", `{"type":"span","item_count":1,"content_type":"application/json"}`, `{"version":2,"items":[` + span + `]}`, false},
		{"no item_count", `{"type":"span","content_type":"application/vnd.sentry.items.span.v2+json"}`, `{"version":2,"items":[` + span + `]}`, false},
		{"version 1", header, `{"version":1,"items":[` + span + `]}`, false},
		{"count mismatch", header, `{"version":2,"items":[` + span + `,` + span + `]}`, false},
		{"missing end_timestamp", header, `{"version":2,"items":[{"span_id":"a","trace_id":"b","start_timestamp":1}]}`, false},
		{"not an object", header, `[` + span + `]`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkSpanV2(Item{Type: "span", Header: json.RawMessage(tt.header), Payload: []byte(tt.payload)})
			if (err == nil) != tt.ok {
				t.Fatalf("err = %v, want ok = %v", err, tt.ok)
			}
		})
	}
}

// checkCheckIn checks the check-in contract of phase 3 (docs/architecture.md,
// "Job, monitor e log"): check_in_id, monitor_slug and status.
func checkCheckIn(it Item) error {
	var c struct {
		CheckInID   string `json:"check_in_id"`
		MonitorSlug string `json:"monitor_slug"`
		Status      string `json:"status"`
	}
	if err := json.Unmarshal(it.Payload, &c); err != nil {
		return err
	}
	if c.CheckInID == "" || c.MonitorSlug == "" || c.Status == "" {
		return fmt.Errorf("check_in_id %q, monitor_slug %q, status %q: all required", c.CheckInID, c.MonitorSlug, c.Status)
	}
	return nil
}

// checkLog checks the log contract of phase 3: a container whose items have
// timestamp, level and body.
func checkLog(it Item) error {
	var p struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return fmt.Errorf("payload is not a JSON object with an items array: %v", err)
	}
	if len(p.Items) == 0 {
		return errors.New("no items")
	}
	for i, l := range p.Items {
		for _, field := range []string{"timestamp", "level", "body"} {
			if _, ok := l[field]; !ok {
				return fmt.Errorf("log %d has no %s", i, field)
			}
		}
	}
	return nil
}
