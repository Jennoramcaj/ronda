package mailproviders

import (
	"context"
	"errors"

	"go.laravel.com/httpclient"
	"go.laravel.com/mail"
)

// Cloudflare sends through Cloudflare Email Service's REST API (in beta) with
// an account ID and an API token with the Email Sending Write permission.
type Cloudflare struct {
	AccountID string
	Token     string
}

type cloudflareAddress struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
}

func cloudflareAddresses(list []mail.Address) []cloudflareAddress {
	out := make([]cloudflareAddress, len(list))
	for i, a := range list {
		out[i] = cloudflareAddress{a.Email, a.Name}
	}
	return out
}

func (c Cloudflare) Send(ctx context.Context, email *mail.Email) error {
	if err := noAttachments("cloudflare", email); err != nil {
		return err
	}
	if !ValidAccountID(c.AccountID) {
		return errors.New("cloudflare: the account ID must be 32 lowercase hex characters")
	}
	body := map[string]any{
		"from":    cloudflareAddress{email.From.Email, email.From.Name},
		"to":      cloudflareAddresses(email.To),
		"subject": email.Subject,
		"html":    email.HTML,
		"text":    email.Text,
	}
	if len(email.CC) > 0 {
		body["cc"] = cloudflareAddresses(email.CC)
	}
	if len(email.BCC) > 0 {
		body["bcc"] = cloudflareAddresses(email.BCC)
	}
	if len(email.ReplyTo) > 0 {
		body["reply_to"] = cloudflareAddress{email.ReplyTo[0].Email, email.ReplyTo[0].Name}
	}
	if len(email.Headers) > 0 {
		body["headers"] = email.Headers
	}
	_, err := httpclient.Token(c.Token).Accept("application/json").JSON(body).EnsureSuccessful().
		Post(ctx, "https://api.cloudflare.com/client/v4/accounts/"+c.AccountID+"/email/sending/send")
	return failed("cloudflare", err, c.Token)
}
