package event

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"ronda/telemetry/envelope"
)

func mustParse(t *testing.T, payload string) *Event {
	t.Helper()
	e, err := Parse([]byte(payload), "", Limits{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return e
}

func TestParseFields(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		check   func(*Event) bool
	}{
		{"numeric timestamp", `{"timestamp":1796661523.095254}`,
			func(e *Event) bool { return e.Timestamp.Equal(time.Unix(1796661523, 95254000)) }},
		{"ISO timestamp", `{"timestamp":"2026-12-07T16:38:43.095Z"}`,
			func(e *Event) bool { return e.Timestamp.Equal(time.Date(2026, 12, 7, 16, 38, 43, 95e6, time.UTC)) }},
		{"ISO timestamp without zone", `{"timestamp":"2026-12-07T16:38:43"}`,
			func(e *Event) bool { return e.Timestamp.Equal(time.Date(2026, 12, 7, 16, 38, 43, 0, time.UTC)) }},
		{"invalid timestamp", `{"timestamp":"yesterday"}`, func(e *Event) bool { return e.Timestamp.IsZero() }},
		{"negative timestamp", `{"timestamp":-5}`, func(e *Event) bool { return e.Timestamp.IsZero() }},
		{"missing level is error", `{"level":null}`, func(e *Event) bool { return e.Level == "error" }},
		{"unknown level is error", `{"level":"loud"}`, func(e *Event) bool { return e.Level == "error" }},
		{"level is lowercased", `{"level":"WARNING"}`, func(e *Event) bool { return e.Level == "warning" }},
		{"missing platform", `{}`, func(e *Event) bool { return e.Platform == "other" }},
		{"tags object", `{"tags":{"a":"1","b":2,"c":true}}`,
			func(e *Event) bool { return e.Tags["a"] == "1" && e.Tags["b"] == "2" && e.Tags["c"] == "true" }},
		{"tags pairs", `{"tags":[["a","1"],["b","2"],["bad"]]}`,
			func(e *Event) bool { return len(e.Tags) == 2 && e.Tags["b"] == "2" }},
		{"event_id with dashes", `{"event_id":"fa7e40f9-88a2-4d70-9bd1-ab460f6c0e0c"}`,
			func(e *Event) bool { return e.ID[0] == 0xfa && e.ID[15] == 0x0c }},
		{"invalid event_id", `{"event_id":"nope"}`, func(e *Event) bool { return e.ID == [16]byte{} }},
		{"string message", `{"message":"Disk full"}`, func(e *Event) bool { return e.Title == "Disk full" }},
		{"object message", `{"message":{"message":"User %s failed","formatted":"User 7 failed","params":["7"]}}`,
			func(e *Event) bool { return e.Title == "User 7 failed" && e.FingerprintParts[1] == "User %s failed" }},
		{"logentry", `{"logentry":{"message":"Order %d lost","formatted":"Order 12 lost"}}`,
			func(e *Event) bool { return e.Title == "Order 12 lost" && e.FingerprintParts[1] == "Order %d lost" }},
		{"exception without value", `{"exception":{"values":[{"type":"TypeError"}]}}`,
			func(e *Event) bool { return e.Title == "TypeError" }},
		{"title keeps the first line", `{"exception":{"values":[{"type":"E","value":"first\nsecond"}]}}`,
			func(e *Event) bool { return e.Title == "E: first" }},
		{"title is at most 200 characters", `{"message":"` + strings.Repeat("é", 300) + `"}`,
			func(e *Event) bool { return utf8.RuneCountInString(e.Title) == 200 }},
		{"no user", `{"user":{}}`, func(e *Event) bool { return e.User == nil }},
		{"user", `{"user":{"id":"42"}}`, func(e *Event) bool { return string(e.User) == `{"id":"42"}` }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if e := mustParse(t, tt.payload); !tt.check(e) {
				t.Errorf("unexpected event: %+v", e)
			}
		})
	}
}

func TestParseTakesTheEnvelopeEventID(t *testing.T) {
	e, err := Parse([]byte(`{"event_id":null}`), "15ac2fe2eb2a4afeb6681c2ceaf14241", Limits{})
	if err != nil || e.ID[0] != 0x15 {
		t.Fatalf("got %x, %v", e.ID, err)
	}
}

