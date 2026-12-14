package server

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"

	"ronda/ingest/internal/batch"
	"ronda/ingest/internal/config"
	"ronda/ingest/internal/projects"
	"ronda/ingest/internal/store"
)

const (
	keyA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	keyB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func testConfig() config.Config {
	return config.Config{
		MaxBodyBytes: 1 << 20, MaxDecompressedBytes: 10 << 20, MaxItemBytes: 1 << 20, MaxItems: 100,
		KeyRefresh:    time.Minute,
		FlushInterval: time.Hour, FlushRows: 1000, BufferRows: 10000, BufferBytes: 64 << 20, WriteRetries: 0,
		IPPerMinute: 10000, RateLimitKeys: 1000, MaxConcurrent: 4, MaxSpanGroups: 20000,
	}
}

// keySource serves fixed keys to projects.Cache.
type keySource map[string]store.Project

func (k keySource) Keys(context.Context) (map[string]store.Project, error) { return k, nil }
func (keySource) EventsRetention(context.Context) (time.Duration, error) {
	return 30 * 24 * time.Hour, nil
}

var testKeys = keySource{
	keyA: {ID: 1, ErrorsPerMinute: 10000, TransactionsPerMinute: 10000, AllowedOrigins: []string{"https://shop.example.com"}},
	keyB: {ID: 2, ErrorsPerMinute: 2, TransactionsPerMinute: 10000},
}

// memWriter records batches instead of writing them.
type memWriter struct {
	mu   sync.Mutex
	rows []store.Row
	out  map[store.OutcomeKey]int64
	err  error
}

func (m *memWriter) Write(_ context.Context, rows []store.Row, _ []store.Items, out map[store.OutcomeKey]int64) (store.Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return store.Result{}, m.err
	}
	m.rows = append(m.rows, rows...)
	if m.out == nil {
		m.out = map[store.OutcomeKey]int64{}
	}
	for k, q := range out {
		m.out[k] += q
	}
	return store.Result{Inserted: int64(len(rows))}, nil
}

func (m *memWriter) Ping(context.Context) error { return m.err }

type harness struct {
	srv *Server
	buf *batch.Buffer
	url string
}

func newHarness(t *testing.T, cfg config.Config, w batch.Writer, src keySource) *harness {
	t.Helper()
	keys := &projects.Cache{}
	if err := keys.Load(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	buf := batch.New(w, batch.Options{MaxRows: cfg.BufferRows, MaxBytes: cfg.BufferBytes, FlushRows: cfg.FlushRows,
		Interval: cfg.FlushInterval, Retries: cfg.WriteRetries})
	srv := New(cfg, keys, buf)
	srv.SetReady()
	ts := httptest.NewUnstartedServer(srv.Handler())
	ts.Config = HTTPServer("", srv.Handler())
	ts.Start()
	t.Cleanup(ts.Close)
	return &harness{srv, buf, ts.URL}
}

type request struct {
	project int64
	key     string
	body    []byte
	header  map[string]string
	method  string
	path    string
}

func (h *harness) do(t *testing.T, r request) *http.Response {
	t.Helper()
	if r.method == "" {
		r.method = http.MethodPost
	}
	if r.path == "" {
		r.path = "envelope"
	}
	if r.project == 0 {
		r.project = 1
	}
	req, err := http.NewRequest(r.method, h.url+"/api/"+strconv.FormatInt(r.project, 10)+"/"+r.path+"/", bytes.NewReader(r.body))
	if err != nil {
		t.Fatal(err)
	}
	if r.key != "" {
		req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_client=test/1.0, sentry_key="+r.key)
	}
	for k, v := range r.header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp
}

func eventEnvelope(payload string) []byte {
	return []byte("{}\n{\"type\":\"event\"}\n" + payload + "\n")
}

const simpleEvent = `{"event_id":"0123456789abcdef0123456789abcdef","exception":{"values":[{"type":"E","value":"boom"}]}}`

func TestAuthentication(t *testing.T) {
	h := newHarness(t, testConfig(), &memWriter{}, testKeys)
	body := eventEnvelope(simpleEvent)

	tests := []struct {
		name string
		req  request
		want int
	}{
		{"valid key", request{key: keyA, body: body}, 200},
		{"no key", request{body: body}, 401},
		{"unknown key", request{key: "cccccccccccccccccccccccccccccccc", body: body}, 403},
		{"key of another project", request{project: 2, key: keyA, body: body}, 403},
		{"bad project id", request{project: -1, key: keyA, body: body}, 404},
		{"store endpoint", request{key: keyA, body: []byte(simpleEvent), path: "store"}, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := h.do(t, tt.req).StatusCode; got != tt.want {
				t.Errorf("status %d, want %d", got, tt.want)
			}
		})
	}

	// The key may also come as a query parameter, as browser SDKs send it.
	resp, err := http.Post(h.url+"/api/1/envelope/?sentry_key="+keyA+"&sentry_version=7", "text/plain", bytes.NewReader(body))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("sentry_key parameter: %v %v", resp.StatusCode, err)
	}
}

