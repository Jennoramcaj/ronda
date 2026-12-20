package feature_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"

	"app/actions"
	"app/bootstrap"
	"app/database/factories"
	"app/mails"
	"app/tests"
)

func saveMail(t *testing.T, ctx context.Context, in actions.MailInput, userID int64) {
	t.Helper()
	if errs := in.Errors(); len(errs) > 0 {
		t.Fatalf("input errors: %v", errs)
	}
	if err := actions.SaveMailSettings(ctx, in, userID); err != nil {
		t.Fatal(err)
	}
}

func currentMail(t *testing.T, ctx context.Context) actions.MailSettings {
	t.Helper()
	s, err := actions.CurrentMailSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func postmarkInput(token string) actions.MailInput {
	return actions.MailInput{Provider: "postmark", FromAddress: "ronda@example.com", FromName: "Ronda",
		Fields: map[string]string{"server_token": token}}
}

func TestSaveMailSettingsKeepsSecretForSameProvider(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	ctx := client.Context()

	saveMail(t, ctx, postmarkInput("a"), admin.ID)
	in := postmarkInput("")
	in.FromAddress = "alerts@example.com"
	if err := actions.SaveMailSettings(ctx, in, admin.ID); err != nil {
		t.Fatal(err)
	}

	s := currentMail(t, ctx)
	if s.Fields["server_token"] != "a" || s.FromAddress != "alerts@example.com" || s.Provider != "postmark" {
		t.Errorf("settings = %+v", s)
	}
	if s.UpdatedBy == nil || *s.UpdatedBy != admin.Name || s.UpdatedAt == nil {
		t.Errorf("updated by %v at %v", s.UpdatedBy, s.UpdatedAt)
	}
}

func TestSaveMailSettingsDropsSecretsOnProviderChange(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	ctx := client.Context()

	saveMail(t, ctx, postmarkInput("a"), admin.ID)
	saveMail(t, ctx, actions.MailInput{Provider: "mailjet", FromAddress: "ronda@example.com",
		Fields: map[string]string{"api_key": "k", "secret_key": "s"}}, admin.ID)

	s := currentMail(t, ctx)
	if _, ok := s.Fields["server_token"]; ok || s.Fields["api_key"] != "k" || s.Fields["secret_key"] != "s" {
		t.Errorf("fields = %v", s.Fields)
	}
}

// A secret left empty is kept only when one is stored for the same provider.
func TestSaveMailSettingsNeedsTheSecretOfANewProvider(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	ctx := client.Context()

	saveMail(t, ctx, postmarkInput("a"), admin.ID)
	err := actions.SaveMailSettings(ctx, actions.MailInput{Provider: "resend", FromAddress: "ronda@example.com",
		Fields: map[string]string{}}, admin.ID)
	errs, ok := err.(actions.MailErrors)
	if !ok || errs["fields.api_key"] == "" {
		t.Errorf("SaveMailSettings = %v, want an error on fields.api_key", err)
	}
}

func TestMailInputErrors(t *testing.T) {
	smtp := func(overrides map[string]string) map[string]string {
		f := map[string]string{"host": "smtp.example.com", "port": "587", "username": "u", "password": "p", "encryption": "starttls"}
		for k, v := range overrides {
			f[k] = v
		}
		return f
	}
	for _, tt := range []struct {
		name string
		in   actions.MailInput
		key  string
	}{
		{"unknown provider", actions.MailInput{Provider: "sendgrid", FromAddress: "a@example.com"}, "provider"},
		{"smtp without host", actions.MailInput{Provider: "smtp", FromAddress: "a@example.com", Fields: smtp(map[string]string{"host": ""})}, "fields.host"},
		{"smtp in clear", actions.MailInput{Provider: "smtp", FromAddress: "a@example.com", Fields: smtp(map[string]string{"encryption": "none"})}, "fields.encryption"},
		{"port 0", actions.MailInput{Provider: "smtp", FromAddress: "a@example.com", Fields: smtp(map[string]string{"port": "0"})}, "fields.port"},
		{"bad sender", actions.MailInput{Provider: "postmark", FromAddress: "not an email", Fields: map[string]string{"server_token": "t"}}, "from_address"},
		{"sender with a line break", actions.MailInput{Provider: "postmark", FromAddress: "a@example.com", FromName: "R\r\nBcc: x@y", Fields: map[string]string{"server_token": "t"}}, "from_name"},
		{"mailgun domain with a path", actions.MailInput{Provider: "mailgun", FromAddress: "a@example.com", Fields: map[string]string{"api_key": "k", "domain": "a/b", "region": "us"}}, "fields.domain"},
		{"mailgun region", actions.MailInput{Provider: "mailgun", FromAddress: "a@example.com", Fields: map[string]string{"api_key": "k", "domain": "mg.example.com", "region": "asia"}}, "fields.region"},
		{"cloudflare account", actions.MailInput{Provider: "cloudflare", FromAddress: "a@example.com", Fields: map[string]string{"account_id": "xyz", "api_token": "t"}}, "fields.account_id"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if errs := tt.in.Errors(); errs[tt.key] == "" {
				t.Errorf("Errors() = %v, want one on %s", errs, tt.key)
			}
		})
	}
	ok := actions.MailInput{Provider: "smtp", FromAddress: "a@example.com", Fields: smtp(nil)}
	if errs := ok.Errors(); len(errs) > 0 {
		t.Errorf("valid smtp input: %v", errs)
	}
	none := actions.MailInput{Provider: "none"}
	if errs := none.Errors(); len(errs) > 0 {
		t.Errorf("none needs nothing: %v", errs)
	}
}

