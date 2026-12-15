package telemetry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"ronda/telemetry/envelope"
	"ronda/telemetry/event"
)

// fixtureEvent reads the event item of a fixture envelope and stores it as
// ingest would: parsed, scrubbed and cleaned by ronda/telemetry/event.
func fixtureEvent(t testing.TB, sdk, name string) (Event, []string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "fixtures", "envelopes", sdk, name+"-event.envelope"))
	if err != nil {
		t.Fatal(err)
	}
	env, err := envelope.Parse(data, envelope.Limits{MaxItems: 100, MaxItemSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range env.Items {
		if item.Type != "event" {
			continue
		}
		e, err := event.Parse(item.Payload, env.Header.EventID, event.DefaultLimits)
		if err != nil {
			t.Fatal(err)
		}
		return Event{
			EventID: "0123", TS: e.Timestamp, ReceivedAt: e.Timestamp, Level: e.Level, Platform: e.Platform,
			Environment: e.Environment, Release: e.Release, Payload: e.Payload,
		}, e.FingerprintParts
	}
	t.Fatalf("%s/%s has no event item", sdk, name)
	return Event{}, nil
}

func TestEventViewOfTheFixtures(t *testing.T) {
	const php, vue = "sentry.php.laravel/4.31.0", "sentry.javascript.vue/11.23.0"
	yes, no := true, false
	tests := []struct {
		sdk, name   string
		exception   string // Type: Value of the most recent exception
		handled     *bool
		inAppFirst  bool // the innermost frame is in_app
		context     bool // the innermost frame has context lines
		minified    bool
		message     string
		method      string
		user        string
		breadcrumbs bool
		sdkName     string
	}{
		{php, "unhandled-exception", "RuntimeException: Sandbox unhandled exception", &no, true, true, false, "", "GET", "", true, "sentry.php.laravel 4.31.0"},
		{php, "capture-exception", "LogicException: Sandbox captured exception", &yes, true, true, false, "", "GET", "", true, "sentry.php.laravel 4.31.0"},
		{php, "custom-fingerprint", "UnexpectedValueException: Sandbox exception with custom fingerprint", &yes, true, true, false, "", "GET", "", true, "sentry.php.laravel 4.31.0"},
		{php, "user-context", "DomainException: Sandbox exception with user", &yes, true, true, false, "", "GET", "email=sandbox-user@example.com id=42 username=sandbox-user", true, "sentry.php.laravel 4.31.0"},
		{php, "capture-message", "", nil, false, false, false, "Sandbox message", "GET", "", true, "sentry.php.laravel 4.31.0"},
		{vue, "error-component", "Error: Sandbox error in component setup", &no, true, false, true, "", "", "", true, "sentry.javascript.vue 11.23.0"},
		{vue, "error-handler", "Error: Sandbox error in click handler", &no, true, false, true, "", "", "", true, "sentry.javascript.vue 11.23.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, parts := fixtureEvent(t, tt.sdk, tt.name)
			v := NewEventView(e, parts)

			if v.SDK != tt.sdkName {
				t.Errorf("SDK = %q, want %q", v.SDK, tt.sdkName)
			}
			if tt.exception == "" {
				if len(v.Exceptions) != 0 {
					t.Errorf("exceptions = %d, want none", len(v.Exceptions))
				}
			} else {
				if len(v.Exceptions) == 0 {
					t.Fatal("no exceptions")
				}
				x := v.Exceptions[0]
				if got := x.Type + ": " + x.Value; got != tt.exception {
					t.Errorf("exception = %q, want %q", got, tt.exception)
				}
				if !reflect.DeepEqual(x.Handled, tt.handled) {
					t.Errorf("handled = %v, want %v", x.Handled, tt.handled)
				}
				if len(x.Frames) == 0 || x.Frames[0].InApp != tt.inAppFirst {
					t.Errorf("innermost frame in_app: %+v", x.Frames[:min(1, len(x.Frames))])
				}
				if got := len(x.Frames) > 0 && x.Frames[0].ContextLine != nil && len(x.Frames[0].PreContext) > 0; got != tt.context {
					t.Errorf("innermost frame context lines = %v, want %v", got, tt.context)
				}
				if x.Frames[0].Line == 0 {
					t.Error("innermost frame has no line")
				}
			}
			if v.Minified != tt.minified {
				t.Errorf("minified = %v, want %v", v.Minified, tt.minified)
			}
			if got := ""; v.Message != nil {
				got = v.Message.Formatted
				if got != tt.message {
					t.Errorf("message = %q, want %q", got, tt.message)
				}
			} else if tt.message != "" {
				t.Errorf("no message, want %q", tt.message)
			}
			if v.Request == nil || v.Request.URL == "" {
				t.Fatalf("request = %+v", v.Request)
			}
			if v.Request.Method != tt.method {
				t.Errorf("method = %q, want %q", v.Request.Method, tt.method)
			}
			var user []string
			for _, p := range v.User {
				user = append(user, p.Key+"="+p.Value)
			}
			if got := strings.Join(user, " "); got != tt.user {
				t.Errorf("user = %q, want %q", got, tt.user)
			}
			if got := len(v.Breadcrumbs) > 0 && v.Breadcrumbs[0].Timestamp != nil; got != tt.breadcrumbs {
				t.Errorf("breadcrumbs with timestamps = %v, want %v", got, tt.breadcrumbs)
			}
			if v.TraceID == "" || len(v.Contexts) == 0 {
				t.Errorf("trace id %q, %d contexts", v.TraceID, len(v.Contexts))
			}
			if !reflect.DeepEqual(v.FingerprintParts, parts) || len(parts) == 0 {
				t.Errorf("fingerprint parts = %v", v.FingerprintParts)
			}
			if v.RawTruncated || !json.Valid([]byte(v.Raw)) {
				t.Errorf("raw JSON truncated %v, valid %v", v.RawTruncated, json.Valid([]byte(v.Raw)))
			}
		})
	}
}

