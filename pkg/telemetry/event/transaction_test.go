package event

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"ronda/telemetry/envelope"
)

type fixtureItem struct {
	payload    []byte
	sampleRate string
}

// fixtureItems returns the payloads of one item type in the promoted
// fixtures, by file name.
func fixtureItems(t testing.TB, itemType string) map[string]fixtureItem {
	t.Helper()
	files, err := filepath.Glob("../../../fixtures/envelopes/*/*/*.envelope")
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]fixtureItem{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		env, err := envelope.Parse(data, envelope.Limits{MaxItems: 1000, MaxItemSize: 1 << 20})
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for i, it := range env.Items {
			if it.Type == itemType {
				items[fmt.Sprintf("%s/%s#%d", filepath.Base(filepath.Dir(filepath.Dir(f))), filepath.Base(f), i)] = fixtureItem{it.Payload, env.Header.SampleRate()}
			}
		}
	}
	if len(items) == 0 {
		t.Skipf("no %s fixtures", itemType)
	}
	return items
}

func fixtureItem1(t *testing.T, itemType, name string) fixtureItem {
	t.Helper()
	for k, v := range fixtureItems(t, itemType) {
		if strings.Contains(k, "/"+name+"#") {
			return v
		}
	}
	t.Fatalf("no %s item in %s", itemType, name)
	return fixtureItem{}
}

func TestFixtureTransactions(t *testing.T) {
	for name, fi := range fixtureItems(t, "transaction") {
		t.Run(name, func(t *testing.T) {
			tx, err := ParseTransaction(fi.payload, fi.sampleRate, Limits{})
			if err != nil {
				t.Fatal(err)
			}
			if tx.TraceID == [16]byte{} || tx.SegmentID == 0 || tx.Start.IsZero() || tx.Name == "" || tx.Op == "" || tx.SampleRate <= 0 {
				t.Errorf("incomplete transaction: %+v", tx)
			}
			if strings.Contains(string(tx.Payload), `"spans"`) || !json.Valid(tx.Payload) {
				t.Error("payload carries the spans or is not JSON")
			}
			for _, s := range tx.Spans {
				if s.SpanID == 0 || s.ParentSpanID == 0 || s.Op == "" || s.SegmentID != tx.SegmentID || s.SegmentOp != tx.Op || s.SampleRate != tx.SampleRate {
					t.Errorf("incomplete span: %+v", s)
				}
			}
		})
	}
}