func TestCORS(t *testing.T) {
	w := &memWriter{}
	h := newHarness(t, testConfig(), w, testKeys)
	body := eventEnvelope(simpleEvent)
	allow := func(r *http.Response) string { return r.Header.Get("Access-Control-Allow-Origin") }
	origin := func(o string) map[string]string { return map[string]string{"Origin": o} }

	if resp := h.do(t, request{key: keyA, body: body, header: origin("https://shop.example.com")}); resp.StatusCode != 200 || allow(resp) != "https://shop.example.com" {
		t.Errorf("allowed origin: %d, header %q", resp.StatusCode, allow(resp))
	}
	if resp := h.do(t, request{key: keyA, body: body, header: origin("https://evil.example.com")}); resp.StatusCode != 403 || allow(resp) != "" {
		t.Errorf("other origin: %d, header %q", resp.StatusCode, allow(resp))
	}
	if resp := h.do(t, request{key: keyA, body: body}); resp.StatusCode != 200 || allow(resp) != "" {
		t.Errorf("no origin (server-side SDK): %d, header %q", resp.StatusCode, allow(resp))
	}
	if resp := h.do(t, request{project: 2, key: keyB, body: body, header: origin("https://shop.example.com")}); resp.StatusCode != 200 || allow(resp) != "" {
		t.Errorf("project without origins: %d, header %q", resp.StatusCode, allow(resp))
	}
	h.buf.Flush(context.Background())
	if len(w.rows) != 3 {
		t.Errorf("%d events buffered, want 3: the refused origin must store nothing", len(w.rows))
	}

	pre := h.do(t, request{method: http.MethodOptions, header: origin("https://shop.example.com")})
	if pre.StatusCode != 204 || allow(pre) != "https://shop.example.com" || pre.Header.Get("Access-Control-Allow-Methods") == "" {
		t.Errorf("preflight: %d %v", pre.StatusCode, pre.Header)
	}
	for name, req := range map[string]request{
		"other origin":     {method: http.MethodOptions, header: origin("https://evil.example.com")},
		"no origins":       {method: http.MethodOptions, project: 2, header: origin("https://shop.example.com")},
		"unknown project":  {method: http.MethodOptions, project: 9, header: origin("https://shop.example.com")},
		"no Origin header": {method: http.MethodOptions},
	} {
		if pre := h.do(t, req); pre.StatusCode != 403 || allow(pre) != "" {
			t.Errorf("preflight, %s: %d, header %q", name, pre.StatusCode, allow(pre))
		}
	}
}

