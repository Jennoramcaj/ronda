package mailproviders

import (
	"context"

	"go.laravel.com/httpclient"
	"go.laravel.com/mail"
)

// Mailjet sends through Mailjet's Send API v3.1 with an API key and a secret key.
type Mailjet struct {
	Key    string
	Secret string
}

type mailjetAddress struct {
	Email string `json:"Email"`
	Name  string `json:"Name,omitempty"`
}

func mailjetAddresses(list []mail.Address) []mailjetAddress {
	out := make([]mailjetAddress, len(list))
	for i, a := range list {
		out[i] = mailjetAddress{a.Email, a.Name}
	}
	return out
}

func (m Mailjet) Send(ctx context.Context, email *mail.Email) error {
	if err := noAttachments("mailjet", email); err != nil {
		return err
	}
	message := map[string]any{
		"From":     mailjetAddress{email.From.Email, email.From.Name},
		"To":       mailjetAddresses(email.To),
		"Subject":  email.Subject,
		"TextPart": email.Text,
		"HTMLPart": email.HTML,
	}
	if len(email.CC) > 0 {
		message["Cc"] = mailjetAddresses(email.CC)
	}
	if len(email.BCC) > 0 {
		message["Bcc"] = mailjetAddresses(email.BCC)
	}
	if len(email.ReplyTo) > 0 {
		message["ReplyTo"] = mailjetAddress{email.ReplyTo[0].Email, email.ReplyTo[0].Name}
	}
	if len(email.Headers) > 0 {
		message["Headers"] = email.Headers
	}
	_, err := httpclient.BasicAuth(m.Key, m.Secret).Accept("application/json").
		JSON(map[string]any{"Messages": []any{message}}).EnsureSuccessful().
		Post(ctx, "https://api.mailjet.com/v3.1/send")
	return failed("mailjet", err, m.Secret)
}
