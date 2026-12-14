package event

import (
	"fmt"
	"strings"
	"testing"
)

func counts(s Session) string {
	return fmt.Sprintf("started %d exited %d crashed %d abnormal %d unhandled %d errored %v/%d",
		s.Started, s.Exited, s.Crashed, s.Abnormal, s.Unhandled, s.Errored, s.ErroredCount)
}

// The sessions of @sentry/vue, captured by the sandbox.
func TestParseSessionFixtures(t *testing.T) {
	for name, want := range map[string]string{
		"pageload-session.envelope":      "started 1 exited 0 crashed 0 abnormal 0 unhandled 0 errored false/0",
		"error-handler-session.envelope": "started 0 exited 0 crashed 0 abnormal 0 unhandled 1 errored true/0",
	} {
		s, err := ParseSession(fixtureItem1(t, "session", strings.TrimSuffix(name, ".envelope")+".envelope").payload, DefaultLimits)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := counts(*s); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
		if s.Release != "ronda-sandbox-vue@1.0.0" || s.Environment != "sandbox" || s.SID == [16]byte{} || s.Timestamp.IsZero() {
			t.Errorf("%s: %+v", name, s)
		}
	}
	for name, item := range fixtureItems(t, "session") {
		if _, err := ParseSession(item.payload, DefaultLimits); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Session updates as the protocol describes them
// (develop.sentry.dev/sdk/telemetry/sessions), which the JavaScript SDKs
// follow too: launch, exit, errors, crash and abnormal end, beyond what the
// browser fixtures show (docs/architecture.md, "Release health").
func TestParseSessionProtocol(t *testing.T) {
	update := func(fields string) string {
		return `{"sid":"7faffd224fda4404abb2ca278aaaef17","did":"user-42","started":"2026-12-09T11:46:51Z",` +
			`"timestamp":"2026-12-09T11:50:00Z","attrs":{"release":"app@2.0.0+12","environment":"production"},` + fields + `}`
	}
	for _, tt := range []struct{ name, payload, want string }{
		{"launch", update(`"init":true,"status":"ok","errors":0`), "started 1 exited 0 crashed 0 abnormal 0 unhandled 0 errored false/0"},
		{"normal exit", update(`"status":"exited","errors":0,"duration":12.5`), "started 0 exited 1 crashed 0 abnormal 0 unhandled 0 errored false/0"},
		{"handled error", update(`"status":"ok","errors":1`), "started 0 exited 0 crashed 0 abnormal 0 unhandled 0 errored true/0"},
		{"crash", update(`"status":"crashed","errors":1`), "started 0 exited 0 crashed 1 abnormal 0 unhandled 0 errored true/0"},
		{"killed", update(`"status":"abnormal"`), "started 0 exited 0 crashed 0 abnormal 1 unhandled 0 errored true/0"},
		{"launch and exit at once", update(`"init":true,"status":"exited"`), "started 1 exited 1 crashed 0 abnormal 0 unhandled 0 errored false/0"},
	} {
		s, err := ParseSession([]byte(tt.payload), DefaultLimits)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if got := counts(*s); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
		if s.DID != "user-42" || s.Release != "app@2.0.0+12" {
			t.Errorf("%s: did %q release %q", tt.name, s.DID, s.Release)
		}
	}
	for _, bad := range []string{
		`{"sid":"7faffd224fda4404abb2ca278aaaef17","status":"ok","attrs":{}}`,
		`{"sid":"7faffd224fda4404abb2ca278aaaef17","status":"zombie","attrs":{"release":"r"}}`,
		`[]`, `{"attrs":"x"}`,
	} {
		if _, err := ParseSession([]byte(bad), DefaultLimits); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

func TestParseSessions(t *testing.T) {
	groups, dropped, err := ParseSessions([]byte(`{"aggregates":[
		{"started":"2026-12-09T11:46:00Z","did":"u1","exited":10,"errored":2,"crashed":1},
		{"started":"2026-12-09T11:47:00Z","abnormal":3,"unhandled":1},
		{"started":"2026-12-09T11:48:00Z"},
		"junk",
		{"started":"2026-12-09T11:49:00Z","exited":-5,"crashed":99999999}
	],"attrs":{"release":"app@2.0.0","environment":"production"}}`), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range groups {
		got = append(got, counts(g))
		if !g.Aggregate || g.Release != "app@2.0.0" {
			t.Errorf("group %+v", g)
		}
	}
	want := []string{
		"started 13 exited 12 crashed 1 abnormal 0 unhandled 0 errored false/2",
		"started 4 exited 0 crashed 0 abnormal 3 unhandled 1 errored false/0",
		"started 1000000 exited 0 crashed 1000000 abnormal 0 unhandled 0 errored false/0",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") || dropped != 2 {
		t.Errorf("groups:\n%s\ndropped %d\nwant\n%s\ndropped 2", strings.Join(got, "\n"), dropped, strings.Join(want, "\n"))
	}

	many := `{"aggregates":[` + strings.Repeat(`{"started":"2026-12-09T11:46:00Z","exited":1},`, MaxSessionAggregates+5)
	many = strings.TrimSuffix(many, ",") + `],"attrs":{"release":"r"}}`
	if groups, dropped, _ := ParseSessions([]byte(many), DefaultLimits); len(groups) != MaxSessionAggregates || dropped != 5 {
		t.Errorf("past the limit: %d groups, %d dropped", len(groups), dropped)
	}
	if _, _, err := ParseSessions([]byte(`{"aggregates":[],"attrs":{}}`), DefaultLimits); err == nil {
		t.Error("a sessions item without release accepted")
	}
}

func FuzzParseSession(f *testing.F) {
	f.Add([]byte(`{"sid":"7faffd224fda4404abb2ca278aaaef17","init":true,"status":"ok","errors":0,"attrs":{"release":"r"}}`))
	f.Add([]byte(`{"aggregates":[{"started":"2026-12-09T11:46:00Z","exited":1}],"attrs":{"release":"r"}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if s, err := ParseSession(data, DefaultLimits); err == nil {
			if s.Release == "" || len(s.DID) > maxDID || s.Started+s.Exited+s.Crashed+s.Abnormal+s.Unhandled > 2 {
				t.Errorf("session %+v", s)
			}
		}
		if groups, _, err := ParseSessions(data, DefaultLimits); err == nil {
			for _, g := range groups {
				if g.Started <= 0 || g.Started > 5*maxSessionCount || len(groups) > MaxSessionAggregates {
					t.Errorf("group %+v", g)
				}
			}
		}
	})
}
