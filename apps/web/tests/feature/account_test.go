package feature_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/config"
	"go.laravel.com/db"

	"app/database/factories"
	"app/handlers/sessions"
	"app/models"
	"app/tests"
)

func TestTheFirstUserRegistersAsAdminAndRegistrationCloses(t *testing.T) {
	client := tests.New(t)

	client.Get("/login").AssertOK().AssertProp("canRegister", true)
	client.Get("/register").AssertOK().AssertInertia("auth/Register")
	client.Post("/register", form(
		"name", "Ada", "email", "Ada@Example.com",
		"password", strongPassword, "password_confirmation", strongPassword,
	)).AssertRedirect("/").AssertAuthenticated()
	client.AssertDatabaseHas("users", db.Values{"email": "ada@example.com", "is_admin": true})

	guest := client.NewBrowser()
	guest.Get("/login").AssertOK().AssertProp("canRegister", false)
	guest.Get("/register").AssertNotFound()
	guest.Post("/register", form(
		"name", "Eve", "email", "eve@example.com",
		"password", strongPassword, "password_confirmation", strongPassword,
	)).AssertNotFound()
	client.AssertDatabaseCount("users", 1)
}

func TestPasswordsNeed12CharactersAndAtMost72Bytes(t *testing.T) {
	client := tests.New(t)

	for _, password := range []string{"short-pass1", strings72Bytes + "x"} {
		client.Post("/register", form(
			"name", "Ada", "email", "ada@example.com",
			"password", password, "password_confirmation", password,
		)).AssertInvalid("password")
	}
	client.Post("/register", form(
		"name", "Ada", "email", "ada@example.com",
		"password", strings72Bytes, "password_confirmation", strings72Bytes,
	)).AssertValid()
}

// 24 three-byte characters: 72 bytes, 24 characters.
const strings72Bytes = "€€€€€€€€€€€€€€€€€€€€€€€€"

func TestTheSecondAdminInsertFails(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	// Two registrations that both saw no users: the unique index keeps one admin.
	if _, err := db.Exec(ctx, `insert into users (name, email, password, is_admin) values ('a', 'a@example.com', 'x', true)`); err != nil {
		t.Fatal(err)
	}
	_, err := db.Exec(ctx, `insert into users (name, email, password, is_admin) values ('b', 'b@example.com', 'x', true)`)
	if !db.IsUniqueViolation(err) {
		t.Fatalf("second admin insert: %v, want a unique violation", err)
	}
}

func TestLoginFailsTheSameWayForUnknownEmailsAndWrongPasswords(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	client.Get("/login")

	client.Post("/login", form("email", user.Email, "password", "wrong-password")).
		AssertProp("errors.email", sessions.Failed).AssertGuest()
	client.Post("/login", form("email", "nobody@example.com", "password", "wrong-password")).
		AssertProp("errors.email", sessions.Failed).AssertGuest()

	client.Post("/login", form("email", user.Email, "password", "password")).AssertRedirect("/").AssertAuthenticatedAs(&user)
}

func TestLoginIsThrottledPerEmailAndIP(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)

	for range 5 {
		client.Post("/login", form("email", user.Email, "password", "wrong-password")).AssertInvalid("email")
	}
	client.Post("/login", form("email", user.Email, "password", "password")).AssertInvalid("email").AssertGuest()
	client.WithIP("203.0.113.9").Post("/login", form("email", user.Email, "password", "password")).AssertAuthenticated()
}

