package feature_test

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"app/database/factories"
	"app/tests"
)

func TestPagesSendSecurityHeadersWithANoncePerRequest(t *testing.T) {
	client := tests.New(t)

	first := client.Get("/login").AssertOK().
		AssertHeader("Referrer-Policy", "same-origin").
		AssertHeaderMissing("Strict-Transport-Security")
	csp := first.Header.Get("Content-Security-Policy")
	for _, directive := range []string{
		"default-src 'self'", "'strict-dynamic'", "img-src 'self' data:", "object-src 'none'",
		"base-uri 'none'", "frame-ancestors 'none'", "form-action 'self'",
	} {
		if !strings.Contains(csp, directive) {
			t.Errorf("CSP %q lacks %q", csp, directive)
		}
	}
	if !strings.Contains(first.Header.Get("Permissions-Policy"), "camera=()") {
		t.Errorf("Permissions-Policy = %q", first.Header.Get("Permissions-Policy"))
	}
	nonce := regexp.MustCompile(`'nonce-([^']+)'`).FindStringSubmatch(csp)
	if nonce == nil {
		t.Fatalf("no nonce in %q", csp)
	}
	second := client.Get("/login").Header.Get("Content-Security-Policy")
	if strings.Contains(second, nonce[1]) {
		t.Error("two requests share a nonce")
	}

	// Error pages get the headers too.
	client.Get("/nowhere").AssertNotFound().AssertHeader("Referrer-Policy", "same-origin")
}

func TestHSTSOnlyOverHTTPS(t *testing.T) {
	client := tests.New(t)

	client.Do(httptest.NewRequest("GET", "https://example.com/login", nil)).
		AssertHeader("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
}

func TestACrossSiteRefererIsNotARedirectTarget(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)

	// Without SameOriginReferer, this redirect would go to evil.example.
	client.WithHeader("Referer", "https://evil.example/phish").
		Post("/login", form("email", user.Email, "password", "wrong-password")).
		AssertRedirect("/")
	client.WithHeader("Referer", "http://example.com/login").
		Post("/login", form("email", user.Email, "password", "wrong-password")).
		AssertRedirect("/login")
}
