package telemetry

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits of an EventView. The payload is hostile even after the scrubbing in
// ingest, so everything the page shows is cut to these sizes.
const (
	maxText        = 2 << 10   // a value, a context line, a header
	maxMessage     = 8 << 10   // an exception value or a message
	maxExceptions  = 10        // chained exceptions
	maxFrames      = 100       // frames per exception
	maxContext     = 10        // context lines before and after the error line
	maxBreadcrumbs = 100       // the most recent are kept
	maxPairs       = 100       // headers, query, tags, user, pairs of a context
	maxSections    = 30        // contexts
	maxRaw         = 256 << 10 // the formatted JSON of the whole event
)

// EventView is an event as the issue page shows it: a fixed shape, bounded in
// size, built from the stored payload. The page renders only this, as text.
type EventView struct {
	EventID     string    `json:"event_id"`
	TS          time.Time `json:"ts"`
	OccurredAt  time.Time `json:"occurred_at"` // the SDK's timestamp: ts is the arrival for an event older than a day
	ReceivedAt  time.Time `json:"received_at"`
	Level       string    `json:"level"`
	Platform    string    `json:"platform"`
	Environment string    `json:"environment"`
	Release     string    `json:"release"`
	PayloadDetails

	Exceptions       []Exception  `json:"exceptions"`
	Minified         bool         `json:"minified"`
	Message          *Message     `json:"message"`
	Breadcrumbs      []Breadcrumb `json:"breadcrumbs"`
	TraceID          string       `json:"trace_id"`
	FingerprintParts []string     `json:"fingerprint_parts"`
	// Versions are the framework and the runtime that sent it, as name and version: Laravel from the
	// Composer packages (modules), the language from contexts.runtime. Empty when the SDK doesn't say.
	Versions     []Pair `json:"versions"`
	Raw          string `json:"raw"`
	RawTruncated bool   `json:"raw_truncated"`
}

// Exception is one exception of the chain, most recent first.
type Exception struct {
	Type          string  `json:"type"`
	Value         string  `json:"value"`
	Handled       *bool   `json:"handled"`
	Mechanism     string  `json:"mechanism"`
	Frames        []Frame `json:"frames"` // innermost first
	FramesOmitted int     `json:"frames_omitted"`
}

type Frame struct {
	File        string   `json:"file"`
	Function    string   `json:"function"`
	Line        int      `json:"line"`
	Column      int      `json:"column"`
	InApp       bool     `json:"in_app"`
	PreContext  []string `json:"pre_context"`
	ContextLine *string  `json:"context_line"`
	PostContext []string `json:"post_context"`
}

type Message struct {
	Formatted string   `json:"formatted"`
	Template  string   `json:"template"` // only when the SDK sent parameters
	Params    []string `json:"params"`
}

type Request struct {
	Method  string `json:"method"`
	URL     string `json:"url"`
	Headers []Pair `json:"headers"`
	Query   []Pair `json:"query"`
	Data    string `json:"data"`
}

type Pair struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type Section struct {
	Name  string `json:"name"`
	Pairs []Pair `json:"pairs"`
}

type Breadcrumb struct {
	Timestamp *time.Time `json:"timestamp"`
	Type      string     `json:"type"`
	Category  string     `json:"category"`
	Level     string     `json:"level"`
	Message   string     `json:"message"`
	Data      string     `json:"data"`
}