// PHP sends header values as lists; they read as one comma-separated value.
func TestEventViewJoinsPHPHeaderLists(t *testing.T) {
	e, parts := fixtureEvent(t, "sentry.php.laravel/4.31.0", "user-context")
	v := NewEventView(e, parts)
	for _, h := range v.Request.Headers {
		if h.Key == "user-agent" && h.Value == "curl/8.7.1" {
			return
		}
	}
	t.Errorf("headers = %+v", v.Request.Headers)
}

func TestEventViewOfOtherShapes(t *testing.T) {
	tests := []struct {
		name, payload string
		check         func(t *testing.T, v EventView)
	}{
		{"logentry with params", `{"logentry":{"message":"User %s failed","params":["42"],"formatted":"User 42 failed"}}`, func(t *testing.T, v EventView) {
			if v.Message == nil || v.Message.Formatted != "User 42 failed" || v.Message.Template != "User %s failed" || len(v.Message.Params) != 1 {
				t.Errorf("message = %+v", v.Message)
			}
		}},
		{"message object without formatted", `{"message":{"message":"plain"}}`, func(t *testing.T, v EventView) {
			if v.Message == nil || v.Message.Formatted != "plain" || v.Message.Template != "" {
				t.Errorf("message = %+v", v.Message)
			}
		}},
		{"tags as pairs and query as text", `{"tags":[["b","2"],["a",1],["bad"]],"request":{"query_string":"x=1&y=&z","headers":[["Accept","*/*"]],"data":{"n":1}}}`, func(t *testing.T, v EventView) {
			if len(v.Tags) != 2 || v.Tags[0] != (Pair{"a", "1"}) || v.Tags[1] != (Pair{"b", "2"}) {
				t.Errorf("tags = %+v", v.Tags)
			}
			if len(v.Request.Query) != 3 || v.Request.Query[1] != (Pair{"y", ""}) {
				t.Errorf("query = %+v", v.Request.Query)
			}
			if len(v.Request.Headers) != 1 || v.Request.Data != `{"n":1}` {
				t.Errorf("request = %+v", v.Request)
			}
		}},
		{"chained exceptions, most recent first", `{"exception":{"values":[{"type":"Cause"},{"type":"Effect","stacktrace":{"frames":[{"function":"outer"},{"function":"inner","lineno":-3,"colno":"x"}]}}]}}`, func(t *testing.T, v EventView) {
			if len(v.Exceptions) != 2 || v.Exceptions[0].Type != "Effect" || v.Exceptions[1].Type != "Cause" {
				t.Fatalf("exceptions = %+v", v.Exceptions)
			}
			if f := v.Exceptions[0].Frames; len(f) != 2 || f[0].Function != "inner" || f[0].Line != 0 {
				t.Errorf("frames = %+v", f)
			}
		}},
		{"breadcrumb timestamps as text", `{"breadcrumbs":[{"timestamp":"2026-12-08T10:00:00Z","message":"m","data":[1,2]},"junk",{"timestamp":-1}]}`, func(t *testing.T, v EventView) {
			if len(v.Breadcrumbs) != 2 || v.Breadcrumbs[0].Timestamp == nil || v.Breadcrumbs[0].Data != "[1,2]" || v.Breadcrumbs[1].Timestamp != nil {
				t.Errorf("breadcrumbs = %+v", v.Breadcrumbs)
			}
		}},
		{"every field of the wrong type", `{"exception":"x","request":[],"user":"x","tags":1,"contexts":[],"breadcrumbs":{"values":"x"},"sdk":[],"logentry":7,"message":[]}`, func(t *testing.T, v EventView) {
			if len(v.Exceptions)+len(v.User)+len(v.Tags)+len(v.Contexts)+len(v.Breadcrumbs) != 0 || v.Request != nil || v.Message != nil || v.SDK != "" {
				t.Errorf("view = %+v", v)
			}
		}},
		{"bundle hash with a dash", `{"platform":"javascript","exception":{"values":[{"type":"Error","stacktrace":{"frames":[{"filename":"http://127.0.0.1:4173/assets/index-QwcNRD-Q.js","function":"Ek"}]}}]}}`, func(t *testing.T, v EventView) {
			if !v.Minified {
				t.Error("index-QwcNRD-Q.js is not seen as minified")
			}
		}},
		{"plain script", `{"platform":"javascript","exception":{"values":[{"stacktrace":{"frames":[{"filename":"/src/components/Broken.vue"},{"filename":"/js/app.js"}]}}]}}`, func(t *testing.T, v EventView) {
			if v.Minified {
				t.Error("source files are seen as minified")
			}
		}},
		{"not JSON", `not json`, func(t *testing.T, v EventView) {
			if v.Raw != "not json" || len(v.Exceptions) != 0 {
				t.Errorf("view = %+v", v)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, NewEventView(Event{Payload: []byte(tt.payload)}, nil))
		})
	}
}