func TestLoginWithTwoFactor(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	secret, recovery := withTwoFactor(t, client, &user)
	client.Travel(time.Minute)

	client.Post("/login", form("email", user.Email, "password", "password")).
		AssertRedirect("/two-factor-challenge").AssertGuest()
	client.Get("/two-factor-challenge").AssertOK().AssertInertia("auth/TwoFactorChallenge")

	client.Post("/two-factor-challenge", form("code", "000000")).AssertInvalid("code").AssertGuest()
	code := codeAt(t, secret, client, 0)
	client.Post("/two-factor-challenge", form("code", code)).AssertRedirect("/").AssertAuthenticatedAs(&user)

	// The same code again, on another device, within its 30 seconds.
	other := client.NewBrowser()
	other.Post("/login", form("email", user.Email, "password", "password")).AssertRedirect("/two-factor-challenge")
	other.Post("/two-factor-challenge", form("code", code)).AssertInvalid("code").AssertGuest()

	// A recovery code works once.
	other.Post("/two-factor-challenge", form("recovery_code", recovery[0])).AssertRedirect("/").AssertAuthenticated()
	third := client.NewBrowser()
	third.Post("/login", form("email", user.Email, "password", "password"))
	third.Post("/two-factor-challenge", form("recovery_code", recovery[0])).AssertInvalid("recovery_code").AssertGuest()
	third.Post("/two-factor-challenge", form("recovery_code", recovery[1])).AssertAuthenticated()
}

func TestTheTwoFactorChallengeExpiresAfterFiveMinutes(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	secret, _ := withTwoFactor(t, client, &user)

	client.Post("/login", form("email", user.Email, "password", "password"))
	client.Travel(6 * time.Minute)
	client.Post("/two-factor-challenge", form("code", codeAt(t, secret, client, 0))).AssertRedirect("/login").AssertGuest()
}

func TestTheTwoFactorChallengeIsThrottled(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	secret, _ := withTwoFactor(t, client, &user)
	client.Travel(time.Minute)

	client.Post("/login", form("email", user.Email, "password", "password"))
	for range 5 {
		client.Post("/two-factor-challenge", form("code", "000000")).AssertInvalid("code")
	}
	client.Post("/two-factor-challenge", form("code", codeAt(t, secret, client, 0))).AssertInvalid("code").AssertGuest()
}

func TestOwnersWithoutTwoFactorCanOnlySetItUpOrLogOut(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := client.Create(factories.User)
	if _, err := db.Exec(client.Context(), `insert into organization_user (organization_id, user_id, role) values (?, ?, 'owner')`, org.ID, owner.ID); err != nil {
		t.Fatal(err)
	}
	as := login(client, owner.Email)

	for _, path := range []string{"/", "/settings", "/orgs/acme/projects", "/orgs/acme/members", "/organizations/create"} {
		as.Get(path).AssertRedirect("/settings/two-factor")
	}
	as.Post("/orgs/acme/projects", form("name", "Shop", "platform", "laravel")).AssertRedirect("/settings/two-factor")
	client.AssertDatabaseCount("projects", 0)
	as.Put("/settings/profile", form("name", "New")).AssertRedirect("/settings/two-factor")
	as.Get("/settings/two-factor").AssertOK().AssertProp("required", true)
	as.Post("/settings/two-factor", nil).AssertRedirect("/settings/two-factor")
	page := as.Get("/settings/two-factor").AssertOK().AssertPropMissing("auth.user.two_factor_secret")
	secret := page.Prop[string]("setup.secret")
	as.Put("/settings/two-factor", form("code", "000000")).AssertInvalid("code")
	as.Put("/settings/two-factor", form("code", codeAt(t, secret, client, 0))).AssertRedirect("/settings/two-factor")
	as.Get("/settings").AssertOK()
	client.Post("/logout", nil).AssertRedirect("/login")
}

func TestSensitiveActionsNeedARecentPassword(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	withTwoFactor(t, client, &user)
	as := client.ActingAs(&user).WithHeader("Referer", "http://example.com/settings/two-factor")

	as.Post("/settings/two-factor/recovery-codes", nil).AssertRedirect("/settings/two-factor").AssertFlash("confirmPassword", true)
	as.Delete("/settings/two-factor").AssertRedirect("/settings/two-factor").AssertFlash("confirmPassword", true)
	client.AssertDatabaseMissing("users", db.Values{"id": user.ID, "two_factor_secret": nil})

	as.Post("/confirm-password", form("password", "wrong-password")).AssertInvalid("password")
	as.Post("/confirm-password", form("password", "password")).AssertValid()
	as.Post("/settings/two-factor/recovery-codes", nil).AssertRedirect("/settings/two-factor")

	client.Travel(16 * time.Minute)
	as.Delete("/settings/two-factor").AssertFlash("confirmPassword", true)
	as.Post("/confirm-password", form("password", "password"))
	as.Delete("/settings/two-factor").AssertRedirect("/settings/two-factor")
	client.AssertDatabaseHas("users", db.Values{"id": user.ID, "two_factor_secret": nil})
}

