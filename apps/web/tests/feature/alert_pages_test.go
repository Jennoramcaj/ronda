package feature_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"
	"go.laravel.com/model"

	"app/actions"
	"app/database/factories"
	"app/handlers/emailchanges"
	"app/mails"
	"app/models"
	"app/tests"
)

func TestChannelPagesNeverCarryTheURLOrSecret(t *testing.T) {
	client := tests.New(t)
	newWebhookServer(t, client) // lets channels point at a local address
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	user := member(t, client, &org, models.Member)
	as := client.ActingAs(&admin).WithHeader("Referer", "http://example.com/orgs/acme/alerts")

	secretURL := "https://hooks.example.com/services/T000/B000/SECRET-PATH"
	res := as.Post("/orgs/acme/alerts/channels", form("name", "Ops", "type", "webhook", "format", "generic", "url", secretURL)).
		AssertRedirect("/orgs/acme/alerts")
	secret := res.Flash[string]("webhookSecret")
	if !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("secret = %q", secret)
	}
	c, err := model.Query[models.AlertChannel]().WhereEq("name", "Ops").First(client.Context())
	if err != nil || c.Settings().URL != secretURL || c.Settings().Secret != secret {
		t.Fatalf("channel = %+v, %v", c.Settings(), err)
	}

	for _, page := range []string{
		as.Get("/orgs/acme/alerts").AssertOK().AssertProp("channels.0.url", "https://hooks.example.com/…").Body,
		client.ActingAs(&user).Get("/orgs/acme/alerts").AssertOK().AssertProp("canManage", false).Body,
	} {
		for _, leak := range []string{"SECRET-PATH", secret} {
			if strings.Contains(page, leak) {
				t.Errorf("the alerts page contains %q", leak)
			}
		}
	}

	// An update without a URL keeps it and the secret; a new secret replaces the old.
	as.Put(fmt.Sprintf("/orgs/acme/alerts/channels/%d", c.ID), form("name", "Ops team", "format", "slack")).AssertRedirect("/orgs/acme/alerts")
	c, _ = model.Find[models.AlertChannel](client.Context(), c.ID)
	if c.Name != "Ops team" || c.Settings().URL != secretURL || c.Settings().Format != models.SlackFormat || c.Type != models.WebhookChannel {
		t.Errorf("after update: %s %+v", c.Name, c.Settings())
	}
	as.Post(fmt.Sprintf("/orgs/acme/alerts/channels/%d/secret", c.ID), nil).AssertNotFound() // slack has no secret

	as.Post("/orgs/acme/alerts/channels", form("name", "Lan", "type", "webhook", "format", "slack", "url", "https://10.0.0.1/hook")).AssertValid()
	as.Post("/orgs/acme/alerts/channels", form("name", "Plain", "type", "webhook", "format", "slack", "url", "http://hooks.example.com/x")).AssertInvalid("url")
	as.Post("/orgs/acme/alerts/channels", form("name", "Nobody", "type", "email")).AssertInvalid("roles")
	as.Post("/orgs/acme/alerts/channels", form("name", "Typeless")).AssertInvalid("type")
	as.Post("/orgs/acme/alerts/channels", form("name", "Bad", "type", "email", "roles[]", "root")).AssertInvalid("roles.0")
}

func TestPrivateWebhookURLsAreRefusedOnSave(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	for _, url := range []string{"https://10.0.0.1/hook", "https://169.254.169.254/", "https://[::1]/"} {
		client.ActingAs(&admin).Post("/orgs/acme/alerts/channels", form("name", "Lan", "type", "webhook", "format", "slack", "url", url)).AssertInvalid("url")
	}
	client.AssertDatabaseCount("alert_channels", 0)
}