func TestParseRejects(t *testing.T) {
	for name, payload := range map[string]string{
		"not JSON":    `{"a":`,
		"not object":  `[1,2]`,
		"null":        `null`,
		"too deep":    strings.Repeat(`{"a":`, 100) + `1` + strings.Repeat(`}`, 100),
		"deep arrays": `{"a":` + strings.Repeat(`[`, 65) + strings.Repeat(`]`, 65) + `}`,
	} {
		if _, err := Parse([]byte(payload), "", Limits{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Brackets inside strings do not count as nesting.
	mustParse(t, `{"a":"`+strings.Repeat("[{", 1000)+`"}`)
}

func TestScrubbing(t *testing.T) {
	e := mustParse(t, `{
		"request": {
			"url": "https://shop.example.com/cart?id=7&access_token=s3cr3t-url#top",
			"query_string": "page=2&API_KEY=s3cr3t-qs",
			"headers": {"Cookie": ["s3cr3t-cookie"], "X-Csrf-Token": "s3cr3t-csrf", "Accept": "text/html"},
			"data": {"user": {"Password": "s3cr3t-pw", "name": "Mario"}, "session_id": "s3cr3t-sess"}
		},
		"extra": {"headers": [["Authorization", "Bearer s3cr3t-auth"], ["Accept", "*/*"]], "apiKey": "s3cr3t-camel"},
		"tags": [["passwd", "s3cr3t-tag"]],
		"breadcrumbs": {"values": [{"data": {"url": "/login?secret=s3cr3t-crumb&next=/"}}]}
	}`)
	payload := string(e.Payload)
	if strings.Contains(payload, "s3cr3t") {
		t.Errorf("secret left in payload: %s", payload)
	}
	for _, kept := range []string{"text/html", "Mario", "id=7", "page=2", "next=/", "*/*", "#top"} {
		if !strings.Contains(payload, kept) {
			t.Errorf("%q was removed: %s", kept, payload)
		}
	}
	if len(e.Tags) != 1 || e.Tags["passwd"] != filtered {
		t.Errorf("tags: %v", e.Tags)
	}
}

func TestLimits(t *testing.T) {
	frames := make([]string, 10000)
	for i := range frames {
		frames[i] = `{"function":"f` + strconv.Itoa(i) + `"}`
	}
	e := mustParse(t, `{"exception":{"values":[{"type":"E","stacktrace":{"frames":[`+strings.Join(frames, ",")+`]}}]},`+
		`"extra":{"long":"`+strings.Repeat("x", 100000)+`","nul":"a\u0000b","bad":"`+"\xff\xfe"+`"}}`)

	var m struct {
		Exception struct {
			Values []struct {
				Stacktrace struct {
					Frames []struct{ Function string }
				}
			}
		}
		Extra map[string]string
	}
	if err := json.Unmarshal(e.Payload, &m); err != nil {
		t.Fatal(err)
	}
	got := m.Exception.Values[0].Stacktrace.Frames
	if len(got) != 100 || got[0].Function != "f0" || got[49].Function != "f49" || got[50].Function != "f9950" || got[99].Function != "f9999" {
		t.Errorf("frames: %d, first %q, last %q", len(got), got[0].Function, got[len(got)-1].Function)
	}
	if n := len(m.Extra["long"]); n > DefaultLimits.MaxString+len("…") {
		t.Errorf("long string kept %d bytes", n)
	}
	if m.Extra["nul"] != "ab" {
		t.Errorf("NUL kept: %q", m.Extra["nul"])
	}
	if !utf8.ValidString(m.Extra["bad"]) {
		t.Errorf("invalid UTF-8 kept: %q", m.Extra["bad"])
	}
	if e.Culprit != "in f9999" {
		t.Errorf("culprit %q, want the innermost frame", e.Culprit)
	}
}

// fixtureEvents returns the event payloads of the promoted fixtures, by file name.
func fixtureEvents(t testing.TB) map[string]fixtureEvent {
	t.Helper()
	files, err := filepath.Glob("../../../fixtures/envelopes/*/*/*.envelope")
	if err != nil {
		t.Fatal(err)
	}
	events := map[string]fixtureEvent{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		env, err := envelope.Parse(data, envelope.Limits{MaxItems: 1000, MaxItemSize: 1 << 20})
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, it := range env.Items {
			if it.Type == "event" {
				events[filepath.Base(f)] = fixtureEvent{it.Payload, env.Header.EventID, filepath.Base(filepath.Dir(filepath.Dir(f)))}
			}
		}
	}
	if len(events) == 0 {
		t.Skip("no event fixtures")
	}
	return events
}

type fixtureEvent struct {
	payload []byte
	eventID string
	sdk     string
}

func TestFixtureEvents(t *testing.T) {
	for name, fe := range fixtureEvents(t) {
		t.Run(name, func(t *testing.T) {
			e, err := Parse(fe.payload, fe.eventID, Limits{})
			if err != nil {
				t.Fatal(err)
			}
			if e.ID == [16]byte{} || e.Timestamp.IsZero() || e.Title == "" || len(e.Fingerprint) != 32 {
				t.Errorf("incomplete event: id %x, ts %v, title %q, fingerprint %q", e.ID, e.Timestamp, e.Title, e.Fingerprint)
			}
			if !json.Valid(e.Payload) {
				t.Error("payload is not valid JSON")
			}
			if strings.HasPrefix(fe.sdk, "sentry.javascript.") && e.FingerprintParts[0] != "minified" {
				t.Errorf("JavaScript fixture grouped as %q, want minified", e.FingerprintParts)
			}
		})
	}
}

func FuzzParseEvent(f *testing.F) {
	for _, fe := range fixtureEvents(f) {
		f.Add(fe.payload)
	}
	f.Add([]byte(`{"exception":{"values":[{"type":"E","stacktrace":{"frames":[{"function":"{closure:{closure:a"}]}}]}}`))
	f.Add([]byte(`{"fingerprint":["{{ default }}",1,null],"message":{"message":7}}`))
	f.Fuzz(func(t *testing.T, payload []byte) {
		e, err := Parse(payload, "", Limits{})
		if err != nil {
			return
		}
		if len(e.Fingerprint) != 32 || !json.Valid(e.Payload) || !utf8.ValidString(e.Title) || !utf8.ValidString(e.Culprit) {
			t.Fatalf("bad event: %+v", e)
		}
		if strings.ContainsRune(e.Title, 0) || strings.ContainsRune(e.Culprit, 0) || strings.Contains(string(e.Payload), `\u0000`) {
			t.Fatal("NUL survived")
		}
	})
}