func TestEventViewIsBounded(t *testing.T) {
	long := strings.Repeat("é", 5_000) // 10 KB: over every text limit
	line := strings.Repeat("x", 3_000)
	frame := map[string]any{"filename": "app.php", "function": "f", "pre_context": make([]string, 50), "context_line": line}
	frameList := make([]any, 150)
	for i := range frameList {
		frameList[i] = frame
	}
	excs := make([]any, 12)
	for i := range excs {
		excs[i] = map[string]any{"type": long, "value": long, "stacktrace": map[string]any{"frames": frameList}}
	}
	crumbs := make([]any, 150)
	for i := range crumbs {
		crumbs[i] = map[string]any{"message": line, "data": map[string]any{"k": line}}
	}
	headers, contexts := map[string]any{}, map[string]any{}
	for i := range 150 {
		headers[strings.Repeat("h", i+1)] = line
		contexts[strings.Repeat("c", i+1)] = map[string]any{"k": "v"}
	}
	payload, err := json.Marshal(map[string]any{
		"exception": map[string]any{"values": excs}, "breadcrumbs": crumbs, "contexts": contexts, "tags": headers,
		"request": map[string]any{"url": long, "headers": headers, "data": long}, "message": long,
	})
	if err != nil {
		t.Fatal(err)
	}

	v := NewEventView(Event{Payload: payload, Environment: long}, []string{long})
	if len(v.Exceptions) != maxExceptions || len(v.Exceptions[0].Frames) != maxFrames || v.Exceptions[0].FramesOmitted != 50 {
		t.Errorf("%d exceptions, %d frames, %d omitted", len(v.Exceptions), len(v.Exceptions[0].Frames), v.Exceptions[0].FramesOmitted)
	}
	if len(v.Exceptions[0].Frames[0].PreContext) != maxContext || len(v.Breadcrumbs) != maxBreadcrumbs ||
		len(v.Request.Headers) != maxPairs || len(v.Tags) != maxPairs || len(v.Contexts) != maxSections {
		t.Error("a list is over its limit")
	}
	if !v.RawTruncated || len(v.Raw) > maxRaw || len(v.Message.Formatted) > maxMessage || len(v.Environment) > maxText ||
		len(*v.Exceptions[0].Frames[0].ContextLine) > maxText || len(v.Breadcrumbs[0].Data) > maxText {
		t.Error("a text is over its limit")
	}
	if !strings.HasSuffix(v.Exceptions[0].Type, "é…") {
		t.Errorf("cut is not on a rune boundary: %q", v.Exceptions[0].Type[len(v.Exceptions[0].Type)-8:])
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > len(payload) {
		t.Errorf("the view (%d KB) is larger than the payload (%d KB)", len(out)>>10, len(payload)>>10)
	}
}

func FuzzEventView(f *testing.F) {
	for _, fx := range []struct{ sdk, name string }{
		{"sentry.php.laravel/4.31.0", "unhandled-exception"},
		{"sentry.php.laravel/4.31.0", "capture-message"},
		{"sentry.javascript.vue/11.23.0", "error-component"},
	} {
		e, _ := fixtureEvent(f, fx.sdk, fx.name)
		f.Add(e.Payload)
	}
	f.Add([]byte(`{"exception":{"values":[{"stacktrace":{"frames":[{"lineno":1e300,"pre_context":[null,{}]}]}}]}}`))
	f.Fuzz(func(t *testing.T, payload []byte) {
		v := NewEventView(Event{Payload: payload, TS: time.Unix(0, 0)}, nil)
		if _, err := json.Marshal(v); err != nil {
			t.Fatal(err)
		}
		if len(v.Raw) > maxRaw {
			t.Fatalf("raw is %d bytes", len(v.Raw))
		}
	})
}

// An event older than a day is stored at its arrival: the page shows the SDK's
// own timestamp, from the payload, as the moment it occurred.
func TestEventViewOccurredAtIsThePayloadTimestamp(t *testing.T) {
	e, parts := fixtureEvent(t, "sentry.php.laravel/4.31.0", "unhandled-exception")
	occurred := e.TS
	e.TS = occurred.Add(72 * time.Hour)
	e.ReceivedAt = e.TS
	if v := NewEventView(e, parts); v.OccurredAt.Sub(occurred).Abs() > time.Microsecond { // float seconds in the payload
		t.Errorf("OccurredAt = %s, want the payload's %s", v.OccurredAt, occurred)
	}
	e.Payload = []byte(`{}`)
	if v := NewEventView(e, parts); !v.OccurredAt.Equal(e.TS) {
		t.Errorf("without a payload timestamp, OccurredAt = %s, want ts %s", v.OccurredAt, e.TS)
	}
}

func TestEventViewVersions(t *testing.T) {
	e, parts := fixtureEvent(t, "sentry.php.laravel/4.31.0", "unhandled-exception")
	want := []Pair{{Key: "Laravel", Value: "13.45.0"}, {Key: "PHP", Value: "8.6.0"}}
	if got := NewEventView(e, parts).Versions; !reflect.DeepEqual(got, want) {
		t.Fatalf("versions = %v, want %v", got, want)
	}
	e, parts = fixtureEvent(t, "sentry.javascript.vue/11.23.0", "error-component")
	if got := NewEventView(e, parts).Versions; got == nil || slices.ContainsFunc(got, func(p Pair) bool { return p.Key == "Laravel" }) {
		t.Fatalf("a Vue event's versions = %v", got)
	}
}