func TestTestNotificationsSendAtOnce(t *testing.T) {
	client := tests.New(t)
	server := newWebhookServer(t, client)
	sent := mailtest.New(client)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	email, _ := actions.CreateDefaultChannel(client.Context(), &org)
	hook := channel(t, client, &org, "Hook", models.ChannelConfig{URL: server.URL + "/x", Format: models.SlackFormat})
	as := client.ActingAs(&admin)

	as.Post(fmt.Sprintf("/orgs/acme/alerts/channels/%d/tests", email.ID), nil).AssertFlash("status", "Test notification sent.")
	sent.AssertSent(func(m mails.Alert, e *mail.Email) bool { return m.Test && e.Subject == "[Ronda] Test notification" })
	as.Post(fmt.Sprintf("/orgs/acme/alerts/channels/%d/tests", hook.ID), nil).AssertFlash("status", "Test notification sent.")
	if len(server.bodies) != 1 || !strings.Contains(server.bodies[0], "Test notification") {
		t.Errorf("webhook bodies = %v", server.bodies)
	}

	server.status = 500
	as.Post(fmt.Sprintf("/orgs/acme/alerts/channels/%d/tests", hook.ID), nil).
		AssertFlash("status", "The test notification failed: the webhook answered 500")
	client.AssertDatabaseHas("alert_deliveries", db.Values{"channel_id": hook.ID, "test": true, "status": "failed", "attempts": 1})
	client.AssertDatabaseCount("issue_activity", 0)

	// At most 5 a minute per user: each holds a request and a connection for
	// up to 5 s (docs/security-review.md, outbound 3).
	server.status = 200
	for range 2 {
		as.Post(fmt.Sprintf("/orgs/acme/alerts/channels/%d/tests", hook.ID), nil).AssertFlash("status", "Test notification sent.")
	}
	as.Post(fmt.Sprintf("/orgs/acme/alerts/channels/%d/tests", hook.ID), nil).
		AssertFlash("status", "Too many test notifications: try again in a minute.")
	client.AssertDatabaseCount("alert_deliveries", 5)
}

func TestRulesUseOnlyChannelsOfTheOrganization(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	beta := organization(t, client, "Beta")
	admin := member(t, client, &org, models.Admin)
	mine, _ := actions.CreateDefaultChannel(client.Context(), &org)
	theirs, _ := actions.CreateDefaultChannel(client.Context(), &beta)
	p := project(t, client, &org, "Shop")
	as := client.ActingAs(&admin)

	as.Post("/orgs/acme/projects/shop/alerts", form("name", "Leak", "triggers[]", "new", "channel_ids[]", fmt.Sprint(theirs.ID))).AssertInvalid("channel_ids")
	as.Post("/orgs/acme/projects/shop/alerts", form("name", "Bad", "triggers[]", "deleted", "channel_ids[]", fmt.Sprint(mine.ID))).AssertInvalid("triggers.0")
	as.Post("/orgs/acme/projects/shop/alerts", form("name", "Prod", "triggers[]", "regressed", "environments[]", "production",
		"environments[]", "(none)", "channel_ids[]", fmt.Sprint(mine.ID), "enabled", "1")).AssertRedirect("/orgs/acme/projects/shop/alerts")

	r, err := model.Query[models.AlertRule]().WhereEq("project_id", p.ID).WhereEq("name", "Prod").First(client.Context())
	if err != nil || strings.Join(r.Environments, ",") != ",production" || strings.Join(r.Triggers, ",") != "regressed" || !r.Enabled {
		t.Fatalf("rule = %+v, %v", r, err)
	}
	as.Get("/orgs/acme/projects/shop/alerts").AssertOK().AssertInertia("projects/Alerts").
		AssertProp("rules.1.channel_ids", []int64{mine.ID}).AssertProp("rules.1.environments", []string{"", "production"})

	// The channel lists the rules that send to it, so a channel nothing uses shows.
	used := as.Get("/orgs/acme/alerts").AssertOK().Prop[[]map[string]any]("channels.0.rules")
	if len(used) != 2 || used[1]["name"] != "Prod" || used[1]["project"] != "Shop" || used[1]["project_slug"] != "shop" {
		t.Errorf("channel rules = %v", used)
	}
}

