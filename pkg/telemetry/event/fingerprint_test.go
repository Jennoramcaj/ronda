package event

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestNormalizeFunction(t *testing.T) {
	tests := map[string]string{
		`Illuminate\Routing\RouteFileRegistrar::{closure:{closure:/app/routes/web.php:21}:22}`: `Illuminate\Routing\RouteFileRegistrar::{closure}`,
		`App\Jobs\Sync::{closure:App\Jobs\Sync::handle():40}`:                                  `App\Jobs\Sync::{closure}`,
		`{closure:{closure:{closure:/app/x.php:1}:2}:3}`:                                       `{closure}`,
		`{closure}`:                    `{closure}`,
		`App\Foo::{closure:unbalanced`: `App\Foo::{closure}`,
		`class@anonymous/app/Providers/AppServiceProvider.php:12$0::handle`: `class@anonymous::handle`,
		"class@anonymous\x00/app/x.php:3$1":                                 `class@anonymous`,
		`App\Http\Controllers\OrderController::store`:                       `App\Http\Controllers\OrderController::store`,
		`HTMLButtonElement.n`:                                               `HTMLButtonElement.n`,
	}
	for in, want := range tests {
		if got := normalizeFunction(in); got != want {
			t.Errorf("normalizeFunction(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeFile(t *testing.T) {
	tests := map[string]string{
		"http://127.0.0.1:4173/assets/index-Dxyt304R.js":       "/assets/index-[hash].js",
		"https://cdn.example.com/assets/index-B7cQ91aZ.js?v=3": "/assets/index-[hash].js",
		"app:///main.3f2a9c1b.js#L10":                          "/main.[hash].js",
		"https://example.com/js/vendor-polyfills.js":           "/js/vendor-polyfills.js",
		"/routes/web.php":                   "/routes/web.php",
		"webpack-internal:///./src/App.vue": "/./src/App.vue",
		"":                                  "",
	}
	for in, want := range tests {
		if got := normalizeFile(in); got != want {
			t.Errorf("normalizeFile(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeMessage(t *testing.T) {
	tests := map[string]string{
		"User 42 not found":                               "User <num> not found",
		"Order 3f2a9c1b8e7d not found":                    "Order <hex> not found",
		"Job 0b6f1d1e-2c34-4c4f-9d0a-1f2e3d4c5b6a failed": "Job <uuid> failed",
		"No account for mario.rossi@example.com":          "No account for <email>",
		"GET /orders?page=2&sort=desc returned 500":       "GET /orders?<query> returned <num>",
		"Why did this happen?":                            "Why did this happen?",
		"Sandbox error in component setup":                "Sandbox error in component setup",
		"Took 1.5 seconds":                                "Took <num> seconds",
	}
	for in, want := range tests {
		if got := normalizeMessage(in); got != want {
			t.Errorf("normalizeMessage(%q) = %q, want %q", in, got, want)
		}
	}
}

func fixture(t *testing.T, name string) fixtureEvent {
	t.Helper()
	fe, ok := fixtureEvents(t)[name]
	if !ok {
		t.Fatalf("fixture %s not found", name)
	}
	return fe
}

func parseFixture(t *testing.T, fe fixtureEvent, edit func(string) string) *Event {
	t.Helper()
	payload := string(fe.payload)
	if edit != nil {
		payload = edit(payload)
		if payload == string(fe.payload) {
			t.Fatal("the edit changed nothing")
		}
	}
	e, err := Parse([]byte(payload), fe.eventID, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestLinesAboveAClosureDoNotChangeTheFingerprint(t *testing.T) {
	fe := fixture(t, "unhandled-exception-event.envelope")
	before := parseFixture(t, fe, nil)
	// Two lines added above the route closure move every location in its name and frames.
	after := parseFixture(t, fe, func(p string) string {
		p = strings.ReplaceAll(p, `web.php:21}:22}`, `web.php:23}:24}`)
		return strings.ReplaceAll(p, `"lineno":23`, `"lineno":25`)
	})
	if before.Fingerprint != after.Fingerprint {
		t.Errorf("fingerprint changed:\n%q\n%q", before.FingerprintParts, after.FingerprintParts)
	}
}

func TestExceptionTypesInTheSameRouteAreDifferentIssues(t *testing.T) {
	fe := fixture(t, "unhandled-exception-event.envelope")
	runtime := parseFixture(t, fe, nil)
	logic := parseFixture(t, fe, func(p string) string {
		return strings.Replace(p, `"type":"RuntimeException"`, `"type":"LogicException"`, 1)
	})
	if runtime.Fingerprint == logic.Fingerprint {
		t.Error("different exception types share a fingerprint")
	}
	if !slices.Equal(runtime.FingerprintParts[2:], logic.FingerprintParts[2:]) {
		t.Errorf("frames differ: %q vs %q", runtime.FingerprintParts, logic.FingerprintParts)
	}
}

func TestCustomFingerprintUsesTheSDKParts(t *testing.T) {
	e := parseFixture(t, fixture(t, "custom-fingerprint-event.envelope"), nil)
	if !slices.Equal(e.FingerprintParts, []string{"sandbox", "custom-fingerprint"}) {
		t.Errorf("parts %q", e.FingerprintParts)
	}
}

func TestDefaultPlaceholderExpands(t *testing.T) {
	plain := mustParse(t, `{"exception":{"values":[{"type":"E","value":"v"}]}}`)
	for _, placeholder := range []string{"{{ default }}", "{{default}}"} {
		e := mustParse(t, `{"fingerprint":["`+placeholder+`","tenant-7"],"exception":{"values":[{"type":"E","value":"v"}]}}`)
		want := append(slices.Clone(plain.FingerprintParts), "tenant-7")
		if !slices.Equal(e.FingerprintParts, want) {
			t.Errorf("%s: parts %q, want %q", placeholder, e.FingerprintParts, want)
		}
	}
}

func TestVueErrorsWithDifferentMessagesAreDifferentIssues(t *testing.T) {
	component := parseFixture(t, fixture(t, "error-component-event.envelope"), nil)
	handler := parseFixture(t, fixture(t, "error-handler-event.envelope"), nil)
	if component.Fingerprint == handler.Fingerprint {
		t.Errorf("both Vue errors grouped as %q", component.FingerprintParts)
	}
}

func TestVueErrorKeepsItsFingerprintAcrossBuilds(t *testing.T) {
	fe := fixture(t, "error-component-event.envelope")
	before := parseFixture(t, fe, nil)
	after := parseFixture(t, fe, func(p string) string {
		return bundleName.ReplaceAllString(p, "index-B7cQ91aZ.js")
	})
	if before.Fingerprint != after.Fingerprint {
		t.Errorf("fingerprint changed with the bundle hash: %q vs %q", before.FingerprintParts, after.FingerprintParts)
	}
}

func TestGroupingFrames(t *testing.T) {
	frames := `[{"filename":"/vendor/a.php","function":"a"},{"filename":"/app/b.php","function":"b","in_app":true},` +
		`{"filename":"/vendor/c.php","function":"c"},{"filename":"/app/d.php","function":"d","in_app":true}]`
	e := mustParse(t, `{"exception":{"values":[{"type":"E","stacktrace":{"frames":`+frames+`}}]}}`)
	if want := []string{"exception", "E", "/app/b.php b", "/app/d.php d"}; !slices.Equal(e.FingerprintParts, want) {
		t.Errorf("in_app frames: %q, want %q", e.FingerprintParts, want)
	}
	if e.Culprit != "/app/d.php in d" {
		t.Errorf("culprit %q", e.Culprit)
	}

	e = mustParse(t, `{"exception":{"values":[{"type":"E","stacktrace":{"frames":[{"module":"app.jobs","filename":"x.py","function":"run","lineno":9}]}}]}}`)
	if want := []string{"exception", "E", "app.jobs run"}; !slices.Equal(e.FingerprintParts, want) {
		t.Errorf("module and no in_app: %q, want %q", e.FingerprintParts, want)
	}

	var many []string
	for _, f := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		many = append(many, `{"filename":"/app/x.php","function":"`+f+`","in_app":true}`)
	}
	e = mustParse(t, `{"exception":{"values":[{"type":"E","stacktrace":{"frames":[`+strings.Join(many, ",")+`]}}]}}`)
	if len(e.FingerprintParts) != 7 || e.FingerprintParts[2] != "/app/x.php c" {
		t.Errorf("want the 5 innermost frames: %q", e.FingerprintParts)
	}

	e = mustParse(t, `{"exception":{"values":[{"type":"Cause","value":"x"},{"type":"Main","value":"Lost 3 orders"}]}}`)
	if want := []string{"no-frames", "Main", "Lost <num> orders"}; !slices.Equal(e.FingerprintParts, want) {
		t.Errorf("main exception: %q, want %q", e.FingerprintParts, want)
	}
}

func TestFingerprintHash(t *testing.T) {
	if got := hash([]string{"a", "b"}); got == hash([]string{"ab"}) || got == hash([]string{"a\x00", "b"}[:1]) || len(got) != 32 {
		t.Errorf("parts are not separated: %s", got)
	}
}

// bundleName matches the hashed bundle of the Vue fixtures, whatever the build.
var bundleName = regexp.MustCompile(`index-[A-Za-z0-9_-]{8}\.js`)

// A function name made of thousands of closures costs one pass, not one per
// closure: names come from the SDK, and the parse runs before the rate limit
// (docs/security-review.md, ingest 6).
func TestNormalizeFunctionIsLinear(t *testing.T) {
	fn := strings.Repeat("{closure:}", 1600)
	if got := normalizeFunction(fn); got != strings.Repeat("{closure}", 1600) {
		t.Fatalf("normalized to %.40q…", got)
	}
	if allocs := testing.AllocsPerRun(5, func() { normalizeFunction(fn) }); allocs > 20 {
		t.Errorf("%.0f allocations for 1600 closures: the name is rebuilt for each", allocs)
	}
}
