package feature_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/actions"
	"app/mcp"
	"app/models"
)

const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`

func body(t *testing.T, res *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMCPNeedsAValidKeyAndAnswersTheSameWithout(t *testing.T) {
	s := newMCP(t)
	s.FreezeSecond()
	org := organization(t, s.Client, "Acme")
	user := member(t, s.Client, &org, models.Member)
	token, _ := apiKey(t, s.Client, &user, models.APIRead)
	revoked, key := apiKey(t, s.Client, &user, models.APIRead)
	if _, err := actions.RevokeAPIKey(s.Context(), key.ID, user.ID); err != nil {
		t.Fatal(err)
	}

	ok := s.post(token, initialize)
	if ok.StatusCode != http.StatusOK {
		t.Fatalf("a valid key: %d %s", ok.StatusCode, body(t, ok))
	}
	var init struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			Instructions    string `json:"instructions"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body(t, ok)), &init); err != nil || init.Result.ProtocolVersion != "2025-06-18" ||
		!strings.Contains(init.Result.Instructions, "<sdk-data>") {
		t.Fatalf("initialize = %+v, %v", init, err)
	}
	s.AssertDatabaseHas("api_keys", db.Values{"token_hash": actions.HashAPIKey(token), "last_used_at": s.Now(), "last_used_ip": "192.0.2.1"})

	var want string
	for name, bad := range map[string]string{"none": "", "unknown": "ronda_" + strings.Repeat("a", 43), "malformed": "x", "revoked": revoked} {
		res := s.post(bad, initialize)
		got := body(t, res)
		if res.StatusCode != http.StatusUnauthorized || strings.Contains(res.Header.Get("WWW-Authenticate"), "resource_metadata") {
			t.Errorf("%s key: %d %q", name, res.StatusCode, res.Header.Get("WWW-Authenticate"))
		}
		if want == "" {
			want = got
		} else if got != want {
			t.Errorf("%s key answers %q, another %q", name, got, want)
		}
	}
	// In the query string, a key is no key.
	r := httptest.NewRequest(http.MethodPost, "/mcp?api_key="+token, strings.NewReader(initialize))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if res, _ := (throughClient{client: s.Client}).RoundTrip(r); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("a key in the query string: %d", res.StatusCode)
	}

	s.Travel(31 * 24 * time.Hour)
	if res := s.post(token, initialize); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("an expired key: %d", res.StatusCode)
	}
}

func TestMCPRefusesBrowsersAndLargeBodies(t *testing.T) {
	s := newMCP(t)
	org := organization(t, s.Client, "Acme")
	user := member(t, s.Client, &org, models.Member)
	token, _ := apiKey(t, s.Client, &user, models.APIRead)

	if res := s.post(token, initialize, "Origin", "https://evil.example"); res.StatusCode != http.StatusForbidden {
		t.Errorf("a browser's request: %d", res.StatusCode)
	}
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"pad":"` + strings.Repeat("x", mcp.MaxBody) + `"}}`
	if res := s.post(token, big); res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over 256 KB: %d", res.StatusCode)
	}
}

func TestMCPRateLimits(t *testing.T) {
	s := newMCP(t)
	org := organization(t, s.Client, "Acme")
	user := member(t, s.Client, &org, models.Member)
	token, _ := apiKey(t, s.Client, &user, models.APIRead)
	other, _ := apiKey(t, s.Client, &user, models.APIRead)

	for i := range 120 {
		if res := s.post(token, initialize); res.StatusCode != http.StatusOK {
			t.Fatalf("request %d: %d", i+1, res.StatusCode)
		}
	}
	res := s.post(token, initialize)
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" {
		t.Fatalf("request 121: %d, Retry-After %q", res.StatusCode, res.Header.Get("Retry-After"))
	}
	if res := s.post(other, initialize); res.StatusCode != http.StatusOK {
		t.Fatalf("another key shares the limit: %d", res.StatusCode)
	}

	// Failures per address: past 20, even a valid key waits, without a query.
	for i := range mcp.FailuresPerMinute {
		if res := s.post("ronda_wrong", initialize); res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("failure %d: %d", i+1, res.StatusCode)
		}
	}
	if res := s.post(other, initialize); res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("after 20 failures: %d", res.StatusCode)
	}
}

func TestMCPServesNothingButItsEndpoint(t *testing.T) {
	s := newMCP(t)
	s.Get("/healthz").AssertOK()
	// Through the server, as in production: everything but the endpoint is 404.
	paths := []string{
		"/", "/login", "/register", "/settings", "/settings/api-keys", "/admin", "/admin/api-keys", "/orgs/acme",
		"/orgs/acme/projects/shop", "/invitations/x", "/up", "/storage/x", "/build/manifest.json", "/favicon.ico",
		"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp",
		"/.well-known/oauth-authorization-server", "/.well-known/openid-configuration",
	}
	for _, path := range paths {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if res, _ := (throughClient{client: s.Client}).RoundTrip(r); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %d", path, res.StatusCode)
		}
	}
	for _, path := range []string{"/login", "/register", "/settings/api-keys", "/logout", "/broadcasting/auth"} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("email=a%40example.com&password=password"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if res, _ := (throughClient{client: s.Client}).RoundTrip(r); res.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s: %d", path, res.StatusCode)
		}
	}
	// And the application itself has none of the dashboard's routes.
	for _, path := range paths[:11] {
		if res := s.Get(path); res.Status != http.StatusNotFound && res.Status != http.StatusMethodNotAllowed {
			t.Errorf("the application answers GET %s: %d", path, res.Status)
		}
	}
	for _, path := range []string{"/login", "/register", "/settings/api-keys", "/logout", "/broadcasting/auth"} {
		if res := s.Post(path, form("email", "a@example.com", "password", "password")); res.Status != http.StatusNotFound {
			t.Errorf("the application answers POST %s: %d", path, res.Status)
		}
	}

	// In front of the application, only POST /mcp and GET /healthz go through.
	reached := 0
	only := mcp.Only(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ }))
	for _, c := range []struct {
		method, path string
		through      bool
	}{
		{"POST", "/mcp", true}, {"GET", "/healthz", true}, {"GET", "/mcp", false}, {"DELETE", "/mcp", false},
		{"GET", "/", false}, {"GET", "/settings", false}, {"POST", "/login", false}, {"GET", "/up", false},
		{"GET", "/.well-known/oauth-authorization-server", false}, {"POST", "/mcp/", false},
	} {
		before := reached
		w := httptest.NewRecorder()
		only.ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if through := reached > before; through != c.through {
			t.Errorf("%s %s reached the application: %v (status %d)", c.method, c.path, through, w.Code)
		}
	}
}