func TestEmailChange(t *testing.T) {
	client := tests.New(t)
	sent := mailtest.New(client)
	user := client.Create(factories.User)
	other := client.Create(factories.User)
	as := client.ActingAs(&user).WithHeader("Referer", "http://example.com/settings")

	as.Put("/settings/email", form("email", "new@example.com")).AssertFlash("confirmPassword", true)
	sent.AssertNothingSent()
	as.Post("/confirm-password", form("password", "password"))
	as.Put("/settings/email", form("email", user.Email)).AssertInvalid("email")
	as.Put("/settings/email", form("email", "new@example.com")).AssertRedirect("/settings").AssertFlash("status", emailchanges.Sent)

	verifications := sent.Queued[mails.EmailChangeVerification]()
	if len(verifications) != 1 || verifications[0].To[0].Email != "new@example.com" {
		t.Fatalf("verifications = %+v", verifications)
	}
	sent.AssertQueued(func(m mails.EmailChangeRequested, e mail.QueuedEmail) bool {
		return e.To[0].Email == user.Email && m.NewEmail == "new@example.com"
	})
	token := verifications[0].Mailable.Token
	client.AssertDatabaseMissing("email_changes", db.Values{"token_hash": token}) // only its hash is stored
	link := "/email-changes/" + token

	// Someone else's session can't use the link.
	client.ActingAs(&other).Get(link).AssertRedirect("/settings")
	client.AssertDatabaseHas("users", db.Values{"id": user.ID, "email": user.Email})

	as.Get(link).AssertRedirect("/settings").AssertFlash("status", "Your email address is now new@example.com.")
	client.AssertDatabaseHas("users", db.Values{"id": user.ID, "email": "new@example.com"})
	client.AssertDatabaseMissing("users", db.Values{"id": user.ID, "email_verified_at": nil})
	as.Get(link).AssertFlash("status", "This link is not valid: it expired, was already used, or belongs to another account.")

	// Expired after 60 minutes.
	as.Put("/settings/email", form("email", "later@example.com"))
	late := sent.Queued[mails.EmailChangeVerification]()[1].Mailable.Token
	client.Travel(61 * time.Minute)
	as.Post("/confirm-password", form("password", "password"))
	as.Get("/email-changes/" + late)
	client.AssertDatabaseHas("users", db.Values{"id": user.ID, "email": "new@example.com"})

	// An address another account uses: the same answer, and no email to it.
	as.Put("/settings/email", form("email", other.Email)).AssertFlash("status", emailchanges.Sent)
	if n := len(sent.Queued[mails.EmailChangeVerification]()); n != 2 {
		t.Errorf("%d verifications, want still 2", n)
	}
}

func TestVerificationEmailRenders(t *testing.T) {
	client := tests.New(t)
	email, err := mail.Render(client.Context(), mails.EmailChangeVerification{Name: "Ada", Email: "new@example.com", Token: "abc"})
	if err != nil || !strings.Contains(email.HTML, "/email-changes/abc") {
		t.Fatalf("render: %v", err)
	}
}

func TestMutingAlerts(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	beta := organization(t, client, "Beta")
	user := member(t, client, &org, models.Member)
	as := client.ActingAs(&user).WithHeader("Referer", "http://example.com/settings")

	as.Put("/settings/notifications", form("organization_id", fmt.Sprint(org.ID), "muted", "1")).AssertRedirect("/settings")
	client.AssertDatabaseHas("organization_user", db.Values{"user_id": user.ID, "organization_id": org.ID, "alerts_muted": true})
	as.Get("/settings").AssertProp("alertMutes.0.muted", true)
	as.Put("/settings/notifications", form("organization_id", fmt.Sprint(beta.ID), "muted", "1")).AssertNotFound()
	as.Put("/settings/notifications", form("organization_id", fmt.Sprint(org.ID), "muted", "0"))
	client.AssertDatabaseHas("organization_user", db.Values{"user_id": user.ID, "organization_id": org.ID, "alerts_muted": false})
}
