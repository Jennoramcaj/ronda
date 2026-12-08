package feature_test

import (
	"strings"
	"testing"

	"go.laravel.com/mail"

	"app/mails"
	"app/tests"
)

func TestMailsRenderInTheCommonLayout(t *testing.T) {
	client := tests.New(t)
	for _, m := range []mail.Mailable{
		mails.ResetPassword{Name: "Ada", Link: "http://localhost/reset-password/x", Minutes: 60},
		mails.Invitation{Organization: "Acme", Role: "member", InvitedBy: "Ada", Token: "t"},
		mails.EmailChangeRequested{Name: "Ada", NewEmail: "new@example.com"},
		mails.Alert{Test: true, Channel: "Owners and admins", Organization: "Acme", Subject: "[Ronda] Test notification"},
	} {
		email, err := mail.Render(client.Context(), m)
		if err != nil {
			t.Fatalf("%T: %v", m, err)
		}
		if !strings.Contains(email.HTML, "Account settings") || email.Text == "" {
			t.Errorf("%T: no common footer or no text body", m)
		}
	}
}

// Titles and culprits come from SDKs: the HTML escapes them and the subject never has them.
func TestAlertMailEscapesHostileTitles(t *testing.T) {
	client := tests.New(t)
	hostile := `<script>alert(1)</script> @everyone <!here>`
	email, err := mail.Render(client.Context(), mails.Alert{
		Organization: "Acme", Project: "Shop", Headline: "New issue", Subject: "[Ronda] New issue in Shop",
		Issues: []mails.AlertLine{{Kind: "new", Title: hostile, Culprit: `"><img src=x onerror=alert(1)>`, Level: "error", TimesSeen: 1, URL: "http://localhost/orgs/acme/projects/shop/issues/1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"<script>", "<img", "<!here>"} {
		if strings.Contains(email.HTML, raw) {
			t.Errorf("HTML contains %q unescaped", raw)
		}
	}
	if !strings.Contains(email.HTML, "&lt;script&gt;") || !strings.Contains(email.Text, "<script>alert(1)</script>") {
		t.Error("the title is missing from the HTML or the text body")
	}
	if strings.Contains(email.Subject, "script") {
		t.Errorf("subject = %q", email.Subject)
	}
}
