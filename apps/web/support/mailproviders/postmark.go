package mailproviders

import (
	"context"
	"strings"

	"go.laravel.com/httpclient"
	"go.laravel.com/mail"
)

// Postmark sends through Postmark's Email API with a server token.
type Postmark struct {
	Token string
}

type postmarkHeader struct {
	Name  string `json:"Name"`
	Value string `json:"Value"`
}

func (p Postmark) Send(ctx context.Context, email *mail.Email) error {
	if err := noAttachments("postmark", email); err != nil {
		return err
	}
	body := map[string]any{
		"From":          email.From.String(),
		"To":            strings.Join(addresses(email.To), ","),
		"Subject":       email.Subject,
		"HtmlBody":      email.HTML,
		"TextBody":      email.Text,
		"MessageStream": "outbound",
	}
	if len(email.CC) > 0 {
		body["Cc"] = strings.Join(addresses(email.CC), ",")
	}
	if len(email.BCC) > 0 {
		body["Bcc"] = strings.Join(addresses(email.BCC), ",")
	}
	if len(email.ReplyTo) > 0 {
		body["ReplyTo"] = strings.Join(addresses(email.ReplyTo), ",")
	}
	if len(email.Headers) > 0 {
		var headers []postmarkHeader
		for name, value := range email.Headers {
			headers = append(headers, postmarkHeader{name, value})
		}
		body["Headers"] = headers
	}
	_, err := httpclient.Header("X-Postmark-Server-Token", p.Token).Accept("application/json").
		JSON(body).EnsureSuccessful().Post(ctx, "https://api.postmarkapp.com/email")
	return failed("postmark", err, p.Token)
}