// NewEventView normalizes a stored event. It accepts any JSON, and any
// shape inside it: what it doesn't recognize, it leaves out.
func NewEventView(e Event, fingerprintParts []string) EventView {
	v := EventView{
		EventID:          e.EventID,
		TS:               e.TS,
		OccurredAt:       e.TS,
		ReceivedAt:       e.ReceivedAt,
		Level:            e.Level,
		Platform:         e.Platform,
		Environment:      cut(e.Environment, maxText),
		Release:          cut(e.Release, maxText),
		FingerprintParts: cutAll(fingerprintParts, maxText, maxPairs),
		PayloadDetails:   payloadDetails(nil),
		Exceptions:       []Exception{},
		Breadcrumbs:      []Breadcrumb{},
		Versions:         []Pair{},
	}
	v.Raw, v.RawTruncated = raw(e.Payload)

	var m map[string]any
	if json.Unmarshal(e.Payload, &m) != nil {
		return v
	}

	if t := timestamp(m["timestamp"]); t != nil {
		v.OccurredAt = *t
	}
	if v.Platform == "" {
		v.Platform = cut(text(m["platform"]), 32)
	}
	v.PayloadDetails = payloadDetails(m)
	v.Exceptions = exceptions(m["exception"])
	v.Minified = v.Platform == "javascript" && minified(v.Exceptions)
	v.Message = message(m["logentry"], m["message"])
	v.Breadcrumbs = breadcrumbs(m["breadcrumbs"])
	v.Versions = versions(m)
	if trace, ok := m["contexts"].(map[string]any); ok {
		if t, ok := trace["trace"].(map[string]any); ok {
			v.TraceID = cut(text(t["trace_id"]), 64)
		}
	}
	return v
}

// PayloadDetails are the parts of a stored payload that the event and the
// transaction views share, normalized the same way.
type PayloadDetails struct {
	SDK      string    `json:"sdk"`
	Request  *Request  `json:"request"`
	User     []Pair    `json:"user"`
	Tags     []Pair    `json:"tags"`
	Contexts []Section `json:"contexts"`
}

// payloadDetails reads them from a decoded payload; nil gives the empty ones.
func payloadDetails(m map[string]any) PayloadDetails {
	return PayloadDetails{
		SDK:      sdk(m["sdk"]),
		Request:  request(m["request"]),
		User:     pairs(m["user"]),
		Tags:     pairs(m["tags"]),
		Contexts: contexts(m["contexts"]),
	}
}

func sdk(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	return cut(strings.TrimSpace(text(m["name"])+" "+text(m["version"])), maxText)
}

// exceptions reads exception.values (or a bare list), most recent first:
// Sentry lists the chain from the outermost cause to the exception raised last.
func exceptions(v any) []Exception {
	list := values(v)
	out := []Exception{}
	for i := len(list) - 1; i >= 0 && len(out) < maxExceptions; i-- {
		m, ok := list[i].(map[string]any)
		if !ok {
			continue
		}
		x := Exception{Type: cut(text(m["type"]), maxText), Value: cut(text(m["value"]), maxMessage), Frames: []Frame{}}
		if mech, ok := m["mechanism"].(map[string]any); ok {
			x.Mechanism = cut(text(mech["type"]), maxText)
			if h, ok := mech["handled"].(bool); ok {
				x.Handled = &h
			}
		}
		if st, ok := m["stacktrace"].(map[string]any); ok {
			x.Frames, x.FramesOmitted = frames(st["frames"])
		}
		out = append(out, x)
	}
	return out
}

// frames returns the innermost frames first; Sentry lists them outermost first.
func frames(v any) ([]Frame, int) {
	list, _ := v.([]any)
	out := []Frame{}
	for i := len(list) - 1; i >= 0 && len(out) < maxFrames; i-- {
		m, ok := list[i].(map[string]any)
		if !ok {
			continue
		}
		f := Frame{
			File:        cut(first(text(m["filename"]), text(m["abs_path"]), text(m["module"])), maxText),
			Function:    cut(text(m["function"]), maxText),
			Line:        integer(m["lineno"]),
			Column:      integer(m["colno"]),
			InApp:       m["in_app"] == true,
			PreContext:  lines(m["pre_context"], true),
			PostContext: lines(m["post_context"], false),
		}
		if line, ok := m["context_line"].(string); ok {
			line = cut(line, maxText)
			f.ContextLine = &line
		}
		out = append(out, f)
	}
	return out, max(len(list)-len(out), 0)
}

// lines keeps the context lines closest to the error line.
func lines(v any, before bool) []string {
	list, _ := v.([]any)
	if len(list) > maxContext {
		if before {
			list = list[len(list)-maxContext:]
		} else {
			list = list[:maxContext]
		}
	}
	out := make([]string, 0, len(list))
	for _, l := range list {
		out = append(out, cut(text(l), maxText))
	}
	return out
}

