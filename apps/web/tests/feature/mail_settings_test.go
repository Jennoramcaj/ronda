package feature_test

import (
	"context"
	"strings"
	"testing"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/mail"

	"app/actions"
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