// compress encodes data as an HTTP Content-Encoding would.
func compress(t *testing.T, encoding string, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	var w io.WriteCloser
	switch encoding {
	case "gzip":
		w, _ = gzip.NewWriterLevel(&b, gzip.BestSpeed)
	case "deflate":
		w, _ = zlib.NewWriterLevel(&b, zlib.BestSpeed)
	case "br":
		w = brotli.NewWriterLevel(&b, 1)
	case "zstd":
		w, _ = zstd.NewWriter(&b, zstd.WithEncoderLevel(zstd.SpeedFastest))
	default:
		t.Fatalf("unknown encoding %s", encoding)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestContentEncodings(t *testing.T) {
	w := &memWriter{}
	h := newHarness(t, testConfig(), w, testKeys)
	zeros := make([]byte, 200<<20) // decompresses to 20 times the limit
	for _, enc := range []string{"gzip", "deflate", "br", "zstd"} {
		t.Run(enc, func(t *testing.T) {
			header := map[string]string{"Content-Encoding": enc}
			if got := h.do(t, request{key: keyA, body: compress(t, enc, eventEnvelope(simpleEvent)), header: header}).StatusCode; got != 200 {
				t.Errorf("valid body: %d", got)
			}
			bomb := compress(t, enc, zeros)
			if len(bomb) > 1<<20 {
				t.Fatalf("the bomb is %d bytes compressed, over the body limit", len(bomb))
			}
			if got := h.do(t, request{key: keyA, body: bomb, header: header}).StatusCode; got != 413 {
				t.Errorf("200 MB bomb: %d, want 413", got)
			}
			if got := h.do(t, request{key: keyA, body: []byte("not compressed at all"), header: header}).StatusCode; got != 400 {
				t.Errorf("corrupt body: %d, want 400", got)
			}
		})
	}
	h.buf.Flush(context.Background())
	if len(w.rows) != 4 {
		t.Errorf("%d events buffered, want one per encoding", len(w.rows))
	}
}

func gzipped(t *testing.T, data []byte) []byte {
	var b bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	zw.Write(data)
	zw.Close()
	return b.Bytes()
}

func TestLimits(t *testing.T) {
	w := &memWriter{}
	h := newHarness(t, testConfig(), w, testKeys)

	bomb := gzipped(t, make([]byte, 200<<20)) // 200 MB of zeros in about 200 KB
	frames := make([]string, 10000)
	for i := range frames {
		frames[i] = `{"filename":"/app/x.php","function":"f` + strconv.Itoa(i) + `","in_app":true}`
	}
	manyFrames := `{"event_id":"11111111111111111111111111111111","exception":{"values":[{"type":"E","stacktrace":{"frames":[` + strings.Join(frames, ",") + `]}}]}}`

	tests := []struct {
		name string
		req  request
		want int
	}{
		{"gzip bomb", request{key: keyA, body: bomb, header: map[string]string{"Content-Encoding": "gzip"}}, 413},
		{"compressed body over 1 MB", request{key: keyA, body: bytes.Repeat([]byte("x"), 1<<20+1)}, 413},
		{"item over 1 MB", request{key: keyA, body: eventEnvelope(`{"message":"` + strings.Repeat("x", 1<<20) + `"}`),
			header: map[string]string{"Content-Encoding": "gzip"}}, 413},
		{"deep JSON", request{key: keyA, body: eventEnvelope(strings.Repeat(`{"a":`, 5000) + "1" + strings.Repeat("}", 5000))}, 400},
		{"malformed envelope", request{key: keyA, body: []byte("not an envelope")}, 400},
		{"broken gzip", request{key: keyA, body: []byte("nope"), header: map[string]string{"Content-Encoding": "gzip"}}, 400},
		{"unsupported encoding", request{key: keyA, body: []byte("x"), header: map[string]string{"Content-Encoding": "compress"}}, 415},
		{"10,000 frames", request{key: keyA, body: eventEnvelope(manyFrames)}, 200},
		{"invalid UTF-8", request{key: keyA, body: eventEnvelope(`{"event_id":"22222222222222222222222222222222","message":"bad ` + "\xff\xfe" + `"}`)}, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.req.header["Content-Encoding"] == "gzip" && tt.name != "gzip bomb" && tt.name != "broken gzip" {
				tt.req.body = gzipped(t, tt.req.body)
			}
			if got := h.do(t, tt.req).StatusCode; got != tt.want {
				t.Errorf("status %d, want %d", got, tt.want)
			}
		})
	}

	h.buf.Flush(context.Background())
	if len(w.rows) != 2 {
		t.Fatalf("%d rows buffered, want 2", len(w.rows))
	}
	var payload struct {
		Exception struct {
			Values []struct{ Stacktrace struct{ Frames []any } }
		}
		Message string
	}
	json.Unmarshal(w.rows[0].Payload, &payload)
	if n := len(payload.Exception.Values[0].Stacktrace.Frames); n != 100 {
		t.Errorf("%d frames stored, want 100", n)
	}
	json.Unmarshal(w.rows[1].Payload, &payload)
	if !json.Valid(w.rows[1].Payload) || !strings.HasPrefix(payload.Message, "bad ") {
		t.Errorf("invalid UTF-8 payload: %q", w.rows[1].Payload)
	}

	// Headers beyond MaxHeaderBytes are refused before the handler runs.
	req, _ := http.NewRequest(http.MethodPost, h.url+"/api/1/envelope/", nil)
	req.Header.Set("X-Huge", strings.Repeat("x", 64<<10))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("huge headers: %v %v", resp.StatusCode, err)
	}
}

