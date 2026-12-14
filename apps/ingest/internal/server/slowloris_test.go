package server

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

// Clients that send their body a few bytes at a time must not hold the
// decode slots: with every slot's worth of slow uploads open, another
// project's request still gets in (docs/security-review.md, ingest 2).
func TestSlowUploadsDontTakeTheDecodeSlots(t *testing.T) {
	cfg := testConfig()
	h := newHarness(t, cfg, &memWriter{}, testKeys)
	addr := strings.TrimPrefix(h.url, "http://")
	for range cfg.MaxConcurrent * 2 {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		fmt.Fprintf(c, "POST /api/1/envelope/ HTTP/1.1\r\nHost: x\r\nX-Sentry-Auth: Sentry sentry_key=%s\r\nContent-Length: 100000\r\n\r\n{}", keyA)
	}
	time.Sleep(200 * time.Millisecond) // the slow uploads are being read
	resp := h.do(t, request{project: 2, key: keyB, body: eventEnvelope(simpleEvent)})
	if resp.StatusCode != 200 {
		t.Errorf("a normal request behind %d slow uploads: %d, want 200", cfg.MaxConcurrent*2, resp.StatusCode)
	}
}

// A span item without its segment writes rows, so it costs a token like a
// transaction: free, it would let one key fill the shared buffer
// (docs/security-review.md, ingest 3).
func TestSpanItemsWithoutSegmentCostAToken(t *testing.T) {
	keys := keySource{keyA: {ID: 1, ErrorsPerMinute: 10, TransactionsPerMinute: 1}}
	h := newHarness(t, testConfig(), &memWriter{}, keys)
	now := time.Now().Unix()
	payload := fmt.Sprintf(`{"version":2,"items":[{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"a742618269424ef0","parent_span_id":"b742618269424ef0",`+
		`"name":"q","status":"ok","is_segment":false,"start_timestamp":%d.1,"end_timestamp":%d.3,"attributes":{"sentry.op":{"type":"string","value":"db"},`+
		`"sentry.segment.id":{"type":"string","value":"b742618269424ef0"}}}]}`, now, now)
	body := []byte("{}\n" + `{"type":"span","item_count":1,"content_type":"application/vnd.sentry.items.span.v2+json"}` + "\n" + payload + "\n")
	if got := h.do(t, request{key: keyA, body: body, header: map[string]string{}}).StatusCode; got != 200 {
		t.Fatalf("first: %d", got)
	}
	if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 429 {
		t.Errorf("second, past 1 transaction a minute: %d, want 429", got)
	}
}

// Client reports can't create unlimited keys in client_outcomes: names outside
// the lists of the protocol collapse into one, and quantities saturate
// (docs/security-review.md, ingest 5 and 8).
func TestClientReportsHaveBoundedKeys(t *testing.T) {
	w := &memWriter{}
	h := newHarness(t, testConfig(), w, testKeys)
	var b strings.Builder
	b.WriteString("{}\n")
	for i := range 50 {
		var entries []string
		for j := range 100 {
			entries = append(entries, fmt.Sprintf(`{"reason":"r%d-%d","category":"c%d","quantity":1000000000}`, i, j, j))
		}
		fmt.Fprintf(&b, "{\"type\":\"client_report\"}\n{\"discarded_events\":[%s]}\n", strings.Join(entries, ","))
	}
	fmt.Fprintf(&b, "{\"type\":\"client_report\"}\n{\"discarded_events\":[{\"reason\":\"sample_rate\",\"category\":\"transaction\",\"quantity\":3}]}\n")
	if got := h.do(t, request{project: 2, key: keyB, body: []byte(b.String())}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(context.Background())
	if len(w.out) != 2 {
		t.Errorf("%d keys, want 2: the known pair and one for every unknown name: %v", len(w.out), w.out)
	}
	for k, q := range w.out {
		if k.Category == "transaction" && (k.Reason != "sample_rate" || q != 3) {
			t.Errorf("known names: %+v %d", k, q)
		}
		if k.Category == "other" && (k.Reason != "other" || q <= 0) {
			t.Errorf("unknown names: %+v %d, want other/other and a positive quantity", k, q)
		}
	}
}
