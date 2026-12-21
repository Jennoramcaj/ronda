package event

import (
	"cmp"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"ronda/telemetry/normalize"
)

// Transaction is one transaction, from a `transaction` item or from the
// segment span of a span v2 item (docs/architecture.md, "Traces and performance").
type Transaction struct {
	Start        time.Time
	DurationMS   float64
	Environment  string
	Release      string
	TraceID      [16]byte
	SegmentID    uint64 // span_id of the root span
	Name         string
	Source       string
	Op           string
	Status       string // "" when the SDK sent none
	HTTPMethod   string
	HTTPStatus   int // 0 when there is none
	SampleRate   float64
	User         json.RawMessage // nil when absent
	Payload      []byte          // the cleaned transaction, without its spans
	Spans        []Span
	SpansDropped int
	Repeats      []Repeat // queries repeated in this transaction, only from a transaction item
	Job          *Job     // the queue job of a queue.process transaction
}

// Job is what a queue.process transaction says of its job: one transaction
// is one attempt (docs/architecture.md, "Jobs, monitors and logs").
type Job struct {
	MessageID  string   // the same in every attempt
	RetryCount *int     // 0 on the first attempt; nil when the SDK sent none
	Queue      string   // "" when absent
	LatencyMS  *float64 // from publishing to this attempt; nil when absent
}

// JobOp is the op of the transactions of queue jobs.
const JobOp = "queue.process"

// jobOf reads the messaging attributes of a queue.process transaction, from
// contexts.trace.data or the segment's attributes.
func jobOf(op string, get func(string) any) *Job {
	if op != JobOp {
		return nil
	}
	j := &Job{
		MessageID: limit(strings.TrimSpace(cleanString(scalarText(get("messaging.message.id")), 1<<10)), 100),
		Queue:     limit(cleanString(str(get("messaging.destination.name")), 1<<10), 200),
	}
	if n, ok := wholeNumber(get("messaging.message.retry.count")); ok && n <= 1e6 {
		j.RetryCount = &n
	}
	if secs, ok := number(get("messaging.message.receive.latency")); ok && secs >= 0 && secs < 1e7 {
		ms := secs * 1000
		j.LatencyMS = &ms
	}
	return j
}

// scalarText reads a string or a number as text.
func scalarText(v any) string {
	if n, ok := v.(json.Number); ok {
		return string(n)
	}
	return str(v)
}

// Repeat is a query group run more than once by one transaction: the N+1
// candidates of docs/architecture.md, "Performance views".
type Repeat struct {
	GroupHash       int64
	Count           int
	TotalDurationMS float64
}

// UnmatchedRoute names every server request that matched no route, which
// sentry-laravel names after its URL, with source "url": a 404, a 405, and
// what global middleware answers before routing (a CORS preflight, the
// maintenance mode's 503). One route in the requests views, its requests
// told apart by their URL.
const UnmatchedRoute = "Unmatched Route"

// routeName is a transaction's name as the views group it: named after its
// URL, a server request matched no route; anything else keeps the URL, normalized.
func routeName(t *Transaction) string {
	switch {
	case t.Source != "url":
		return t.Name
	case t.Op == "http.server":
		return UnmatchedRoute
	}
	return normalize.URL(t.Name)
}

// SegmentName is how the spans and query repeats of a transaction name it:
// for an http.server transaction the method and the name, like a route of
// the transaction aggregates ("GET /users/{id}"), else the name. The
// unmatched route is one segment whatever the method.
func (t *Transaction) SegmentName() string {
	if t.Op == "http.server" && t.HTTPMethod != "" && t.Name != UnmatchedRoute {
		return limit(t.HTTPMethod+" "+t.Name, 500)
	}
	return t.Name
}

// Span is one span below a segment. Its description is only in normalized
// form, as the group it belongs to.
type Span struct {
	Start        time.Time
	DurationMS   float64
	Environment  string
	TraceID      [16]byte
	SegmentID    uint64
	SpanID       uint64
	ParentSpanID uint64
	Op           string
	Description  string // normalized
	Connection   string // a query's database (db.name), part of its group
	GroupHash    int64
	SegmentName  string
	SegmentOp    string // "" when the segment came in another envelope
	SampleRate   float64
	Status       string
	HTTPStatus   int
	CacheHit     *bool
}

