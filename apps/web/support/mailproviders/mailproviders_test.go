package mailproviders_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/httpclienttest"
	"go.laravel.com/mail"

	"app/support/mailproviders"
	"app/tests"
)

const accountID = "0123456789abcdef0123456789abcdef"

func email() *mail.Email {
	return &mail.Email{
		From:    mail.Address{Name: "Ronda", Email: "ronda@example.com"},
		To:      []mail.Address{{Name: "Ada", Email: "a@example.com"}},
		Subject: "New issue",
		HTML:    "<p>Boom</p>",
		Text:    "Boom",
	}
}

func setup(t *testing.T) (context.Context, *httpclienttest.Fake) {
	t.Helper()
	client := tests.New(t)
	return client.Context(), httpclienttest.New(client)
}

func TestPostmarkSends(t *testing.T) {
	ctx, fake := setup(t)
	if err := (mailproviders.Postmark{Token: "tok"}).Send(ctx, email()); err != nil {
		t.Fatal(err)
	}
	fake.AssertSentCount(1)
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		body := req.Data()
		return req.Method == "POST" && req.URL == "https://api.postmarkapp.com/email" &&
			req.HasHeader("X-Postmark-Server-Token", "tok") &&
			body["To"] == `"Ada" <a@example.com>` && body["Subject"] == "New issue" &&
			body["HtmlBody"] == "<p>Boom</p>" && body["TextBody"] == "Boom" && body["MessageStream"] == "outbound"
	})
}

func TestMailgunSendsMIME(t *testing.T) {
	ctx, fake := setup(t)
	if err := (mailproviders.Mailgun{Key: "tok", Domain: "mg.example.com", Region: "eu"}).Send(ctx, email()); err != nil {
		t.Fatal(err)
	}
	fake.AssertSentCount(1)
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		user, password, ok := basicAuth(req)
		return req.URL == "https://api.eu.mailgun.net/v3/mg.example.com/messages.mime" &&
			ok && user == "api" && password == "tok" &&
			req.Data()["to"] != nil && req.HasFile("message", "message.mime") &&
			strings.Contains(string(req.Files[0].Contents), "Subject: New issue")
	})
}

func TestMailgunRejectsBadDomain(t *testing.T) {
	ctx, fake := setup(t)
	if err := (mailproviders.Mailgun{Key: "tok", Domain: "evil.com/../x", Region: "us"}).Send(ctx, email()); err == nil {
		t.Error("a domain with a path was accepted")
	}
	fake.AssertNothingSent()
}

func TestMailjetSends(t *testing.T) {
	ctx, fake := setup(t)
	if err := (mailproviders.Mailjet{Key: "key", Secret: "secret"}).Send(ctx, email()); err != nil {
		t.Fatal(err)
	}
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		user, password, ok := basicAuth(req)
		body, err := req.JSON[struct {
			Messages []struct {
				To       []struct{ Email, Name string }
				HTMLPart string
				TextPart string
			}
		}]()
		return err == nil && req.URL == "https://api.mailjet.com/v3.1/send" && ok && user == "key" && password == "secret" &&
			len(body.Messages) == 1 && body.Messages[0].To[0].Email == "a@example.com" &&
			body.Messages[0].HTMLPart == "<p>Boom</p>" && body.Messages[0].TextPart == "Boom"
	})
}

func TestCloudflareSends(t *testing.T) {
	ctx, fake := setup(t)
	if err := (mailproviders.Cloudflare{AccountID: accountID, Token: "tok"}).Send(ctx, email()); err != nil {
		t.Fatal(err)
	}
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		body, err := req.JSON[struct {
			From struct {
				Address string `json:"address"`
			} `json:"from"`
			To []struct {
				Address string `json:"address"`
			} `json:"to"`
			HTML string `json:"html"`
			Text string `json:"text"`
		}]()
		return err == nil &&
			req.URL == "https://api.cloudflare.com/client/v4/accounts/"+accountID+"/email/sending/send" &&
			req.HasHeader("Authorization", "Bearer tok") &&
			body.From.Address == "ronda@example.com" && body.To[0].Address == "a@example.com" &&
			body.HTML == "<p>Boom</p>" && body.Text == "Boom"
	})
}

func TestCloudflareRejectsBadAccountID(t *testing.T) {
	ctx, fake := setup(t)
	if err := (mailproviders.Cloudflare{AccountID: "../x", Token: "tok"}).Send(ctx, email()); err == nil {
		t.Error("a bad account ID was accepted")
	}
	fake.AssertNothingSent()
}

// A provider may echo the request, credentials included, in its error.
func TestProviderErrorsHaveNoSecrets(t *testing.T) {
	for name, transport := range map[string]mail.Transport{
		"postmark":   mailproviders.Postmark{Token: "tok-secret"},
		"mailgun":    mailproviders.Mailgun{Key: "tok-secret", Domain: "mg.example.com", Region: "us"},
		"mailjet":    mailproviders.Mailjet{Key: "key", Secret: "tok-secret"},
		"cloudflare": mailproviders.Cloudflare{AccountID: accountID, Token: "tok-secret"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, fake := setup(t)
			fake.Respond("*", httpclienttest.Text("bad credentials tok-secret").WithStatus(401))
			err := transport.Send(ctx, email())
			if err == nil {
				t.Fatal("a 401 was not an error")
			}
			if strings.Contains(err.Error(), "tok-secret") {
				t.Errorf("the error has the secret: %v", err)
			}
			if !strings.Contains(err.Error(), "401") {
				t.Errorf("the error lost the status: %v", err)
			}
		})
	}
}

func TestAttachmentsAreRefused(t *testing.T) {
	ctx, fake := setup(t)
	e := email()
	e.Attachments = []mail.Attachment{{}}
	if err := (mailproviders.Postmark{Token: "tok"}).Send(ctx, e); err == nil {
		t.Error("an attachment was accepted")
	}
	fake.AssertNothingSent()
}

func TestValidators(t *testing.T) {
	for _, tt := range []struct {
		domain string
		ok     bool
	}{{"mg.example.com", true}, {"example.com", true}, {"evil.com/x", false}, {"", false}, {"a..b", false}, {"-a.com", false}} {
		if got := mailproviders.ValidDomain(tt.domain); got != tt.ok {
			t.Errorf("ValidDomain(%q) = %v", tt.domain, got)
		}
	}
	for _, tt := range []struct {
		id string
		ok bool
	}{{accountID, true}, {strings.ToUpper(accountID), false}, {"abc", false}, {accountID + "/x", false}} {
		if got := mailproviders.ValidAccountID(tt.id); got != tt.ok {
			t.Errorf("ValidAccountID(%q) = %v", tt.id, got)
		}
	}
}

func basicAuth(req *httpclienttest.Request) (string, string, bool) {
	r := &http.Request{Header: req.Header}
	return r.BasicAuth()
}