func TestMailSettingsAreEncrypted(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	ctx := client.Context()

	saveMail(t, ctx, postmarkInput("very-secret-token"), admin.ID)
	stored, err := db.SelectOne[string](ctx, `select mail_config from instance_settings`)
	if err != nil {
		t.Fatal(err)
	}
	if stored == "" || strings.Contains(stored, "very-secret-token") || strings.Contains(stored, "server_token") {
		t.Errorf("mail_config in the clear: %q", stored)
	}
}

func TestUnreadableMailSettings(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	if _, err := db.Exec(ctx, `update instance_settings set mail_provider = 'postmark', mail_from_address = 'ronda@example.com',
		mail_config = 'garbage'`); err != nil {
		t.Fatal(err)
	}

	s := currentMail(t, ctx)
	if !s.Unreadable || s.Provider != "postmark" || len(s.Fields) != 0 {
		t.Errorf("settings = %+v", s)
	}
	err := actions.PanelMailer{}.Send(ctx, testEmail())
	if err == nil || !strings.Contains(err.Error(), "APP_KEY") {
		t.Errorf("Send = %v, want the APP_KEY error", err)
	}
}

func testEmail() *mail.Email {
	return &mail.Email{
		From: mail.Address{Email: "hello@example.com"}, To: []mail.Address{{Email: "ada@example.com"}},
		Subject: "Hi", Text: "Hi", HTML: "<p>Hi</p>",
	}
}

func TestPanelMailerPicksUpChanges(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	ctx := client.Context()
	fake := httpclienttest.New(client)

	saveMail(t, ctx, postmarkInput("tok"), admin.ID)
	if err := (actions.PanelMailer{}).Send(ctx, testEmail()); err != nil {
		t.Fatal(err)
	}
	saveMail(t, ctx, actions.MailInput{Provider: "mailjet", FromAddress: "alerts@example.com", FromName: "Alerts",
		Fields: map[string]string{"api_key": "k", "secret_key": "s"}}, admin.ID)
	if err := (actions.PanelMailer{}).Send(ctx, testEmail()); err != nil {
		t.Fatal(err)
	}

	sent := fake.Sent()
	if len(sent) != 2 || !strings.Contains(sent[0].URL, "postmarkapp.com") || !strings.Contains(sent[1].URL, "mailjet.com") {
		t.Fatalf("sent = %v", sent)
	}
	if from := sent[0].Data()["From"]; from != `"Ronda" <ronda@example.com>` {
		t.Errorf("postmark From = %v", from)
	}
	if !strings.Contains(string(sent[1].Body), "alerts@example.com") {
		t.Errorf("mailjet body without the panel's sender: %s", sent[1].Body)
	}
}

func TestPanelMailerWithoutProviderWritesTheLog(t *testing.T) {
	client := tests.New(t)
	fake := httpclienttest.New(client)
	if err := (actions.PanelMailer{}).Send(client.Context(), testEmail()); err != nil {
		t.Fatal(err)
	}
	fake.AssertNothingSent()
}

