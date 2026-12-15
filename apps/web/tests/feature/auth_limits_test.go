package feature_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/mailtest"
	"go.laravel.com/webtest"

	"app/database/factories"
	"app/models"
	"app/telemetry"
	"app/tests"
)

// Someone with the password can't try every code from many addresses: the
// codes of a user are limited on any IP (docs/security-review.md, auth 1).
func TestTwoFactorCodesAreLimitedPerUserOnAnyIP(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	withTwoFactor(t, client, &user)
	client.Travel(time.Minute)
	for i := range 20 {
		c := client.WithIP(fmt.Sprintf("203.0.113.%d", i+1))
		c.Post("/login", form("email", user.Email, "password", "password")).AssertRedirect("/two-factor-challenge")
		c.Post("/two-factor-challenge", form("code", "000000")).AssertInvalidMessage("code", "The code is invalid")
	}
	c := client.WithIP("198.51.100.7")
	c.Post("/login", form("email", user.Email, "password", "password")).AssertRedirect("/two-factor-challenge")
	c.Post("/two-factor-challenge", form("code", "000000")).AssertInvalidMessage("code", "Too many attempts").AssertGuest()
}

// Guessing one account's password from many addresses is limited too.
func TestLoginFailuresAreLimitedPerEmailOnAnyIP(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	for i := range 20 {
		client.WithIP(fmt.Sprintf("203.0.113.%d", i+1)).Post("/login", form("email", user.Email, "password", "wrong-password")).
			AssertInvalidMessage("email", "These credentials")
	}
	client.WithIP("198.51.100.7").Post("/login", form("email", user.Email, "password", "wrong-password")).
		AssertInvalidMessage("email", "Too many login attempts")
}

// The forms that check the current password share the limit of the password
// confirmation: with a stolen session, the password can't be guessed through
// them (docs/security-review.md, auth 2).
func TestFormsThatCheckThePasswordAreLimited(t *testing.T) {
	for _, c := range []struct{ method, path, field string }{
		{"PUT", "/settings/password", "current_password"},
		{"DELETE", "/settings/sessions", "password"},
	} {
		t.Run(c.path, func(t *testing.T) {
			client := tests.New(t)
			user := client.Create(factories.User)
			as := client.ActingAs(&user)
			send := func(password string) *webtest.Response {
				body := map[string]string{c.field: password, "password": "a new long password", "password_confirmation": "a new long password"}
				if c.method == "PUT" {
					return as.PutJSON(c.path, body)
				}
				return as.DeleteJSON(c.path, body)
			}
			for range 5 {
				send("wrong-password").AssertInvalidMessage(c.field, "password")
			}
			res := send("password")
			res.AssertInvalidMessage(c.field, "Too many attempts")
		})
	}
}

// Turning two-factor on asks for the password: with a stolen session it
// would hand the account's second factor to the thief
// (docs/security-review.md, auth 3).
func TestTurningTwoFactorOnNeedsThePassword(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	as := client.ActingAs(&user)
	as.Post("/settings/two-factor", nil).AssertFlash("confirmPassword", true)
	as.Put("/settings/two-factor", form("code", "000000")).AssertFlash("confirmPassword", true)
	client.AssertDatabaseHas("users", map[string]any{"id": user.ID, "two_factor_secret": nil})
	confirmed(client, &user).Post("/settings/two-factor", nil).AssertRedirect("/settings/two-factor")
}

// An email change sends mail to an address the user picks: at most 3 an hour
// (docs/security-review.md, auth 4).
func TestEmailChangesAreLimited(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	user := client.Create(factories.User)
	as := confirmed(client, &user)
	for i := range 3 {
		as.Put("/settings/email", form("email", fmt.Sprintf("new%d@example.com", i))).AssertValid()
	}
	as.Put("/settings/email", form("email", "new9@example.com")).AssertInvalidMessage("email", "Too many")
}

// The pending invitations of a member go with their removal or demotion:
// a departing owner can't keep a link to come back as owner
// (docs/security-review.md, authorization 1).
func TestInvitationsGoWithTheirSendersRole(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	leaving := member(t, client, &org, models.Owner)
	demoted := member(t, client, &org, models.Admin)
	ownerLink := invite(t, client, &leaving, "back@example.com", "owner")
	memberLink := invite(t, client, &demoted, "friend@example.com", "member")

	confirmed(client, &owner).Delete(fmt.Sprintf("/orgs/acme/members/%d", leaving.ID)).AssertRedirect("/orgs/acme/members")
	confirmed(client, &owner).Put(fmt.Sprintf("/orgs/acme/members/%d", demoted.ID), form("role", "member")).AssertRedirect("/orgs/acme/members")

	for _, link := range []string{ownerLink, memberLink} {
		client.NewBrowser().Get(link).AssertNotFound()
	}
}

