package event

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
)

// Log is one structured log of a `log` item (docs/architecture.md, "Job,
// monitor e log").
type Log struct {
	ID          [16]byte // uuidv7: the log's time, then a hash of its content
	Timestamp   time.Time
	Level       string
	Body        string
	Template    string // sentry.message.template, "" when absent
	Environment string
	Release     string
	TraceID     [16]byte // zero when absent
	SpanID      uint64   // 0 when absent
	Attributes  map[string]any
}

// Log limits.
const (
	MaxLogsPerItem   = 1000
	MaxLogBody       = 8 << 10
	MaxLogAttributes = 100
	maxAttributeKey  = 200
	maxAttributeText = 2 << 10
)

var logLevels = map[string]bool{"trace": true, "debug": true, "info": true, "warn": true, "error": true, "fatal": true}

// mappedAttributes become columns and leave the attributes.
var mappedAttributes = map[string]bool{
	"sentry.environment": true, "sentry.release": true, "sentry.message.template": true, "sentry.trace.parent_span_id": true,
}

// ParseLogs decodes a `log` item, a container of logs. It returns the valid
// logs and how many it dropped: invalid ones and those past MaxLogsPerItem.
func ParseLogs(payload []byte, lim Limits) ([]Log, int, error) {
	lim = lim.withDefaults()
	m, err := decode(payload, lim)
	if err != nil {
		return nil, 0, err
	}
	raw, ok := m["items"].([]any)
	if !ok {
		return nil, 0, errors.New("log: no items")
	}

	dropped := 0
	if len(raw) > MaxLogsPerItem {
		dropped, raw = len(raw)-MaxLogsPerItem, raw[:MaxLogsPerItem]
	}
	logs := make([]Log, 0, len(raw))
	for _, r := range raw {
		l, ok := parseLog(r)
		if !ok {
			dropped++
			continue
		}
		logs = append(logs, l)
	}
	return logs, dropped, nil
}

func parseLog(v any) (Log, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return Log{}, false
	}
	ts := timestamp(m["timestamp"])
	if ts.IsZero() {
		return Log{}, false
	}
	attrs, _ := m["attributes"].(map[string]any)

	l := Log{
		Timestamp:   ts,
		Level:       strings.ToLower(str(m["level"])),
		Body:        cleanString(str(m["body"]), MaxLogBody),
		Template:    cleanString(str(attr(attrs, "sentry.message.template")), MaxLogBody),
		Environment: limit(cleanString(str(attr(attrs, "sentry.environment")), 1<<10), 200),
		Release:     limit(cleanString(str(attr(attrs, "sentry.release")), 1<<10), 200),
		Attributes:  logAttributes(attrs),
	}
	if !logLevels[l.Level] {
		l.Level = "info"
	}
	l.TraceID, _ = parseID(str(m["trace_id"]))
	l.SpanID, _ = parseSpanID(cmp.Or(str(m["span_id"]), str(attr(attrs, "sentry.trace.parent_span_id"))))
	l.ID = logID(l)
	return l, true
}

// logAttributes turns typed attributes ({"type", "value"}) into plain
// values: the first MaxLogAttributes by key, sensitive keys filtered, text
// cut. Attributes mapped to columns and values that are not scalar are left out.
func logAttributes(attrs map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(attrs)) {
		if len(out) == MaxLogAttributes {
			break
		}
		key := cleanString(k, maxAttributeKey+1)
		if mappedAttributes[key] || key == "" || len(key) > maxAttributeKey {
			continue
		}
		v := attrs[k]
		if typed, ok := v.(map[string]any); ok {
			v = typed["value"]
		}
		switch t := v.(type) {
		case string:
			v = cleanString(t, maxAttributeText)
		case json.Number:
			if len(t) > 32 {
				continue
			}
		case bool:
		default:
			continue
		}
		if sensitiveKey.MatchString(key) {
			v = filtered
		}
		out[key] = v
	}
	return out
}

// logID is a uuidv7 whose time is the log's millisecond and whose random
// bits come from a hash of its content: a resent envelope gives the same
// ids, so the unique key drops the copies.
func logID(l Log) [16]byte {
	attrs, _ := json.Marshal(l.Attributes) // sorted keys
	h := sha256.New()
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(l.Timestamp.UnixNano()))
	h.Write(buf[:])
	for _, part := range []string{l.Level, l.Body, l.Template, l.Environment, l.Release} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	h.Write(l.TraceID[:])
	binary.BigEndian.PutUint64(buf[:], l.SpanID)
	h.Write(buf[:])
	h.Write(attrs)
	sum := h.Sum(nil)

	var id [16]byte
	ms := uint64(l.Timestamp.UnixMilli())
	for i := range 6 {
		id[i] = byte(ms >> (40 - 8*i))
	}
	copy(id[6:], sum[:10])
	id[6] = 0x70 | id[6]&0x0f // version 7
	id[8] = 0x80 | id[8]&0x3f // RFC 9562 variant
	return id
}
