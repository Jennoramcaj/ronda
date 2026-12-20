// Package mailproviders holds the mail transports for the providers that
// Laravel Go doesn't include: Postmark, Mailgun, Mailjet and Cloudflare
// (docs/architecture.md, "Mail"). Their hosts are fixed; the parts of a URL
// that come from the settings are validated before every request.
package mailproviders

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.laravel.com/mail"
)

var (
	domainPattern    = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,63}$`)
	accountIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// ValidDomain reports whether s is a host name, as a Mailgun sending domain
// must be: it goes into the request's path.
func ValidDomain(s string) bool { return len(s) <= 253 && domainPattern.MatchString(s) }

// ValidAccountID reports whether s is a Cloudflare account ID: 32 lowercase
// hex characters, since it goes into the request's path.
func ValidAccountID(s string) bool { return accountIDPattern.MatchString(s) }

// noAttachments refuses an email with attachments: Ronda's mails have none,
// and the JSON transports don't send them.
func noAttachments(provider string, email *mail.Email) error {
	if len(email.Attachments) > 0 {
		return fmt.Errorf("%s: attachments are not supported", provider)
	}
	return nil
}

// redacted keeps a provider's error, which the queue inspects to decide on a
// retry, while its message hides the credentials: a provider may echo the
// request in its response, which the HTTP client's error summarizes.
type redacted struct {
	err     error
	message string
}

func (e *redacted) Error() string { return e.message }
func (e *redacted) Unwrap() error { return e.err }

func failed(provider string, err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	return Redact(provider+": ", err, secrets...)
}

// Redact returns err with every secret replaced in its message, prefixed;
// errors.As still finds the original. Nil stays nil.
func Redact(prefix string, err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	message := prefix + err.Error()
	for _, s := range secrets {
		if s != "" {
			message = strings.ReplaceAll(message, s, "[redacted]")
		}
	}
	return &redacted{err: err, message: message}
}

var errNoRecipients = errors.New("no recipients")

func addresses(list []mail.Address) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.String()
	}
	return out
}
