package event

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"ronda/telemetry/normalize"
)

// ParseSpans decodes a span v2 item (application/vnd.sentry.items.span.v2+json):
// segment spans (is_segment) become transactions, the others spans. A span
// whose segment is not in the item keeps its sentry.segment.id: the segment
// may come in another envelope; one without a segment id is dropped. Past MaxSpans the slowest are kept; dropped
// counts the rest and the invalid ones.
func ParseSpans(payload []byte, dscSampleRate string, lim Limits) (txs []*Transaction, spans []Span, dropped int, err error) {
	lim = lim.withDefaults()
	m, err := decode(payload, lim)
	if err != nil {
		return nil, nil, 0, err
	}
	if v, _ := m["version"].(json.Number); v.String() != "2" {
		return nil, nil, 0, errors.New("span: not a version 2 span item")
	}
	items, _ := m["items"].([]any)

	type candidate struct {
		m          map[string]any
		attrs      map[string]any
		durationMS float64
	}
	var all []candidate
	for _, it := range items {
		s, ok := it.(map[string]any)
		if !ok {
			dropped++
			continue
		}
		if _, ok := parseSpanID(str(s["span_id"])); !ok || timestamp(s["start_timestamp"]).IsZero() {
			dropped++
			continue
		}
		attrs, _ := s["attributes"].(map[string]any)
		all = append(all, candidate{s, attrs, durationMS(timestamp(s["start_timestamp"]), timestamp(s["end_timestamp"]))})
	}
	if len(all) > lim.MaxSpans {
		slices.SortStableFunc(all, func(a, b candidate) int { return cmp.Compare(b.durationMS, a.durationMS) })
		dropped += len(all) - lim.MaxSpans
		all = all[:lim.MaxSpans]
	}

	// Segments first, so the spans of a segment in the same item know its op.
	segments := map[uint64]*Transaction{}
	for _, c := range all {
		if c.m["is_segment"] != true {
			continue
		}
		clean(c.m, lim)
		t, ok := segment(c.m, c.attrs, dscSampleRate)
		if !ok {
			dropped++
			continue
		}
		if t.Payload, err = json.Marshal(c.m); err != nil {
			return nil, nil, 0, err
		}
		segments[t.SegmentID] = t
		txs = append(txs, t)
	}
	for _, c := range all {
		if c.m["is_segment"] == true {
			continue
		}
		clean(c.m, lim)
		s, ok := childSpan(c.m, c.attrs, dscSampleRate)
		if !ok {
			dropped++
			continue
		}
		if t, ok := segments[s.SegmentID]; ok {
			s.SegmentOp, s.SegmentName = t.Op, t.SegmentName()
		}
		spans = append(spans, s)
	}
	return txs, spans, dropped, nil
}

func segment(m, attrs map[string]any, dscSampleRate string) (*Transaction, bool) {
	traceID, okTrace := parseID(str(m["trace_id"]))
	spanID, okSpan := parseSpanID(str(m["span_id"]))
	start, end := timestamp(m["start_timestamp"]), timestamp(m["end_timestamp"])
	if !okTrace || !okSpan || start.IsZero() {
		return nil, false
	}
	t := &Transaction{
		Start:       start,
		DurationMS:  durationMS(start, end),
		Environment: limit(str(attr(attrs, "sentry.environment")), 200),
		Release:     limit(str(attr(attrs, "sentry.release")), 200),
		TraceID:     traceID,
		SegmentID:   spanID,
		Name:        limit(cmp.Or(str(attr(attrs, "sentry.segment.name")), str(m["name"])), 500),
		Source:      limit(cmp.Or(str(attr(attrs, "sentry.segment.name.source")), str(attr(attrs, "sentry.source"))), 32),
		Op:          limit(str(attr(attrs, "sentry.op")), 100),
		Status:      limit(str(m["status"]), 32),
		HTTPMethod:  limit(strings.ToUpper(str(attr(attrs, "http.request.method"))), 16),
		HTTPStatus:  httpStatus(attr(attrs, "http.response.status_code")),
		SampleRate:  sampleRate(dscSampleRate, attr(attrs, "sentry.sample_rate")),
	}
	if t.Source == "url" {
		t.Name = normalize.URL(t.Name)
	}
	t.Job = jobOf(t.Op, func(k string) any { return attr(attrs, k) })
	user := map[string]any{}
	for _, k := range []string{"id", "email", "username", "ip_address"} {
		if v := attr(attrs, "user."+k); v != nil {
			user[k] = v
		}
	}
	if len(user) > 0 {
		t.User, _ = json.Marshal(user)
	}
	return t, true
}