func TestEnvMailer(t *testing.T) {
	for _, tt := range []struct {
		env      map[string]string
		mailer   string
		inferred bool
	}{
		{map[string]string{"MAIL_MAILER": "ses"}, "ses", false},
		{map[string]string{"MAIL_MAILER": "SMTP"}, "smtp", false},
		{map[string]string{"MAIL_MAILER": "", "MAIL_HOST": "smtp.example.com"}, "smtp", true},
		{map[string]string{"MAIL_MAILER": "", "MAIL_HOST": ""}, "", false},
	} {
		mailer, inferred := actions.EnvMailer(config.NewEnv(tt.env))
		if mailer != tt.mailer || inferred != tt.inferred {
			t.Errorf("%v: EnvMailer = %q, %v; want %q, %v", tt.env, mailer, inferred, tt.mailer, tt.inferred)
		}
	}
}

// Panel mode: the environment sets no mailer.
func panelMode(t *testing.T) *laraveltest.Client {
	return tests.New(t, laraveltest.Env(map[string]string{"MAIL_MAILER": "", "MAIL_HOST": ""}))
}

func TestPanelModeIsTheDefaultMailer(t *testing.T) {
	client := panelMode(t)
	admin := instanceAdmin(t, client)
	fake := httpclienttest.New(client)
	saveMail(t, client.Context(), postmarkInput("tok"), admin.ID)

	if err := actions.SendTestMail(client.Context(), &admin); err != nil {
		t.Fatal(err)
	}
	fake.AssertSentCount(1)
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		return strings.Contains(req.URL, "postmarkapp.com") && req.Data()["From"] == `"Ronda" <ronda@example.com>`
	})
}

// A mail queued for smtp before the switch to the panel still goes out.
func TestQueuedSMTPMailGoesThroughThePanel(t *testing.T) {
	client := panelMode(t)
	admin := instanceAdmin(t, client)
	fake := httpclienttest.New(client)
	saveMail(t, client.Context(), postmarkInput("tok"), admin.ID)

	if err := mail.Use("smtp").To(&admin).Send(client.Context(), mails.TestMail{Name: admin.Name}); err != nil {
		t.Fatal(err)
	}
	fake.AssertSentCount(1)
}

func TestEnvModeRequiresFromAddress(t *testing.T) {
	for _, tt := range []struct {
		env map[string]string
		ok  bool
	}{
		{map[string]string{"MAIL_MAILER": "resend"}, false},
		{map[string]string{"MAIL_MAILER": "resend", "MAIL_FROM_ADDRESS": "ronda@example.com"}, true},
		{map[string]string{"MAIL_MAILER": "log"}, true},
		{map[string]string{"MAIL_MAILER": ""}, true},
		{map[string]string{"MAIL_MAILER": "smtp", "MAIL_FROM_ADDRESS": "ronda@example.com", "MAIL_HOST": "smtp.example.com", "MAIL_ENCRYPTION": "none"}, false},
		{map[string]string{"MAIL_MAILER": "", "MAIL_HOST": "smtp.example.com", "MAIL_ENCRYPTION": "starttls", "MAIL_FROM_ADDRESS": "ronda@example.com"}, true},
	} {
		if err := bootstrap.CheckMailEnv(config.NewEnv(tt.env)); (err == nil) != tt.ok {
			t.Errorf("%v: CheckMailEnv = %v, want ok %v", tt.env, err, tt.ok)
		}
	}
}

func TestMailNeedsSetupProp(t *testing.T) {
	client := panelMode(t)
	admin := instanceAdmin(t, client)
	member := client.Create(factories.User)

	client.ActingAs(&admin).Get("/admin/retention").AssertOK().AssertProp("mailNeedsSetup", true)
	client.ActingAs(&member).Get("/settings").AssertOK().AssertPropMissing("mailNeedsSetup")

	saveMail(t, client.Context(), postmarkInput("tok"), admin.ID)
	client.ActingAs(&admin).Get("/admin/retention").AssertOK().AssertProp("mailNeedsSetup", false)
}

// In environment mode only log in production needs a warning.
func TestMailNeedsSetupInEnvMode(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	for _, tt := range []struct {
		mailer     string
		production bool
		want       bool
	}{{"log", true, true}, {"log", false, false}, {"smtp", true, false}} {
		if got, err := actions.MailNeedsSetup(ctx, tt.mailer, tt.production); err != nil || got != tt.want {
			t.Errorf("MailNeedsSetup(%q, %v) = %v, %v", tt.mailer, tt.production, got, err)
		}
	}
}

func postmarkBody(token string) map[string]any {
	return map[string]any{"provider": "postmark", "from_address": "ronda@example.com", "from_name": "Ronda",
		"fields": map[string]string{"server_token": token}}
}