// Bundlers hash file names with 8 or more URL-safe characters, "-" and "_"
// included: index-Dxyt304R.js, index-QwcNRD-Q.js.
var hashedBundle = regexp.MustCompile(`[-.][A-Za-z0-9_-]{8,}\.m?js(\?|#|$)`)

// minified reports whether the stack traces point into hashed bundles, whose
// lines and functions mean nothing without source maps.
func minified(xs []Exception) bool {
	for _, x := range xs {
		for _, f := range x.Frames {
			if hashedBundle.MatchString(f.File) {
				return true
			}
		}
	}
	return false
}

// message reads logentry or message: each may be a string or an object with
// formatted, message and params.
func message(logentry, msg any) *Message {
	for _, v := range []any{logentry, msg} {
		switch m := v.(type) {
		case string:
			if m != "" {
				return &Message{Formatted: cut(m, maxMessage), Params: []string{}}
			}
		case map[string]any:
			out := &Message{Params: []string{}}
			params := values(m["params"])
			if p, ok := m["params"].(map[string]any); ok {
				params = nil
				for _, pair := range pairs(p) {
					out.Params = append(out.Params, pair.Key+"="+pair.Value)
				}
			}
			for _, p := range params {
				if len(out.Params) == maxPairs {
					break
				}
				out.Params = append(out.Params, cut(text(p), maxText))
			}
			template := text(m["message"])
			out.Formatted = cut(first(text(m["formatted"]), template), maxMessage)
			if len(out.Params) > 0 {
				out.Template = cut(template, maxMessage)
			}
			if out.Formatted != "" {
				return out
			}
		}
	}
	return nil
}

func request(v any) *Request {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	r := &Request{
		Method:  cut(strings.ToUpper(text(m["method"])), 16),
		URL:     cut(text(m["url"]), maxText),
		Headers: pairs(m["headers"]),
		Query:   query(m["query_string"]),
	}
	if d, ok := m["data"]; ok && d != nil {
		if s, ok := d.(string); ok {
			r.Data = cut(s, maxMessage)
		} else {
			r.Data = cut(compact(d), maxMessage)
		}
	}
	return r
}

// query reads a query string as text ("a=1&b=2"), an object or a list of pairs.
func query(v any) []Pair {
	s, ok := v.(string)
	if !ok {
		return pairs(v)
	}
	out := []Pair{}
	for part := range strings.SplitSeq(strings.TrimPrefix(s, "?"), "&") {
		if part == "" {
			continue
		}
		if len(out) == maxPairs {
			break
		}
		key, value, _ := strings.Cut(part, "=")
		out = append(out, Pair{Key: cut(key, maxText), Value: cut(value, maxText)})
	}
	return out
}

func contexts(v any) []Section {
	m, ok := v.(map[string]any)
	out := []Section{}
	if !ok {
		return out
	}
	for _, name := range sortedKeys(m) {
		if len(out) == maxSections {
			break
		}
		section := Section{Name: cut(name, maxText), Pairs: pairs(m[name])}
		if len(section.Pairs) == 0 {
			if s := text(m[name]); s != "" {
				section.Pairs = []Pair{{Key: "value", Value: cut(s, maxText)}}
			}
		}
		out = append(out, section)
	}
	return out
}

// frameworks are the Composer packages whose version the event page shows, by name.
var frameworks = []struct{ module, name string }{{"laravel/framework", "Laravel"}}

// runtimes name the languages of contexts.runtime; others keep the SDK's name.
var runtimes = map[string]string{"php": "PHP", "node": "Node.js"}

func versions(m map[string]any) []Pair {
	out := []Pair{}
	if modules, ok := m["modules"].(map[string]any); ok {
		for _, f := range frameworks {
			if v := strings.TrimPrefix(text(modules[f.module]), "v"); v != "" {
				out = append(out, Pair{Key: f.name, Value: cut(v, 64)})
			}
		}
	}
	if contexts, ok := m["contexts"].(map[string]any); ok {
		if rt, ok := contexts["runtime"].(map[string]any); ok {
			name, version := text(rt["name"]), text(rt["version"])
			if name != "" && version != "" {
				if known, ok := runtimes[name]; ok {
					name = known
				}
				out = append(out, Pair{Key: cut(name, 64), Value: cut(version, 64)})
			}
		}
	}
	return out
}