func TestRateLimitPerProjectAndCategory(t *testing.T) {
	h := newHarness(t, testConfig(), &memWriter{}, testKeys)
	body := eventEnvelope(simpleEvent)
	for i := range 2 {
		if got := h.do(t, request{project: 2, key: keyB, body: body}).StatusCode; got != 200 {
			t.Fatalf("request %d: %d", i, got)
		}
	}
	resp := h.do(t, request{project: 2, key: keyB, body: body})
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "30" ||
		resp.Header.Get("X-Sentry-Rate-Limits") != "30:error:project:project_rate_limit" {
		t.Errorf("third request: %d %v", resp.StatusCode, resp.Header)
	}
	if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 200 {
		t.Errorf("another project was limited: %d", got)
	}
	// A client report has no limit of its own: the envelope passes.
	report := `{"timestamp":"2026-12-09T10:00:00Z","discarded_events":[{"reason":"sample_rate","category":"transaction","quantity":1}]}`
	mixed := []byte("{}\n{\"type\":\"event\"}\n" + simpleEvent + "\n{\"type\":\"client_report\"}\n" + report + "\n")
	if resp := h.do(t, request{project: 2, key: keyB, body: mixed}); resp.StatusCode != 200 ||
		resp.Header.Get("X-Sentry-Rate-Limits") != "30:error:project:project_rate_limit" {
		t.Errorf("limited event with a client report: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestRateLimitPerIPOnlyForBrowsers(t *testing.T) {
	cfg := testConfig()
	cfg.IPPerMinute = 1
	h := newHarness(t, cfg, &memWriter{}, testKeys)
	for i := range 3 {
		if got := h.do(t, request{key: keyA, body: eventEnvelope(simpleEvent)}).StatusCode; got != 200 {
			t.Errorf("server request %d: %d", i, got)
		}
	}
	browser := map[string]string{"Origin": "https://shop.example.com"}
	h.do(t, request{key: keyA, body: eventEnvelope(simpleEvent), header: browser})
	if got := h.do(t, request{key: keyA, body: eventEnvelope(simpleEvent), header: browser}).StatusCode; got != 429 {
		t.Errorf("second browser request from the same IP: %d", got)
	}
}

func TestBufferFullAndDatabaseDown(t *testing.T) {
	cfg := testConfig()
	// A project alone gets three quarters of the buffer: nine events, then 503.
	cfg.BufferRows, cfg.FlushRows = 12, 12
	// A store whose database does not answer: nothing listens on port 1.
	db, err := store.Open(context.Background(), "postgres://ronda_ingest@127.0.0.1:1/ronda?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := newHarness(t, cfg, db, testKeys)
	body := eventEnvelope(simpleEvent)

	for i := range 9 {
		if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 200 {
			t.Fatalf("request %d: %d", i, got)
		}
	}
	if resp := h.do(t, request{key: keyA, body: body}); resp.StatusCode != 503 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("full buffer: %d", resp.StatusCode)
	}

	h.buf.Flush(context.Background()) // fails: the batch is dropped and the buffer is empty again
	if resp := h.do(t, request{key: keyA, body: body}); resp.StatusCode != 503 {
		t.Fatalf("database down: %d, want 503", resp.StatusCode)
	}
	if h.buf.Dropped.Load() != 9 {
		t.Errorf("dropped %d events, want 9", h.buf.Dropped.Load())
	}

	// The outage shows in /healthz, for monitors and the container healthcheck.
	h.srv.SetReady()
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "database unavailable") {
		t.Errorf("healthz with the database down: %d %q", rec.Code, rec.Body.String())
	}
}

func TestConcurrentRequestsAreBounded(t *testing.T) {
	h := newHarness(t, testConfig(), &memWriter{}, testKeys)
	for range cap(h.srv.slots) {
		h.srv.slots <- struct{}{} // requests still decoding
	}
	if resp := h.do(t, request{key: keyA, body: eventEnvelope(simpleEvent)}); resp.StatusCode != 503 {
		t.Errorf("status %d with every slot taken, want 503", resp.StatusCode)
	}
	<-h.srv.slots
	if resp := h.do(t, request{key: keyA, body: eventEnvelope(simpleEvent)}); resp.StatusCode != 200 {
		t.Errorf("status %d with a free slot, want 200", resp.StatusCode)
	}
}

func TestNotReadyUntilStarted(t *testing.T) {
	cfg := testConfig()
	srv := New(cfg, &projects.Cache{}, batch.New(&memWriter{}, batch.Options{MaxRows: 1, MaxBytes: 1, FlushRows: 1, Interval: time.Hour}))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != 503 {
		t.Errorf("healthz before start: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/1/envelope/", nil))
	if rec.Code != 503 {
		t.Errorf("envelope before start: %d", rec.Code)
	}
	srv.SetReady()
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != 200 {
		t.Errorf("healthz after start: %d", rec.Code)
	}
}

func TestEventTime(t *testing.T) {
	srv := New(testConfig(), &projects.Cache{}, nil)
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		ts     time.Time
		wantTS time.Time
	}{
		{"recent", now.Add(-time.Hour), now.Add(-time.Hour)},
		{"missing", time.Time{}, now},
		{"23 hours old", now.Add(-23 * time.Hour), now.Add(-23 * time.Hour)},
		{"two days old", now.Add(-48 * time.Hour), now},
		{"older than retention", now.Add(-31 * 24 * time.Hour), now},
		{"30 seconds ahead", now.Add(30 * time.Second), now.Add(30 * time.Second)},
		{"2 minutes ahead", now.Add(2 * time.Minute), now},
	}
	for _, tt := range tests {
		if got := srv.eventTime(tt.ts, now); !got.Equal(tt.wantTS) {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.wantTS)
		}
	}
}

