package event

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Limits bound what Parse keeps of an event. Zero values mean the defaults.
type Limits struct {
	MaxDepth  int // nesting of objects and arrays
	MaxString int // bytes per string; longer strings are cut
	MaxFrames int // frames per stack trace; the innermost and outermost halves are kept
	MaxSpans  int // spans per transaction or span item; the slowest are kept
}

// DefaultLimits mirror docs/architecture.md, "Sicurezza".
var DefaultLimits = Limits{MaxDepth: 64, MaxString: 16 << 10, MaxFrames: 100, MaxSpans: 1000}

func (l Limits) withDefaults() Limits {
	if l.MaxDepth <= 0 {
		l.MaxDepth = DefaultLimits.MaxDepth
	}
	if l.MaxString <= 0 {
		l.MaxString = DefaultLimits.MaxString
	}
	if l.MaxFrames <= 0 {
		l.MaxFrames = DefaultLimits.MaxFrames
	}
	if l.MaxSpans <= 0 {
		l.MaxSpans = DefaultLimits.MaxSpans
	}
	return l
}

const filtered = "[Filtered]"

var sensitiveKey = regexp.MustCompile(`(?i)password|passwd|secret|token|authorization|cookie|api_key|apikey|session|csrf`)

// checkDepth rejects JSON nested deeper than max, before decoding allocates it.
func checkDepth(data []byte, max int) error {
	depth, inString, escaped := 0, false, false
	for _, c := range data {
		switch {
		case escaped:
			escaped = false
		case inString:
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
		case c == '"':
			inString = true
		case c == '{' || c == '[':
			if depth++; depth > max {
				return fmt.Errorf("event: JSON nested deeper than %d", max)
			}
		case c == '}' || c == ']':
			depth--
		}
	}
	return nil
}

func decode(data []byte, lim Limits) (map[string]any, error) {
	if err := checkDepth(data, lim.MaxDepth); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("event: %w", err)
	}
	if v == nil {
		return nil, fmt.Errorf("event: payload is not a JSON object")
	}
	return v, nil
}

// clean walks the decoded event in place: it filters sensitive keys and
// query parameters, cuts long strings, drops NUL characters (Postgres text
// and jsonb reject them) and caps stack traces.
func clean(v any, lim Limits) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			key := cleanString(k, lim.MaxString)
			if key != k {
				delete(t, k)
			}
			switch {
			case sensitiveKey.MatchString(key):
				t[key] = filtered
			case key == "frames":
				t[key] = clean(capFrames(val, lim.MaxFrames), lim)
			case key == "query_string" || key == "url":
				t[key] = clean(scrubQuery(val), lim)
			default:
				t[key] = clean(val, lim)
			}
		}
		return t
	case []any:
		// [name, value] pairs, as in headers, tags and query strings sent as lists.
		if len(t) == 2 {
			if name, ok := t[0].(string); ok && sensitiveKey.MatchString(name) {
				t[1] = filtered
			}
		}
		for i := range t {
			t[i] = clean(t[i], lim)
		}
		return t
	case string:
		return cleanString(t, lim.MaxString)
	}
	return v
}

func cleanString(s string, max int) string {
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// capFrames keeps the outermost and innermost halves of a long stack trace.
// Sentry lists frames from the outermost to the innermost.
func capFrames(v any, max int) any {
	frames, ok := v.([]any)
	if !ok || len(frames) <= max {
		return v
	}
	half := max / 2
	return append(append([]any{}, frames[:max-half]...), frames[len(frames)-half:]...)
}

var queryParam = regexp.MustCompile(`([?&]|^)([^=&?#]*)=([^&#]*)`)

// scrubQuery filters sensitive parameters in a query string or a URL; other
// shapes (objects, pairs) are handled by clean.
func scrubQuery(v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	if i := strings.IndexByte(s, '?'); i < 0 && strings.Contains(s, "://") {
		return s // a URL without a query
	}
	return queryParam.ReplaceAllStringFunc(s, func(m string) string {
		p := queryParam.FindStringSubmatch(m)
		if sensitiveKey.MatchString(p[2]) {
			return p[1] + p[2] + "=" + filtered
		}
		return m
	})
}