// breadcrumbs reads breadcrumbs.values (or a bare list) and keeps the most recent.
func breadcrumbs(v any) []Breadcrumb {
	list := values(v)
	if len(list) > maxBreadcrumbs {
		list = list[len(list)-maxBreadcrumbs:]
	}
	out := []Breadcrumb{}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		b := Breadcrumb{
			Timestamp: timestamp(m["timestamp"]),
			Type:      cut(text(m["type"]), 64),
			Category:  cut(text(m["category"]), maxText),
			Level:     cut(text(m["level"]), 16),
			Message:   cut(text(m["message"]), maxText),
		}
		if d, ok := m["data"]; ok && d != nil {
			b.Data = cut(compact(d), maxText)
		}
		out = append(out, b)
	}
	return out
}

// pairs reads an object, or a list of [key, value] pairs, sorted by key.
// Values that are not strings become compact JSON; a list of strings, as PHP
// sends header values, is joined with commas.
func pairs(v any) []Pair {
	out := []Pair{}
	switch m := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(m) {
			if len(out) == maxPairs {
				break
			}
			if m[k] == nil {
				continue
			}
			out = append(out, Pair{Key: cut(k, maxText), Value: cut(value(m[k]), maxText)})
		}
	case []any:
		for _, item := range m {
			if len(out) == maxPairs {
				break
			}
			if p, ok := item.([]any); ok && len(p) == 2 && p[1] != nil {
				out = append(out, Pair{Key: cut(text(p[0]), maxText), Value: cut(value(p[1]), maxText)})
			}
		}
		slices.SortStableFunc(out, func(a, b Pair) int { return strings.Compare(a.Key, b.Key) })
	}
	return out
}

func value(v any) string {
	if list, ok := v.([]any); ok {
		parts := make([]string, 0, len(list))
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				return compact(v)
			}
			parts = append(parts, s)
		}
		return strings.Join(parts, ", ")
	}
	if s, ok := v.(string); ok {
		return s
	}
	return compact(v)
}

// values reads the Sentry container {"values": [...]}, or a bare list.
func values(v any) []any {
	if m, ok := v.(map[string]any); ok {
		v = m["values"]
	}
	list, _ := v.([]any)
	return list
}

// text is a string, or a number or boolean written as one.
func text(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func integer(v any) int {
	switch v := v.(type) {
	case float64:
		if v >= 0 && v <= math.MaxInt32 {
			return int(v)
		}
	case string:
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return 0
}

// timestamp reads seconds since the epoch or an RFC 3339 string.
func timestamp(v any) *time.Time {
	var t time.Time
	switch v := v.(type) {
	case float64:
		if v <= 0 || v > 1e11 {
			return nil
		}
		sec, frac := math.Modf(v)
		t = time.Unix(int64(sec), int64(frac*1e9)).UTC()
	case string:
		var err error
		if t, err = time.Parse(time.RFC3339Nano, v); err != nil {
			return nil
		}
	default:
		return nil
	}
	return &t
}

func compact(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// raw formats the payload for reading, cut to maxRaw.
func raw(payload []byte) (string, bool) {
	var b bytes.Buffer
	if json.Indent(&b, payload, "", "  ") != nil {
		b.Reset()
		b.Write(payload)
	}
	s := b.String()
	if len(s) <= maxRaw {
		return strings.ToValidUTF8(s, "�"), false
	}
	return cut(s, maxRaw), true
}

// cut shortens s to at most n bytes on a rune boundary, marking the cut.
func cut(s string, n int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	if len(s) <= n {
		return s
	}
	i := n - len("…")
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "…"
}

func cutAll(list []string, n, max int) []string {
	out := make([]string, 0, min(len(list), max))
	for _, s := range list[:min(len(list), max)] {
		out = append(out, cut(s, n))
	}
	return out
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