// SampleRate reads the sample rate of the envelope header's dynamic sampling
// context, a string. Anything outside (0, 1] is 1, as is an empty value.
func SampleRate(s string) float64 {
	r, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || !(r > 0 && r <= 1) {
		return 1
	}
	return r
}

var errNoSegment = errors.New("transaction: no valid trace_id and span_id in contexts.trace")

// ParseTransaction decodes and cleans a `transaction` item. dscSampleRate is
// trace.sample_rate of the envelope header, or "" when it has none.
func ParseTransaction(payload []byte, dscSampleRate string, lim Limits) (*Transaction, error) {
	lim = lim.withDefaults()
	m, err := decode(payload, lim)
	if err != nil {
		return nil, err
	}
	rawSpans, _ := m["spans"].([]any)
	delete(m, "spans")
	clean(m, lim)

	trace, _ := path(m, "contexts", "trace").(map[string]any)
	data, _ := trace["data"].(map[string]any)
	traceID, okTrace := parseID(str(trace["trace_id"]))
	segmentID, okSegment := parseSpanID(str(trace["span_id"]))
	if !okTrace || !okSegment {
		return nil, errNoSegment
	}
	start, end := timestamp(m["start_timestamp"]), timestamp(m["timestamp"])
	if start.IsZero() {
		start = end
	}
	if start.IsZero() {
		return nil, errors.New("transaction: no timestamp")
	}

	t := &Transaction{
		Start:       start,
		DurationMS:  durationMS(start, end),
		Environment: limit(str(m["environment"]), 200),
		Release:     limit(str(m["release"]), 200),
		TraceID:     traceID,
		SegmentID:   segmentID,
		Name:        limit(str(m["transaction"]), 500),
		Source:      limit(str(path(m, "transaction_info", "source")), 32),
		Op:          limit(str(trace["op"]), 100),
		Status:      limit(str(trace["status"]), 32),
		HTTPMethod:  limit(strings.ToUpper(cmp.Or(str(data["http.request.method"]), str(path(m, "request", "method")))), 16),
		HTTPStatus:  httpStatus(cmp.Or(data["http.response.status_code"], path(m, "tags", "http.status_code"))),
		SampleRate:  sampleRate(dscSampleRate, data["sentry.sample_rate"]),
	}
	t.Name = routeName(t)
	if u, ok := m["user"].(map[string]any); ok && len(u) > 0 {
		t.User = userJSON(u)
	}
	t.Job = jobOf(t.Op, func(k string) any { return data[k] })

	t.Spans, t.SpansDropped = transactionSpans(rawSpans, t, lim)
	t.Repeats = repeats(t.Spans)
	if t.Payload, err = json.Marshal(m); err != nil {
		return nil, err
	}
	return t, nil
}

// transactionSpans reads the child spans of a transaction: past MaxSpans it
// keeps the slowest, and it counts every span it drops, invalid ones too.
func transactionSpans(raw []any, t *Transaction, lim Limits) ([]Span, int) {
	type candidate struct {
		m          map[string]any
		spanID     uint64
		start      time.Time
		durationMS float64
	}
	var spans []candidate
	dropped := 0
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			dropped++
			continue
		}
		spanID, ok := parseSpanID(str(m["span_id"]))
		start, end := timestamp(m["start_timestamp"]), timestamp(m["timestamp"])
		if !ok || start.IsZero() {
			dropped++
			continue
		}
		spans = append(spans, candidate{m, spanID, start, durationMS(start, end)})
	}
	if len(spans) > lim.MaxSpans {
		slices.SortStableFunc(spans, func(a, b candidate) int { return cmp.Compare(b.durationMS, a.durationMS) })
		dropped += len(spans) - lim.MaxSpans
		spans = spans[:lim.MaxSpans]
	}

	out := make([]Span, 0, len(spans))
	for _, c := range spans {
		clean(c.m, lim)
		parent, _ := parseSpanID(str(c.m["parent_span_id"]))
		data, _ := c.m["data"].(map[string]any)
		op := limit(str(c.m["op"]), 100)
		description := str(c.m["description"])
		if description == "" && strings.HasPrefix(op, "cache.") {
			description = cacheKeys(data["cache.key"])
		}
		s := Span{
			Start: c.start, DurationMS: c.durationMS, Environment: t.Environment, TraceID: t.TraceID,
			SegmentID: t.SegmentID, SpanID: c.spanID, ParentSpanID: parent, Op: op,
			SegmentName: t.SegmentName(), SegmentOp: t.Op, SampleRate: t.SampleRate, Status: limit(str(c.m["status"]), 32),
			HTTPStatus: httpStatus(data["http.response.status_code"]),
		}
		s.Description = normalize.Description(op, description)
		s.Connection = connection(op, data["db.name"])
		s.GroupHash = normalize.GroupHash(op, s.Description, s.Connection)
		if hit, ok := data["cache.hit"].(bool); ok && strings.HasPrefix(op, "cache.") {
			s.CacheHit = &hit
		}
		out = append(out, s)
	}
	return out, dropped
}

