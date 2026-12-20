// Package smtp is the mail transport for SMTP servers, on top of go-mail
// (docs/architecture.md, "Mail"). Laravel Go only includes API providers.
package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"syscall"
	"time"

	gomail "github.com/wneessen/go-mail"
	"go.laravel.com/config"
	"go.laravel.com/mail"

	"app/support/webhook"
)

// Encryption is how the connection to the server is protected.
type Encryption string

const (
	StartTLS Encryption = "starttls" // plain connection upgraded with STARTTLS, which is required
	TLS      Encryption = "tls"      // TLS from the first byte (implicit TLS, usually port 465)
	None     Encryption = "none"     // no encryption: local relays only
)

type Transport struct {
	Host       string
	Port       int
	Username   string
	Password   string
	Encryption Encryption
	// AllowPlaintext permits Encryption None towards a host that isn't local.
	AllowPlaintext bool
	// PublicOnly is for a server typed in /admin/mail: encrypted connections
	// only, and only to public addresses, checked on the resolved IP.
	PublicOnly bool
	// control replaces webhook.RefusePrivate with PublicOnly, for tests.
	control func(network, address string, c syscall.RawConn) error
	// TLSConfig overrides the TLS settings, for tests.
	TLSConfig *tls.Config
	Timeout   time.Duration
}

// FromEnv reads the MAIL_* variables.
func FromEnv(env *config.Env) Transport {
	return Transport{
		Host:           env.String("MAIL_HOST", "127.0.0.1"),
		Port:           env.Int("MAIL_PORT", 587),
		Username:       env.String("MAIL_USERNAME", ""),
		Password:       env.String("MAIL_PASSWORD", ""),
		Encryption:     Encryption(strings.ToLower(env.String("MAIL_ENCRYPTION", string(StartTLS)))),
		AllowPlaintext: env.Bool("MAIL_ALLOW_PLAINTEXT", false),
	}
}

// Check refuses a configuration that would send mail in clear over the
// network, or that names no known encryption.
func (t Transport) Check() error {
	if t.PublicOnly && t.Encryption != StartTLS && t.Encryption != TLS {
		return errors.New("smtp: the encryption must be starttls or tls")
	}
	switch t.Encryption {
	case StartTLS, TLS:
		return nil
	case None:
		if t.AllowPlaintext || isLocal(t.Host) {
			return nil
		}
		return fmt.Errorf("smtp: MAIL_ENCRYPTION=none sends mail in clear to %s; use starttls or tls, or set MAIL_ALLOW_PLAINTEXT=true", t.Host)
	}
	return fmt.Errorf("smtp: MAIL_ENCRYPTION must be starttls, tls or none, not %q", t.Encryption)
}

func isLocal(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Send delivers one email. go-mail writes the headers, encoding every value,
// so a subject or a name with line breaks can't add headers.
func (t Transport) Send(ctx context.Context, email *mail.Email) error {
	if err := t.Check(); err != nil {
		return err
	}
	if len(email.Attachments) > 0 {
		return errors.New("smtp: attachments are not supported")
	}
	msg, err := message(email)
	if err != nil {
		return err
	}

	opts := []gomail.Option{gomail.WithPort(t.Port), gomail.WithTimeout(t.timeout())}
	switch t.Encryption {
	case TLS:
		opts = append(opts, gomail.WithSSL())
	case StartTLS:
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	default:
		opts = append(opts, gomail.WithTLSPolicy(gomail.NoTLS))
	}
	if t.TLSConfig != nil {
		opts = append(opts, gomail.WithTLSConfig(t.TLSConfig))
	}
	if t.PublicOnly {
		control := t.control
		if control == nil {
			control = webhook.RefusePrivate
		}
		dialer := &net.Dialer{Timeout: t.timeout(), Control: control}
		dial := dialer.DialContext
		if t.Encryption == TLS {
			// go-mail wraps in TLS only the connections of its own dialer.
			config := &tls.Config{ServerName: t.Host, MinVersion: tls.VersionTLS12}
			if t.TLSConfig != nil {
				config = t.TLSConfig.Clone()
			}
			dial = (&tls.Dialer{NetDialer: dialer, Config: config}).DialContext
		}
		opts = append(opts, gomail.WithDialContextFunc(dial))
	}
	if t.Username != "" {
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover),
			gomail.WithUsername(t.Username), gomail.WithPassword(t.Password))
	}
	client, err := gomail.NewClient(t.Host, opts...)
	if err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if err := client.DialAndSendWithContext(ctx, msg); err != nil {
		// The dial error names the resolved IP: from the panel it would map
		// the internal network.
		if errors.Is(err, webhook.ErrForbiddenAddress) {
			return fmt.Errorf("smtp: the server's address is not public: %w", webhook.ErrForbiddenAddress)
		}
		return fmt.Errorf("smtp: %w", err)
	}
	return nil
}

func (t Transport) timeout() time.Duration {
	if t.Timeout > 0 {
		return t.Timeout
	}
	return 30 * time.Second
}

func message(email *mail.Email) (*gomail.Msg, error) {
	msg := gomail.NewMsg()
	if err := msg.FromFormat(oneLine(email.From.Name), email.From.Email); err != nil {
		return nil, fmt.Errorf("smtp: from: %w", err)
	}
	for _, list := range []struct {
		add   func(name, addr string) error
		addrs []mail.Address
	}{
		{msg.AddToFormat, email.To},
		{msg.AddCcFormat, email.CC},
		{msg.AddBccFormat, email.BCC},
	} {
		for _, a := range list.addrs {
			if err := list.add(oneLine(a.Name), a.Email); err != nil {
				return nil, fmt.Errorf("smtp: recipient: %w", err)
			}
		}
	}
	if len(email.ReplyTo) > 0 {
		if err := msg.ReplyToFormat(oneLine(email.ReplyTo[0].Name), email.ReplyTo[0].Email); err != nil {
			return nil, fmt.Errorf("smtp: reply-to: %w", err)
		}
	}
	msg.Subject(oneLine(email.Subject))
	for name, value := range email.Headers {
		if headerName.MatchString(name) {
			msg.SetGenHeader(gomail.Header(name), oneLine(value))
		}
	}
	if _, domain, ok := strings.Cut(email.From.Email, "@"); ok && email.ID != "" {
		msg.SetMessageIDWithValue(email.ID + "@" + domain)
	}
	msg.SetDate()

	switch {
	case email.Text != "" && email.HTML != "":
		msg.SetBodyString(gomail.TypeTextPlain, email.Text)
		msg.AddAlternativeString(gomail.TypeTextHTML, email.HTML)
	case email.HTML != "":
		msg.SetBodyString(gomail.TypeTextHTML, email.HTML)
	default:
		msg.SetBodyString(gomail.TypeTextPlain, email.Text)
	}
	return msg, nil
}

var headerName = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// oneLine turns line breaks into spaces. go-mail already encodes them, so
// they can't start a header, but a decoded subject should still read as one
// line.
func oneLine(s string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
}
