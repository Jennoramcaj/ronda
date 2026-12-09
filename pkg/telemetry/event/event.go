// Package event reads the payload of a Sentry `event` item: it decodes it
// within limits, scrubs sensitive data, extracts the fields Ronda indexes and
// computes the issue fingerprint (docs/architecture.md, "Fingerprint").
package event

import (
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

type Event struct {
	ID          [16]byte // zero when neither the payload nor the caller had one
	Timestamp   time.Time
	Level       string
	Platform    string
	Environment string
	Release     string
	TraceID     [16]byte        // zero when the event has no trace context
	Transaction string          // the transaction the event happened in, "" when none
	User        json.RawMessage // nil when absent
	Tags        map[string]string
	Title       string
	Culprit     string

	Fingerprint      string // 32 hex characters
	FingerprintParts []string

	// Payload is the cleaned event, ready for a jsonb column.
	Payload []byte
}

var levels = map[string]bool{"fatal": true, "error": true, "warning": true, "info": true, "debug": true}

// Parse decodes and cleans an event payload. envelopeEventID is the
// event_id of the envelope header: PHP SDKs leave it out of the payload.
func Parse(payload []byte, envelopeEventID string, lim Limits) (*Event, error) {
	lim = lim.withDefaults()
	m, err := decode(payload, lim)
	if err != nil {
		return nil, err
	}
	clean(m, lim)

	e := &Event{
		Level:       strings.ToLower(str(m["level"])),
		Platform:    limit(str(m["platform"]), 32),
		Environment: limit(str(m["environment"]), 200),
		Release:     limit(str(m["release"]), 200),
		Transaction: limit(str(m["transaction"]), 200),
		Tags:        tags(m["tags"]),
		Timestamp:   timestamp(m["timestamp"]),
	}
	if id, ok := parseID(str(m["event_id"])); ok {
		e.ID = id
	} else if id, ok := parseID(envelopeEventID); ok {
		e.ID = id
	}
	e.TraceID, _ = parseID(str(path(m, "contexts", "trace", "trace_id")))
	if !levels[e.Level] {
		e.Level = "error"
	}
	if e.Platform == "" {
		e.Platform = "other"
	}
	if u, ok := m["user"].(map[string]any); ok && len(u) > 0 {
		e.User, _ = json.Marshal(u)
	}

	g := grouping(m)
	e.Title, e.Culprit = g.title(), g.culprit()
	e.FingerprintParts = g.parts(sdkFingerprint(m["fingerprint"]))
	e.Fingerprint = hash(e.FingerprintParts)

	if e.Payload, err = json.Marshal(m); err != nil {
		return nil, err
	}
	return e, nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func limit(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// parseID accepts the 32 hex characters of Sentry event ids, with or without dashes.
func parseID(s string) ([16]byte, bool) {
	var id [16]byte
	s = strings.ReplaceAll(s, "-", "")
	if len(s) != 32 {
		return id, false
	}
	if _, err := hex.Decode(id[:], []byte(s)); err != nil {
		return id, false
	}
	return id, id != [16]byte{}
}

// timestamp reads seconds since the epoch or an RFC 3339 string; the zero
// time means missing or invalid.
func timestamp(v any) time.Time {
	switch t := v.(type) {
	case json.Number:
		// Parsed as decimal text: a float64 would turn .093 into .092999935.
		secText, fracText, _ := strings.Cut(string(t), ".")
		sec, err := strconv.ParseInt(secText, 10, 64)
		if err != nil || sec <= 0 || sec > 1e11 {
			return time.Time{}
		}
		fracText = (fracText + "000000000")[:9]
		nsec, err := strconv.ParseInt(fracText, 10, 64)
		if err != nil || nsec < 0 {
			return time.Time{}
		}
		return time.Unix(sec, nsec).UTC()
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999"} {
			if ts, err := time.Parse(layout, t); err == nil {
				return ts.UTC()
			}
		}
	}
	return time.Time{}
}

// tags accepts an object or a list of [key, value] pairs.
func tags(v any) map[string]string {
	out := map[string]string{}
	add := func(k string, val any) {
		switch t := val.(type) {
		case string:
			out[k] = t
		case json.Number:
			out[k] = string(t)
		case bool:
			out[k] = strconv.FormatBool(t)
		}
	}
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			add(k, val)
		}
	case []any:
		for _, p := range t {
			if pair, ok := p.([]any); ok && len(pair) == 2 {
				if k, ok := pair[0].(string); ok {
					add(k, pair[1])
				}
			}
		}
	}
	return out
}

func sdkFingerprint(v any) []string {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	var parts []string
	for _, p := range list {
		switch t := p.(type) {
		case string:
			parts = append(parts, t)
		case json.Number:
			parts = append(parts, string(t))
		}
	}
	return parts
}