// A project whose deletion was requested is hidden everywhere: in the logs of
// a trace and in the link to a trace too (docs/security-review.md,
// authorization 2).
func TestTraceLogsAndLinksSkipDeletedProjects(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	trace := "651a2d277976493292612be7aaaef7a2"
	now := client.Now()
	if _, err := db.Exec(ctx, `insert into logs (id, ts, project_id, level, body, trace_id) values (gen_random_uuid(), ?, ?, 'info', 'x', ?::uuid)`, now, p.ID, trace); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `insert into transactions (ts, received_at, project_id, trace_id, segment_id, name, op, duration_ms, sample_rate, payload)
		values (?, ?, ?, ?::uuid, 1, '/a', 'http.server', 1, 1, '{}')`, now, now, p.ID, trace); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `update projects set deletion_requested_at = ? where id = ?`, now, p.ID); err != nil {
		t.Fatal(err)
	}
	logs, err := telemetry.TraceLogs(ctx, org.ID, trace, now.Add(-time.Hour), now.Add(time.Hour), 10)
	if err != nil || len(logs) != 0 {
		t.Errorf("trace logs of a deleted project: %d, %v", len(logs), err)
	}
	if ok, err := telemetry.TraceExists(ctx, org.ID, trace, now); err != nil || ok {
		t.Errorf("a trace of a deleted project exists: %v, %v", ok, err)
	}
}

// A member can't tell which invitation ids exist: 403 for any of them
// (docs/security-review.md, authorization 3).
func TestMembersCantProbeInvitations(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	client.ActingAs(&user).Delete("/orgs/acme/invitations/999999").AssertForbidden()
}

// The users views read the raw transactions of the period: within a statement
// timeout, like a log search, so a member can't hold the shared database
// with them (docs/security-review.md, data 4).
func TestUsersViewsHaveATimeout(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	if _, err := db.Exec(client.Context(), `insert into transactions (ts, received_at, project_id, trace_id, segment_id, name, op, duration_ms, sample_rate, "user", payload)
		select ?::timestamptz - i * interval '1 millisecond', ?, ?, gen_random_uuid(), i, '/a', 'http.server', 1, 1, jsonb_build_object('id', i::text), '{}'
		from generate_series(1, 200000) i`, client.Now(), client.Now(), p.ID); err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { telemetry.RawReadTimeout = d }(telemetry.RawReadTimeout)
	telemetry.RawReadTimeout = time.Millisecond
	rng := telemetry.NewRange("24h", client.Now())
	if _, err := telemetry.Users(client.Context(), p.ID, "", "", rng, "requests", 10, false); !errors.Is(err, telemetry.ErrTimeout) {
		t.Errorf("Users: %v, want ErrTimeout", err)
	}
	if _, _, err := telemetry.UserActivity(client.Context(), p.ID, "", rng); !errors.Is(err, telemetry.ErrTimeout) {
		t.Errorf("UserActivity: %v, want ErrTimeout", err)
	}
}

// Pages hold the user's data and are never stored: after a logout, the
// browser's history can't show them from its cache (docs/security-review.md,
// frontend 1).
func TestPagesAreNotStored(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	for _, path := range []string{"/settings", "/login"} {
		c := client
		if path == "/settings" {
			c = client.ActingAs(&user)
		}
		if got := c.Get(path).Header.Get("Cache-Control"); !strings.Contains(got, "no-store") {
			t.Errorf("%s: Cache-Control %q, want no-store", path, got)
		}
	}
}

func TestAnExpiredFormGoesBackWithAMessage(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	page := "http://example.com/settings"
	stale := client.ActingAs(&user).WithHeader("Sec-Fetch-Site", "cross-site").WithHeader("Referer", page)

	stale.Put("/settings/profile", form("name", "Changed", "email", user.Email)).AssertForbidden()
	// Without following the redirect: followed as an Inertia visit, it would read the flash itself
	// whenever the asset version matches (no build, as in CI).
	stale.WithoutRedirects().WithHeader("X-Inertia", "true").Put("/settings/profile", form("name", "Changed", "email", user.Email)).
		AssertRedirect(page)
	client.ActingAs(&user).Get("/settings").AssertFlash("status", "The page expired. Please try again.")
	client.AssertDatabaseHas("users", db.Values{"id": user.ID, "name": user.Name})
}
