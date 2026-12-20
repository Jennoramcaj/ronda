package mailproviders

import (
	"context"
	"errors"
	"net/url"

	"go.laravel.com/httpclient"
	"go.laravel.com/mail"
)

// Mailgun sends the email as MIME through Mailgun's messages.mime API, in
// the US or EU region.
type Mailgun struct {
	Key    string
	Domain string
	// Region is us or eu.
	Region string
}

func (m Mailgun) Send(ctx context.Context, email *mail.Email) error {
	if err := noAttachments("mailgun", email); err != nil {
		return err
	}
	if !ValidDomain(m.Domain) {
		return errors.New("mailgun: the sending domain is not a host name")
	}
	host := "api.mailgun.net"
	if m.Region == "eu" {
		host = "api.eu.mailgun.net"
	}
	message, err := email.MIME(ctx)
	if err != nil {
		return err
	}
	// The envelope recipients: To, CC and BCC, since BCC isn't in the MIME headers.
	form := url.Values{}
	for _, list := range [][]mail.Address{email.To, email.CC, email.BCC} {
		for _, a := range list {
			form.Add("to", a.Email)
		}
	}
	if len(form["to"]) == 0 {
		return errors.New("mailgun: " + errNoRecipients.Error())
	}
	_, err = httpclient.BasicAuth("api", m.Key).Form(form).
		Attach("message", httpclient.AttachData(message, "message.mime")).
		EnsureSuccessful().Post(ctx, "https://"+host+"/v3/"+url.PathEscape(m.Domain)+"/messages.mime")
	return failed("mailgun", err, m.Key)
}