func childSpan(m, attrs map[string]any, dscSampleRate string) (Span, bool) {
	traceID, okTrace := parseID(str(m["trace_id"]))
	spanID, okSpan := parseSpanID(str(m["span_id"]))
	start, end := timestamp(m["start_timestamp"]), timestamp(m["end_timestamp"])
	if !okTrace || !okSpan || start.IsZero() {
		return Span{}, false
	}
	segmentID, okSegment := parseSpanID(str(attr(attrs, "sentry.segment.id")))
	if !okSegment {
		return Span{}, false
	}
	parent, _ := parseSpanID(str(m["parent_span_id"]))
	op := limit(str(attr(attrs, "sentry.op")), 100)
	s := Span{
		Start: start, DurationMS: durationMS(start, end), Environment: limit(str(attr(attrs, "sentry.environment")), 200),
		TraceID: traceID, SegmentID: segmentID, SpanID: spanID, ParentSpanID: parent, Op: op,
		SegmentName: limit(str(attr(attrs, "sentry.segment.name")), 500), Status: limit(str(m["status"]), 32),
		HTTPStatus: httpStatus(attr(attrs, "http.response.status_code")),
		SampleRate: sampleRate(dscSampleRate, attr(attrs, "sentry.sample_rate")),
	}
	s.Description = normalize.Description(op, spanDescription(op, str(m["name"]), attrs))
	s.Connection = connection(op, cmp.Or(attr(attrs, "db.namespace"), attr(attrs, "db.name")))
	s.GroupHash = normalize.GroupHash(op, s.Description, s.Connection)
	if hit, ok := attr(attrs, "cache.hit").(bool); ok && strings.HasPrefix(op, "cache.") {
		s.CacheHit = &hit
	}
	return s, true
}

// spanDescription rebuilds what a transaction span's description holds: in
// span v2 an http.client span is only named "GET <host>", with the URL in
// its attributes; queries and cache keys have attributes of their own too.
func spanDescription(op, name string, attrs map[string]any) string {
	switch {
	case strings.HasPrefix(op, "http."):
		method := str(attr(attrs, "http.request.method"))
		url := cmp.Or(str(attr(attrs, "url.full")), str(attr(attrs, "url.path")))
		if method != "" && url != "" {
			return method + " " + url
		}
	case strings.HasPrefix(op, "db"):
		if q := cmp.Or(str(attr(attrs, "db.query.text")), str(attr(attrs, "db.statement"))); q != "" {
			return q
		}
	case strings.HasPrefix(op, "cache."):
		if k := cacheKeys(attr(attrs, "cache.key")); k != "" {
			return k
		}
	}
	return name
}

// connection is a query's database, as the SDK names it (db.name, or
// db.namespace in span v2): only for db spans, at most 100 bytes.
func connection(op string, name any) string {
	if !strings.HasPrefix(op, "db") {
		return ""
	}
	return limit(strings.TrimSpace(str(name)), 100)
}

// attr reads a typed span v2 attribute ({"type": ..., "value": ...}).
func attr(attrs map[string]any, name string) any {
	a, ok := attrs[name].(map[string]any)
	if !ok {
		return nil
	}
	return a["value"]
}