// repeats counts the query groups among a transaction's spans and keeps
// those run at least twice, ordered by group.
func repeats(spans []Span) []Repeat {
	byGroup := map[int64]*Repeat{}
	for _, s := range spans {
		if !normalize.IsQuery(s.Op) {
			continue
		}
		r := byGroup[s.GroupHash]
		if r == nil {
			r = &Repeat{GroupHash: s.GroupHash}
			byGroup[s.GroupHash] = r
		}
		r.Count++
		r.TotalDurationMS += s.DurationMS
	}
	var out []Repeat
	for _, r := range byGroup {
		if r.Count >= 2 {
			out = append(out, *r)
		}
	}
	slices.SortFunc(out, func(a, b Repeat) int { return cmp.Compare(a.GroupHash, b.GroupHash) })
	return out
}

// sampleRate prefers the envelope's dynamic sampling context, then the
// transaction's own sentry.sample_rate.
func sampleRate(dsc string, fromTrace any) float64 {
	if dsc != "" {
		return SampleRate(dsc)
	}
	switch v := fromTrace.(type) {
	case json.Number:
		return SampleRate(string(v))
	case string:
		return SampleRate(v)
	}
	return 1
}

// parseSpanID reads the 16 hex characters of a span id.
func parseSpanID(s string) (uint64, bool) {
	if len(s) != 16 {
		return 0, false
	}
	var b [8]byte
	if _, err := hex.Decode(b[:], []byte(s)); err != nil {
		return 0, false
	}
	id := uint64(0)
	for _, c := range b {
		id = id<<8 | uint64(c)
	}
	return id, id != 0
}

func durationMS(start, end time.Time) float64 {
	if end.IsZero() || end.Before(start) {
		return 0
	}
	return float64(end.Sub(start).Microseconds()) / 1000
}

// integer reads a whole number sent as a number or as text, 0 otherwise.
func integer(v any) int {
	var s string
	switch t := v.(type) {
	case json.Number:
		s = string(t)
	case string:
		s = t
	case float64:
		return int(t)
	default:
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > 1<<20 {
		return 0
	}
	return n
}

// httpStatus is an HTTP status code, or 0 outside 100-599: http_status is a
// smallint, and a value it refuses would fail the batch of every project.
func httpStatus(v any) int {
	if n := integer(v); n >= 100 && n <= 599 {
		return n
	}
	return 0
}

// MaxUserID is the longest user id kept: the index of the user filter, on
// "user"->>'id', refuses rows wider than about 2.7 KB.
const MaxUserID = 200

// userJSON is the SDK's user context, with its id cut to MaxUserID.
func userJSON(u map[string]any) []byte {
	if id, ok := u["id"].(string); ok && len(id) > MaxUserID {
		u["id"] = limit(id, MaxUserID)
	}
	b, _ := json.Marshal(u)
	return b
}

// cacheKeys reads cache.key, a list of keys in sentry-laravel or a string.
func cacheKeys(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var keys []string
		for _, k := range t {
			if s, ok := k.(string); ok {
				keys = append(keys, s)
			}
		}
		return strings.Join(keys, ", ")
	}
	return ""
}
