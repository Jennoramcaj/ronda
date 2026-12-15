package feature_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"app/actions"
	"app/database/factories"
	"app/services"
	"app/tests"
)

// The dashboard is public (4F): in production the first account, the
// instance admin, needs the setup link from web's log.
func TestTheFirstRegistrationNeedsTheSetupToken(t *testing.T) {
	client := tests.New(t)
	services.From(client.Context()).SetupToken = "setup-token"
	signUp := func(token string) url.Values {
		return form("name", "Owner", "email", "owner@example.com", "password", "a long password 1", "password_confirmation", "a long password 1", "token", token)
	}

	client.Get("/register").AssertOK().AssertInertia("auth/Register").AssertProp("needsToken", true).AssertPropMissing("token")
	client.Get("/register?token=wrong").AssertOK().AssertProp("needsToken", true)
	client.Post("/register", signUp("")).AssertStatus(http.StatusForbidden)
	client.Post("/register", signUp("wrong")).AssertStatus(http.StatusForbidden)
	client.AssertDatabaseCount("users", 0)

	client.Get("/register?token=setup-token").AssertOK().AssertProp("token", "setup-token").AssertPropMissing("needsToken")
	client.Post("/register", signUp("setup-token")).AssertRedirect("/")
	client.AssertDatabaseCount("users", 1)
}

func TestLoginFailuresAreLimitedPerAddressOnAnyEmail(t *testing.T) {
	client := tests.New(t)
	client.Create(factories.User)
	from := client.WithIP("2001:db8:1:2::1")
	for i := range 30 {
		from.Post("/login", form("email", fmt.Sprintf("u%d@example.com", i), "password", "wrong-password")).
			AssertInvalidMessage("email", "These credentials")
	}
	// Another address of the same IPv6 /64 is the same client.
	client.WithIP("2001:db8:1:2::99").Post("/login", form("email", "other@example.com", "password", "wrong-password")).
		AssertInvalidMessage("email", "Too many login attempts")
}

// A stranger who fills the limit per email doesn't lock out the browser the
// owner logged in from; any other browser waits.
func TestAKnownBrowserSkipsTheLimitPerEmail(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	client.NewBrowser().Post("/login", form("email", user.Email, "password", "password")).
		AssertRedirect("/").AssertCookie(actions.Device, user.Email)

	for i := range 20 {
		client.WithIP(fmt.Sprintf("203.0.113.%d", i+1)).Post("/login", form("email", user.Email, "password", "wrong-password")).
			AssertInvalidMessage("email", "These credentials")
	}
	client.WithIP("198.51.100.7").Post("/login", form("email", user.Email, "password", "password")).
		AssertInvalidMessage("email", "Too many login attempts")
	client.NewBrowser().WithIP("198.51.100.8").WithCookie(actions.Device, user.Email).
		Post("/login", form("email", user.Email, "password", "password")).AssertRedirect("/").AssertAuthenticatedAs(&user)
	// The cookie stands for its own email only.
	other := client.Create(factories.User)
	for i := range 20 {
		client.WithIP(fmt.Sprintf("192.0.2.%d", i+1)).Post("/login", form("email", other.Email, "password", "wrong-password"))
	}
	client.NewBrowser().WithIP("198.51.100.9").WithCookie(actions.Device, user.Email).
		Post("/login", form("email", other.Email, "password", "password")).AssertInvalidMessage("email", "Too many login attempts")
}

func TestResetLinksAreLimitedPerEmail(t *testing.T) {
	client := tests.New(t)
	for i := range 3 {
		client.WithIP(fmt.Sprintf("203.0.113.%d", i+1)).Post("/forgot-password", form("email", "nobody@example.com")).AssertRedirect("/forgot-password")
	}
	client.WithIP("198.51.100.7").Post("/forgot-password", form("email", "nobody@example.com")).
		AssertInvalidMessage("email", "Too many requests")
}