func TestOwnersAndAdminsCannotTurnTwoFactorOff(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	as := client.ActingAs(&admin)

	as.Post("/confirm-password", form("password", "password"))
	as.Delete("/settings/two-factor").AssertInvalid("two_factor")
	client.AssertDatabaseMissing("users", db.Values{"id": admin.ID, "two_factor_confirmed_at": nil})
}

func TestPasswordResetSaysTheSameForUnknownEmails(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)

	client.Post("/forgot-password", form("email", user.Email)).AssertRedirect("/forgot-password").
		AssertFlash("status", "If that email has an account, we've sent it a reset link.")
	client.Post("/forgot-password", form("email", "nobody@example.com")).AssertRedirect("/forgot-password").
		AssertFlash("status", "If that email has an account, we've sent it a reset link.")
}

func TestPasswordResetIsThrottledPerIP(t *testing.T) {
	client := tests.New(t)

	for range 5 {
		client.Post("/forgot-password", form("email", "someone@example.com")).AssertValid()
	}
	client.Post("/forgot-password", form("email", "someone@example.com")).AssertInvalid("email")
	client.WithIP("203.0.113.9").Post("/forgot-password", form("email", "someone@example.com")).AssertValid()

	for range 5 {
		client.Post("/reset-password", form("token", "guess", "email", "someone@example.com",
			"password", strongPassword, "password_confirmation", strongPassword)).AssertInvalid("email")
	}
	throttled := client.Post("/reset-password", form("token", "guess", "email", "someone@example.com",
		"password", strongPassword, "password_confirmation", strongPassword)).Prop[string]("errors.email")
	if !strings.HasPrefix(throttled, "Too many attempts.") {
		t.Errorf("sixth reset attempt: %q", throttled)
	}
}

func TestChangingThePasswordKeepsThisSessionOnly(t *testing.T) {
	client := tests.New(t)
	user := client.Create(factories.User)
	laptop := login(client, user.Email)
	phone := login(client.NewBrowser(), user.Email)

	laptop.Put("/settings/password", form(
		"current_password", "password", "password", strongPassword, "password_confirmation", strongPassword,
	)).AssertRedirect("/settings")
	laptop.Get("/settings").AssertOK()
	phone.Get("/settings").AssertRedirect("/login")
}

// Two registrations in flight at once, on connections of their own: both
// saw no users, and the unique index on is_admin rejects the second admin as
// soon as the first commits. RegisterFirstUser turns that violation into
// ErrRegistrationClosed.
func TestConcurrentFirstRegistrationsCreateOneAdmin(t *testing.T) {
	client := tests.New(t)
	ctx := t.Context()
	url := config.From(client.Context()).Database.URL
	first, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	second, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Committed rows outlive the test's transaction: remove them.
		if _, err := first.Exec(context.Background(), `delete from users where email like 'race-%@example.com'`); err != nil {
			t.Error(err)
		}
		first.Close(context.Background())
		second.Close(context.Background())
	})

	register := `insert into users (name, email, password, is_admin) values ('Racer', $1, 'x', true)`
	tx1, err := first.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx1.Exec(ctx, register, "race-1@example.com"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() {
		_, err := second.Exec(ctx, register, "race-2@example.com")
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the second insert didn't wait for the first: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx1.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !strings.Contains(fmt.Sprint(err), "users_single_admin_unique") {
		t.Fatalf("second insert: %v, want a violation of users_single_admin_unique", err)
	}
}