func TestLaravelTransactionFields(t *testing.T) {
	tx, err := ParseTransaction(fixtureItem1(t, "transaction", "cache-keys-transaction.envelope").payload, "1", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if tx.Name != "/scenarios/cache-keys" || tx.Source != "route" && tx.Source != "url" || tx.Op != "http.server" || tx.Status != "ok" ||
		tx.HTTPMethod != "GET" || tx.HTTPStatus != 200 || tx.Environment != "sandbox" || tx.DurationMS <= 0 || tx.SampleRate != 1 {
		t.Errorf("transaction: %+v", tx)
	}
	descriptions := map[string]bool{}
	hits := 0
	for _, s := range tx.Spans {
		descriptions[s.Description] = true
		if s.CacheHit != nil && *s.CacheHit {
			hits++
		}
	}
	for _, want := range []string{"user:{id}:profile", "post:{id}:views", "report:{date}:totals"} {
		if !descriptions[want] {
			t.Errorf("no cache span %q in %v", want, descriptions)
		}
	}
	if hits != 1 {
		t.Errorf("cache hits: %d, want 1", hits)
	}
}

func TestLaravelHTTPClientIDsShareAGroup(t *testing.T) {
	var groups = map[int64]string{}
	for name, fi := range fixtureItems(t, "transaction") {
		if !strings.Contains(name, "http-client-ids") {
			continue
		}
		tx, err := ParseTransaction(fi.payload, fi.sampleRate, Limits{})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range tx.Spans {
			if s.Op == "http.client" {
				groups[s.GroupHash] = s.Description
			}
		}
	}
	if len(groups) != 1 {
		t.Errorf("http.client groups: %v, want one", groups)
	}
}

func TestLaravelNPlusOneRepeatsAGroup(t *testing.T) {
	tx, err := ParseTransaction(fixtureItem1(t, "transaction", "n-plus-one-transaction.envelope").payload, "1", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[int64]int{}
	for _, s := range tx.Spans {
		if s.Op == "db.sql.query" {
			counts[s.GroupHash]++
		}
	}
	most := 0
	for _, n := range counts {
		most = max(most, n)
	}
	if most < 12 {
		t.Errorf("most repeated query: %d times, want at least 12 (one per author)", most)
	}
}

func TestRepeatsCountQueriesOfAStaticTransaction(t *testing.T) {
	tx, err := ParseTransaction(fixtureItem1(t, "transaction", "n-plus-one-transaction.envelope").payload, "1", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	// The posts of each of the 12 authors, and the session read twice.
	i := slices.IndexFunc(tx.Repeats, func(r Repeat) bool { return r.Count == 12 })
	if len(tx.Repeats) != 2 || i < 0 {
		t.Fatalf("repeats = %+v, want a group run 12 times and one twice", tx.Repeats)
	}
	var sum float64
	for _, s := range tx.Spans {
		if s.GroupHash == tx.Repeats[i].GroupHash {
			sum += s.DurationMS
		}
	}
	if sum != tx.Repeats[i].TotalDurationMS {
		t.Errorf("total duration %v, want %v", tx.Repeats[i].TotalDurationMS, sum)
	}

	tx, err = ParseTransaction(fixtureItem1(t, "transaction", "queries-transaction.envelope").payload, "1", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range tx.Repeats {
		if r.Count >= 5 {
			t.Errorf("queries: %+v is over the default threshold", r)
		}
	}
}

func TestQueueJobTransaction(t *testing.T) {
	tx, err := ParseTransaction(fixtureItem1(t, "transaction", "queue-job-failed-transaction-queue.process-retry1.envelope").payload, "", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if tx.Op != "queue.process" || tx.Status != "internal_error" || tx.HTTPStatus != 0 {
		t.Errorf("queue transaction: %+v", tx)
	}
}

func TestSampleRate(t *testing.T) {
	tests := map[string]float64{"0.25": 0.25, "1": 1, "": 1, "0": 1, "-1": 1, "1.5": 1, "NaN": 1, "abc": 1, " 0.5 ": 0.5}
	for in, want := range tests {
		if got := SampleRate(in); got != want {
			t.Errorf("SampleRate(%q) = %v, want %v", in, got, want)
		}
	}
	tx, err := ParseTransaction(fixtureItem1(t, "transaction", "sample-rate-transaction.envelope").payload, "0.25", Limits{})
	if err != nil || tx.SampleRate != 0.25 {
		t.Fatalf("DSC sample rate: %v %v", tx, err)
	}
	payload := `{"start_timestamp":1796816754.1,"timestamp":1796816754.2,"transaction":"t","contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"b742618269424ef0","op":"x","data":{"sentry.sample_rate":0.5}}}}`
	if tx, err := ParseTransaction([]byte(payload), "", Limits{}); err != nil || tx.SampleRate != 0.5 {
		t.Fatalf("trace sample rate: %v %v", tx, err)
	}
	if tx, err := ParseTransaction([]byte(payload), "0.1", Limits{}); err != nil || tx.SampleRate != 0.1 {
		t.Fatalf("the DSC comes first: %v %v", tx, err)
	}
}

func TestTransactionKeepsTheSlowestSpans(t *testing.T) {
	var spans []string
	for i := range 1500 {
		spans = append(spans, fmt.Sprintf(`{"span_id":"%016x","parent_span_id":"b742618269424ef0","op":"db.sql.query","description":"select %d","start_timestamp":1796816754,"timestamp":%d.%03d}`, i+1, i, 1796816754+i/1000, i%1000))
	}
	spans = append(spans, `"not a span"`, `{"op":"x","start_timestamp":1796816754,"timestamp":1796816755}`)
	payload := `{"start_timestamp":1796816754,"timestamp":1796816756,"transaction":"t","contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"b742618269424ef0","op":"x"}},"spans":[` + strings.Join(spans, ",") + `]}`
	tx, err := ParseTransaction([]byte(payload), "", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tx.Spans) != 1000 || tx.SpansDropped != 502 {
		t.Fatalf("kept %d, dropped %d; want 1000 and 502", len(tx.Spans), tx.SpansDropped)
	}
	for _, s := range tx.Spans {
		if s.DurationMS < 500 {
			t.Fatalf("kept a fast span: %v ms", s.DurationMS)
		}
	}
}

func TestParseTransactionRejects(t *testing.T) {
	for _, p := range []string{
		`{}`,
		`{"timestamp":1796816754,"contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2"}}}`,
		`{"timestamp":1796816754,"contexts":{"trace":{"trace_id":"zz","span_id":"b742618269424ef0"}}}`,
		`{"contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"b742618269424ef0"}}}`,
		`[]`,
	} {
		if _, err := ParseTransaction([]byte(p), "", Limits{}); err == nil {
			t.Errorf("accepted %s", p)
		}
	}
}

func TestTransactionScrubbing(t *testing.T) {
	payload := `{"timestamp":1796816754,"transaction":"/users/42/edit","transaction_info":{"source":"url"},"request":{"url":"https://x.test/a?token=s3cret","headers":{"Authorization":"Bearer s3cret"}},
		"contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"b742618269424ef0","op":"pageload"}},"user":{"id":"7","password":"s3cret"}}`
	tx, err := ParseTransaction([]byte(payload), "", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(tx.Payload), "s3cret") || strings.Contains(string(tx.User), "s3cret") {
		t.Errorf("secret survived: %s %s", tx.Payload, tx.User)
	}
	if tx.Name != "/users/{id}/edit" {
		t.Errorf("url name not normalized: %q", tx.Name)
	}
}

func TestFixtureSpans(t *testing.T) {
	var txs, spans int
	for name, fi := range fixtureItems(t, "span") {
		t.Run(name, func(t *testing.T) {
			tt, ss, dropped, err := ParseSpans(fi.payload, fi.sampleRate, Limits{})
			if err != nil {
				t.Fatal(err)
			}
			if dropped != 0 {
				t.Errorf("dropped %d valid spans", dropped)
			}
			for _, tx := range tt {
				if tx.TraceID == [16]byte{} || tx.SegmentID == 0 || tx.Name == "" || tx.Op == "" || !json.Valid(tx.Payload) {
					t.Errorf("incomplete segment: %+v", tx)
				}
			}
			for _, s := range ss {
				if s.SpanID == 0 || s.SegmentID == 0 || s.Op == "" || s.SampleRate <= 0 {
					t.Errorf("incomplete span: %+v", s)
				}
			}
			txs += len(tt)
			spans += len(ss)
		})
	}
	if txs == 0 || spans == 0 {
		t.Errorf("segments %d, spans %d", txs, spans)
	}
}

func TestStreamedFetchSpansHaveTheirPath(t *testing.T) {
	_, spans, _, err := ParseSpans(fixtureItem1(t, "span", "fetch-stream-span.envelope").payload, "1", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, s := range spans {
		if s.Op == "http.client" {
			found = append(found, s.Description)
		}
	}
	if len(found) != 2 {
		t.Fatalf("http.client spans: %q", found)
	}
	for _, d := range found {
		if !strings.HasPrefix(d, "GET ") || !strings.Contains(d, "/api/items/{id}.json") {
			t.Errorf("description %q has no normalized path", d)
		}
	}
}

func TestSpanWithoutItsSegment(t *testing.T) {
	payload := `{"version":2,"items":[{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"a742618269424ef0","parent_span_id":"b742618269424ef0","name":"select 1","status":"ok","is_segment":false,
		"start_timestamp":1796816754.1,"end_timestamp":1796816754.3,"attributes":{"sentry.op":{"type":"string","value":"db"},"sentry.segment.id":{"type":"string","value":"b742618269424ef0"},"sentry.segment.name":{"type":"string","value":"/home"}}}]}`
	txs, spans, dropped, err := ParseSpans([]byte(payload), "", Limits{})
	if err != nil || len(txs) != 0 || len(spans) != 1 || dropped != 0 {
		t.Fatalf("txs %d, spans %d, dropped %d, err %v", len(txs), len(spans), dropped, err)
	}
	s := spans[0]
	if s.SegmentID != 0xb742618269424ef0 || s.SegmentName != "/home" || s.SegmentOp != "" || s.Description != "select ?" {
		t.Errorf("span: %+v", s)
	}
	orphan := strings.Replace(payload, `"sentry.segment.id"`, `"other"`, 1)
	if _, spans, dropped, _ := ParseSpans([]byte(orphan), "", Limits{}); len(spans) != 0 || dropped != 1 {
		t.Errorf("a span without a segment id: kept %d, dropped %d", len(spans), dropped)
	}
	if _, _, _, err := ParseSpans([]byte(`{"version":1,"items":[]}`), "", Limits{}); err == nil {
		t.Error("accepted a version 1 span item")
	}
}

func FuzzParseTransaction(f *testing.F) {
	for _, fi := range fixtureItems(f, "transaction") {
		f.Add(fi.payload)
	}
	f.Add([]byte(`{"timestamp":"2026-12-09T10:00:00Z","contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"b742618269424ef0"}},"spans":[{"span_id":"a742618269424ef0","start_timestamp":-1},{"span_id":"x"}]}`))
	f.Fuzz(func(t *testing.T, payload []byte) {
		tx, err := ParseTransaction(payload, "", Limits{MaxSpans: 50})
		if err != nil {
			return
		}
		if !json.Valid(tx.Payload) || len(tx.Spans) > 50 || tx.SpansDropped < 0 || !(tx.SampleRate > 0 && tx.SampleRate <= 1) || !utf8.ValidString(tx.Name) {
			t.Fatalf("bad transaction: %+v", tx)
		}
		for _, s := range tx.Spans {
			if s.SpanID == 0 || s.GroupHash == 0 || len(s.Description) > 4<<10 || !utf8.ValidString(s.Description) {
				t.Fatalf("bad span: %+v", s)
			}
		}
		total := 0
		for _, r := range tx.Repeats {
			if r.Count < 2 || r.GroupHash == 0 {
				t.Fatalf("bad repeat: %+v", r)
			}
			total += r.Count
		}
		if total > len(tx.Spans) {
			t.Fatalf("%d repeats from %d spans", total, len(tx.Spans))
		}
	})
}

func TestEventsCarryTheirTraceID(t *testing.T) {
	traced := 0
	for name, fe := range fixtureEvents(t) {
		e, err := Parse(fe.payload, fe.eventID, Limits{})
		if err != nil {
			t.Fatal(err)
		}
		if e.TraceID != [16]byte{} {
			traced++
		} else if strings.HasPrefix(fe.sdk, "sentry.php") {
			t.Errorf("%s: no trace id", name)
		}
	}
	if traced == 0 {
		t.Error("no event with a trace id")
	}
}

func TestFixtureJobs(t *testing.T) {
	tests := []struct {
		fixture string
		retry   int
		status  string
	}{
		{"queue-job-transaction-queue.process.envelope", 0, "ok"},
		{"queue-job-released-transaction-queue.process-retry0.envelope", 0, "ok"},
		{"queue-job-released-transaction-queue.process-retry1.envelope", 1, "ok"},
		{"queue-job-failed-transaction-queue.process-retry0.envelope", 0, "internal_error"},
		{"queue-job-failed-transaction-queue.process-retry1.envelope", 1, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			tx, err := ParseTransaction(fixtureItem1(t, "transaction", tt.fixture).payload, "", Limits{})
			if err != nil {
				t.Fatal(err)
			}
			j := tx.Job
			if j == nil || len(j.MessageID) != 36 || j.RetryCount == nil || *j.RetryCount != tt.retry || j.Queue != "default" ||
				j.LatencyMS == nil || *j.LatencyMS <= 0 || *j.LatencyMS > 60_000 || tx.Status != tt.status {
				t.Fatalf("job = %+v, status %q", j, tx.Status)
			}
		})
	}
	first := fixtureItem1(t, "transaction", "queue-job-failed-transaction-queue.process-retry0.envelope")
	second := fixtureItem1(t, "transaction", "queue-job-failed-transaction-queue.process-retry1.envelope")
	a, _ := ParseTransaction(first.payload, "", Limits{})
	b, _ := ParseTransaction(second.payload, "", Limits{})
	if a.Job.MessageID != b.Job.MessageID {
		t.Errorf("attempts of one job have message ids %q and %q", a.Job.MessageID, b.Job.MessageID)
	}

	request, _ := ParseTransaction(fixtureItem1(t, "transaction", "queue-job-transaction-http.server.envelope").payload, "", Limits{})
	if request.Job != nil {
		t.Errorf("an http.server transaction has a job: %+v", request.Job)
	}
}

func TestJobFields(t *testing.T) {
	tx := func(data string) *Job {
		t.Helper()
		x, err := ParseTransaction([]byte(`{"timestamp":1796816768,"transaction":"J","contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2",`+
			`"span_id":"b742618269424ef0","op":"queue.process","data":{`+data+`}}}}`), "", Limits{})
		if err != nil {
			t.Fatal(err)
		}
		return x.Job
	}
	if j := tx(``); j == nil || j.MessageID != "" || j.RetryCount != nil || j.LatencyMS != nil {
		t.Errorf("empty job = %+v", j)
	}
	if j := tx(`"messaging.message.id":42,"messaging.message.retry.count":"3","messaging.message.receive.latency":0.5`); j.MessageID != "42" || *j.RetryCount != 3 || *j.LatencyMS != 500 {
		t.Errorf("job = %+v", j)
	}
	if j := tx(`"messaging.message.id":"` + strings.Repeat("m", 500) + `","messaging.message.retry.count":-1,"messaging.message.receive.latency":-2`); len(j.MessageID) != 100 || j.RetryCount != nil || j.LatencyMS != nil {
		t.Errorf("job = %+v", j)
	}
}

// Values a column or an index would refuse never leave the parser: an HTTP
// status outside 100-599 (http_status is a smallint), a user id longer than
// the index of the user filter holds (docs/security-review.md, ingest 1).
func TestTransactionValuesFitTheirColumns(t *testing.T) {
	long := strings.Repeat("x", 4000)
	payload := `{"timestamp":1796816754,"start_timestamp":1796816753,"transaction":"/a",
		"contexts":{"trace":{"trace_id":"551a2d277976493292612be7aaaef7a2","span_id":"b742618269424ef0","op":"http.server",
		"data":{"http.response.status_code":40000}}},"user":{"id":"` + long + `"},
		"spans":[{"span_id":"c742618269424ef0","parent_span_id":"b742618269424ef0","op":"http.client","start_timestamp":1796816753,"timestamp":1796816754,
		"data":{"http.response.status_code":"99"}}]}`
	tx, err := ParseTransaction([]byte(payload), "", DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if tx.HTTPStatus != 0 || tx.Spans[0].HTTPStatus != 0 {
		t.Errorf("http statuses %d and %d, want none", tx.HTTPStatus, tx.Spans[0].HTTPStatus)
	}
	var u struct{ ID string }
	if err := json.Unmarshal(tx.User, &u); err != nil || len(u.ID) > MaxUserID {
		t.Errorf("user id of %d bytes, want at most %d (%v)", len(u.ID), MaxUserID, err)
	}
	ev, err := Parse([]byte(`{"event_id":"551a2d277976493292612be7aaaef7a2","message":"m","user":{"id":"`+long+`"}}`), "", DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(ev.User, &u); err != nil || len(u.ID) > MaxUserID {
		t.Errorf("event user id of %d bytes, want at most %d (%v)", len(u.ID), MaxUserID, err)
	}
}

func TestQuerySpansCarryTheirConnection(t *testing.T) {
	tx, err := ParseTransaction(fixtureItem1(t, "transaction", "n-plus-one-transaction.envelope").payload, "1", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range tx.Spans {
		want := ""
		if strings.HasPrefix(s.Op, "db") {
			want = "sandbox" // the fixture's db.name
		}
		if s.Connection != want {
			t.Errorf("%s span: connection %q, want %q", s.Op, s.Connection, want)
		}
	}
}

func TestUnmatchedRequestsShareARoute(t *testing.T) {
	for fixture, status := range map[string]int{"missing-route": 404, "method-not-allowed": 405} {
		fi := fixtureItem1(t, "transaction", fixture+"-transaction.envelope")
		tx, err := ParseTransaction(fi.payload, "1", Limits{})
		if err != nil {
			t.Fatal(err)
		}
		if tx.Name != UnmatchedRoute || tx.Source != "url" || tx.HTTPMethod != "GET" || tx.HTTPStatus != status || tx.SegmentName() != UnmatchedRoute {
			t.Errorf("%s: name %q, source %q, %s %d, segment %q", fixture, tx.Name, tx.Source, tx.HTTPMethod, tx.HTTPStatus, tx.SegmentName())
		}
	}
	// Only a server request: a browser page load named after its URL keeps it.
	var m map[string]any
	if err := json.Unmarshal(fixtureItem1(t, "transaction", "missing-route-transaction.envelope").payload, &m); err != nil {
		t.Fatal(err)
	}
	m["contexts"].(map[string]any)["trace"].(map[string]any)["op"] = "pageload"
	payload, _ := json.Marshal(m)
	tx, err := ParseTransaction(payload, "1", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if tx.Name != "/missing/{id}/page" {
		t.Errorf("page load name %q, want its normalized URL", tx.Name)
	}
}