func TestMailPageHidesSecrets(t *testing.T) {
	client := panelMode(t)
	admin := instanceAdmin(t, client)
	saveMail(t, client.Context(), postmarkInput("very-secret-token"), admin.ID)

	page := client.ActingAs(&admin).Get("/admin/mail").AssertOK().AssertInertia("admin/Mail").
		AssertProp("settings.secrets_set.server_token", true).AssertProp("settings.provider", "postmark").
		AssertProp("env", nil)
	if strings.Contains(page.Body, "very-secret-token") {
		t.Error("the page has the token")
	}
}

func TestMailPageLockedByEnvironment(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	as := confirmed(client, &admin)
	as.Get("/admin/mail").AssertOK().AssertProp("env.mailer", "log")
	as.PutJSON("/admin/mail", postmarkBody("tok")).AssertForbidden()
	if s := currentMail(t, client.Context()); s.Provider != "" {
		t.Errorf("saved in environment mode: %+v", s)
	}
}

func TestMailSaveNeedsPassword(t *testing.T) {
	client := panelMode(t)
	admin := instanceAdmin(t, client)
	// A JSON request gets 423; the Inertia form gets the password dialog (as for the retention).
	client.ActingAs(&admin).PutJSON("/admin/mail", postmarkBody("tok")).AssertStatus(http.StatusLocked)
	if s := currentMail(t, client.Context()); s.Provider != "" {
		t.Fatalf("saved without the password: %+v", s)
	}

	as := confirmed(client, &admin)
	as.PutJSON("/admin/mail", postmarkBody("tok")).AssertRedirect("/admin/mail")
	if s := currentMail(t, client.Context()); s.Provider != "postmark" || s.Fields["server_token"] != "tok" {
		t.Errorf("settings = %+v", s)
	}
	as.PutJSON("/admin/mail", map[string]any{"provider": "smtp", "from_address": "x"}).AssertInvalid("from_address", "fields.host")
}

func TestTestMailRateLimited(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	as := client.ActingAs(&admin)
	for range 5 {
		as.Post("/admin/mail/test", nil).AssertRedirect("/admin/mail").AssertFlash("status", "Test mail sent to "+admin.Email+".")
	}
	as.Post("/admin/mail/test", nil).AssertFlash("status", "Too many test mails: try again in a minute.")
}

func TestTestMailReportsFailure(t *testing.T) {
	client := panelMode(t)
	admin := instanceAdmin(t, client)
	fake := httpclienttest.New(client)
	fake.Respond("*", httpclienttest.Text("bad token tok-secret").WithStatus(422))
	saveMail(t, client.Context(), postmarkInput("tok-secret"), admin.ID)

	res := client.ActingAs(&admin).Post("/admin/mail/test", nil).AssertRedirect("/admin/mail")
	status := res.Flash[string]("status")
	if !strings.HasPrefix(status, "The test mail failed:") || strings.Contains(status, "tok-secret") {
		t.Errorf("flash = %q", status)
	}
}

// The stored SMTP password goes only to the server it was typed for: a new
// host, port or username needs it again, or the password would be readable
// by pointing the host at one's own server.
func TestSMTPPasswordKeptOnlyForTheSameServer(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	ctx := client.Context()
	smtp := func(host, port, username, password string) actions.MailInput {
		return actions.MailInput{Provider: "smtp", FromAddress: "ronda@example.com", Fields: map[string]string{
			"host": host, "port": port, "username": username, "password": password, "encryption": "starttls"}}
	}
	saveMail(t, ctx, smtp("smtp.example.com", "587", "u", "secret"), admin.ID)
	saveMail(t, ctx, smtp("smtp.example.com", "587", "u", ""), admin.ID)
	if s := currentMail(t, ctx); s.Fields["password"] != "secret" {
		t.Fatalf("same server: password = %q", s.Fields["password"])
	}
	for _, in := range []actions.MailInput{
		smtp("evil.example.net", "587", "u", ""),
		smtp("smtp.example.com", "2525", "u", ""),
		smtp("smtp.example.com", "587", "other", ""),
	} {
		err := actions.SaveMailSettings(ctx, in, admin.ID)
		if errs, ok := err.(actions.MailErrors); !ok || errs["fields.password"] == "" {
			t.Errorf("%v: SaveMailSettings = %v, want the password asked again", in.Fields, err)
		}
	}
	if s := currentMail(t, ctx); s.Fields["host"] != "smtp.example.com" {
		t.Errorf("a refused save changed the settings: %v", s.Fields)
	}
}