func TestClientIP(t *testing.T) {
	cfg := testConfig()
	cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	srv := New(cfg, &projects.Cache{}, nil)
	tests := []struct{ remote, xff, want string }{
		{"203.0.113.7:5000", "", "203.0.113.7"},
		{"203.0.113.7:5000", "198.51.100.1", "203.0.113.7"}, // untrusted peer: header ignored
		{"10.0.0.2:5000", "198.51.100.1", "198.51.100.1"},
		{"10.0.0.2:5000", "192.0.2.9, 198.51.100.1, 10.0.0.3", "198.51.100.1"},
		{"10.0.0.2:5000", "garbage", "10.0.0.2"},
	}
	for _, tt := range tests {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.RemoteAddr = tt.remote
		if tt.xff != "" {
			r.Header.Set("X-Forwarded-For", tt.xff)
		}
		if got := srv.clientIP(r); got != tt.want {
			t.Errorf("%s via %q: %s, want %s", tt.remote, tt.xff, got, tt.want)
		}
	}
}

// fixtureFiles returns the promoted envelopes of one SDK directory.
func fixtureFiles(t *testing.T, sdk string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", sdk, "*", "*.envelope"))
	if err != nil || len(files) == 0 {
		t.Skipf("no %s fixtures", sdk)
	}
	return files
}

// readFile reads a file; an envelope comes moved to now (retime), so that
// fixtures recorded on a given day meet the production rules on old rows
// whatever the day the tests run.
func readFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(name, ".envelope") {
		return data
	}
	// The same file in a test is the same envelope: a resend is a retry.
	key := t.Name() + "\x00" + name
	if cached, ok := fixtureCache.Load(key); ok {
		return cached.([]byte)
	}
	data = retime(t, data, time.Now())
	fixtureCache.Store(key, data)
	return data
}

var fixtureCache sync.Map

func TestAnEnvelopeLargerThanTheBufferIsRejectedForGood(t *testing.T) {
	cfg := testConfig()
	cfg.BufferRows = 1500
	w := &memWriter{}
	h := newHarness(t, cfg, w, testKeys)
	start := time.Now().Add(-time.Minute).Unix() // recent: older rows are dropped before the buffer
	spans := make([]string, 1000)
	for i := range spans {
		spans[i] = fmt.Sprintf(`{"span_id":"%016x","op":"db","start_timestamp":%d,"timestamp":%d}`, i+1, start, start+1)
	}
	tx := fmt.Sprintf(`{"timestamp":%d,"start_timestamp":%d,"contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"b742618269424ef0","op":"x"}},"spans":[`, start+1, start) + strings.Join(spans, ",") + `]}`
	body := "{}\n{\"type\":\"event\"}\n" + simpleEvent + "\n{\"type\":\"transaction\"}\n" + tx + "\n{\"type\":\"transaction\"}\n" + tx + "\n"
	if got := h.do(t, request{key: keyA, body: []byte(body)}).StatusCode; got != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413", got)
	}
	h.buf.Flush(context.Background())
	if len(w.rows) != 0 {
		t.Errorf("%d events buffered from a rejected envelope", len(w.rows))
	}
}
