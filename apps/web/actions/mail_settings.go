package actions

import (
	"context"
	"errors"
	"log/slog"
	netmail "net/mail"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/mail/resend"
	"go.laravel.com/mail/ses"

	"app/mails"
	"app/models"
	"app/support/mailproviders"
	"app/support/smtp"
)

// MailField is one setting of a mail provider. Secret ones are stored
// encrypted and never sent back to the browser.
type MailField struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Hint     string   `json:"hint,omitempty"`
	Secret   bool     `json:"secret"`
	Required bool     `json:"required"`
	Options  []string `json:"options,omitempty"`
}

// MailProvider is a provider the instance admin can choose in /admin/mail
// (docs/architecture.md, "Mail").
type MailProvider struct {
	Name   string      `json:"name"`
	Label  string      `json:"label"`
	Docs   string      `json:"docs,omitempty"`
	Beta   bool        `json:"beta"`
	Fields []MailField `json:"fields"`
}

// MailProviders describes every provider: the form, validation and storage
// all follow it.
var MailProviders = []MailProvider{
	{Name: "smtp", Label: "SMTP", Fields: []MailField{
		{Key: "host", Label: "Host", Hint: "A public SMTP server: private and local addresses are refused.", Required: true},
		{Key: "port", Label: "Port", Hint: "Usually 587 with STARTTLS, 465 with TLS.", Required: true},
		{Key: "username", Label: "Username"},
		{Key: "password", Label: "Password", Secret: true},
		{Key: "encryption", Label: "Encryption", Required: true, Options: []string{"starttls", "tls"}},
	}},
	{Name: "ses", Label: "Amazon SES", Docs: "https://docs.aws.amazon.com/ses/latest/dg/send-email-api.html", Fields: []MailField{
		{Key: "region", Label: "Region", Hint: "For example eu-west-1.", Required: true},
		{Key: "access_key_id", Label: "Access key ID", Required: true},
		{Key: "secret_access_key", Label: "Secret access key", Secret: true, Required: true},
		{Key: "configuration_set", Label: "Configuration set", Hint: "Optional."},
	}},
	{Name: "cloudflare", Label: "Cloudflare", Docs: "https://developers.cloudflare.com/email-service/api/send-emails/rest-api/", Beta: true, Fields: []MailField{
		{Key: "account_id", Label: "Account ID", Hint: "32 hex characters, from the Cloudflare dashboard.", Required: true},
		{Key: "api_token", Label: "API token", Hint: "With the Email Sending Write permission.", Secret: true, Required: true},
	}},
	{Name: "mailgun", Label: "Mailgun", Docs: "https://documentation.mailgun.com/docs/mailgun/user-manual/sending-messages/", Fields: []MailField{
		{Key: "api_key", Label: "API key", Secret: true, Required: true},
		{Key: "domain", Label: "Sending domain", Hint: "For example mg.example.com.", Required: true},
		{Key: "region", Label: "Region", Required: true, Options: []string{"us", "eu"}},
	}},
	{Name: "postmark", Label: "Postmark", Docs: "https://postmarkapp.com/developer/user-guide/send-email-with-api", Fields: []MailField{
		{Key: "server_token", Label: "Server token", Secret: true, Required: true},
	}},
	{Name: "mailjet", Label: "Mailjet", Docs: "https://dev.mailjet.com/email/guides/send-api-v31/", Fields: []MailField{
		{Key: "api_key", Label: "API key", Required: true},
		{Key: "secret_key", Label: "Secret key", Secret: true, Required: true},
	}},
	{Name: "resend", Label: "Resend", Docs: "https://resend.com/docs/api-reference/emails/send-email", Fields: []MailField{
		{Key: "api_key", Label: "API key", Secret: true, Required: true},
	}},
	{Name: "none", Label: "None (mail is only written to the log)"},
}

func mailProvider(name string) (MailProvider, bool) {
	for _, p := range MailProviders {
		if p.Name == name {
			return p, true
		}
	}
	return MailProvider{}, false
}

// MailSettings are the mail settings of /admin/mail. Provider is "" when they
// were never saved. Unreadable: mail_config no longer decrypts (APP_KEY
// changed), so Fields is empty and the provider's fields must be saved again.
type MailSettings struct {
	Provider    string
	FromAddress string
	FromName    string
	Fields      map[string]string
	Unreadable  bool
	UpdatedBy   *string
	UpdatedAt   *time.Time
}

type mailRow struct {
	Provider    *string    `db:"mail_provider"`
	FromAddress *string    `db:"mail_from_address"`
	FromName    *string    `db:"mail_from_name"`
	Config      *string    `db:"mail_config"`
	UpdatedBy   *string    `db:"mail_updated_by"`
	UpdatedAt   *time.Time `db:"mail_updated_at"`
}

func CurrentMailSettings(ctx context.Context) (MailSettings, error) {
	row, err := db.SelectOne[mailRow](ctx, `
		select s.mail_provider, s.mail_from_address, s.mail_from_name, s.mail_config,
		       u.name as mail_updated_by, s.mail_updated_at
		from instance_settings s left join users u on u.id = s.mail_updated_by`)
	if err != nil {
		return MailSettings{}, err
	}
	s := MailSettings{Fields: map[string]string{}, UpdatedBy: row.UpdatedBy, UpdatedAt: row.UpdatedAt}
	if row.Provider != nil {
		s.Provider = *row.Provider
	}
	if row.FromAddress != nil {
		s.FromAddress = *row.FromAddress
	}
	if row.FromName != nil {
		s.FromName = *row.FromName
	}
	if row.Config != nil && *row.Config != "" {
		fields, err := crypt.Decrypt[map[string]string](ctx, *row.Config)
		if err != nil {
			s.Unreadable = true
		} else if fields != nil {
			s.Fields = fields
		}
	}
	return s, nil
}

// MailInput is what /admin/mail submits. A secret left empty keeps the stored
// one of the same provider.
type MailInput struct {
	Provider    string            `json:"provider"`
	FromAddress string            `json:"from_address"`
	FromName    string            `json:"from_name"`
	Fields      map[string]string `json:"fields"`
}

// MailErrors are validation errors by field: provider, from_address,
// from_name, fields.<key>.
type MailErrors map[string]string

func (e MailErrors) Error() string { return "the mail settings are not valid" }

var sesRegion = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]$`)

const maxMailValue = 1000

// Errors checks the input on its own; required secrets are checked by
// SaveMailSettings, which knows the stored ones.
func (in MailInput) Errors() MailErrors {
	errs := MailErrors{}
	provider, ok := mailProvider(in.Provider)
	if !ok {
		errs["provider"] = "Choose a provider."
		return errs
	}
	if in.Provider != "none" || in.FromAddress != "" {
		if a, err := netmail.ParseAddress(in.FromAddress); err != nil || a.Address != in.FromAddress {
			errs["from_address"] = "Enter the address mail is sent from."
		}
	}
	if strings.ContainsAny(in.FromName, "\r\n") || len(in.FromName) > 100 {
		errs["from_name"] = "The name must be one line, at most 100 characters."
	}
	for _, f := range provider.Fields {
		v := in.Fields[f.Key]
		key := "fields." + f.Key
		switch {
		case len(v) > maxMailValue:
			errs[key] = "Too long."
		case v == "":
			if f.Required && !f.Secret {
				errs[key] = f.Label + " is required."
			}
		case len(f.Options) > 0 && !contains(f.Options, v):
			errs[key] = f.Label + " must be one of: " + strings.Join(f.Options, ", ") + "."
		case !validMailValue(in.Provider, f.Key, v):
			errs[key] = f.Label + " is not valid."
		}
	}
	return errs
}

func validMailValue(provider, key, v string) bool {
	switch provider + "." + key {
	case "smtp.host":
		_, err := netip.ParseAddr(v)
		return err == nil || mailproviders.ValidDomain(v)
	case "smtp.port":
		n, err := strconv.Atoi(v)
		return err == nil && n >= 1 && n <= 65535
	case "ses.region":
		return sesRegion.MatchString(v)
	case "mailgun.domain":
		return mailproviders.ValidDomain(v)
	case "cloudflare.account_id":
		return mailproviders.ValidAccountID(v)
	}
	return !strings.ContainsAny(v, "\r\n")
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// SaveMailSettings stores the settings of /admin/mail: a secret left empty
// keeps the stored value if the provider is the same; the other provider's
// fields are dropped. It returns MailErrors when the input isn't valid.
func SaveMailSettings(ctx context.Context, in MailInput, userID int64) error {
	errs := in.Errors()
	if len(errs) > 0 {
		return errs
	}
	current, err := CurrentMailSettings(ctx)
	if err != nil {
		return err
	}
	provider, _ := mailProvider(in.Provider)
	fields := map[string]string{}
	for _, f := range provider.Fields {
		v := in.Fields[f.Key]
		if f.Secret && v == "" && current.Provider == in.Provider {
			v = current.Fields[f.Key]
			if v != "" && in.Provider == "smtp" && !sameSMTPServer(current.Fields, in.Fields) {
				errs["fields."+f.Key] = "Enter the password again: the server changed."
				continue
			}
		}
		if v == "" {
			if f.Required {
				errs["fields."+f.Key] = f.Label + " is required."
			}
			continue
		}
		fields[f.Key] = v
	}
	if len(errs) > 0 {
		return errs
	}
	encrypted, err := crypt.Encrypt(ctx, fields)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `
		update instance_settings set mail_provider = ?, mail_from_address = ?, mail_from_name = ?, mail_config = ?,
		       mail_updated_by = ?, mail_updated_at = ?`,
		in.Provider, in.FromAddress, in.FromName, encrypted, userID, date.Now(ctx))
	return err
}

// sameSMTPServer: the stored SMTP password is sent only to the server it was
// typed for, or it could be read by pointing the host at one's own server.
func sameSMTPServer(stored, in map[string]string) bool {
	for _, k := range []string{"host", "port", "username"} {
		if stored[k] != in[k] {
			return false
		}
	}
	return true
}

// MailTransportFor builds the transport of the saved provider. The SMTP
// server typed in the panel is reached only on a public address.
func MailTransportFor(s MailSettings) (mail.Transport, error) {
	f := s.Fields
	switch s.Provider {
	case "smtp":
		port, _ := strconv.Atoi(f["port"])
		return smtp.Transport{Host: f["host"], Port: port, Username: f["username"], Password: f["password"],
			Encryption: smtp.Encryption(f["encryption"]), PublicOnly: true}, nil
	case "ses":
		return ses.New(config.SES{Region: f["region"], ConfigurationSet: f["configuration_set"],
			Credentials: config.AWSCredentials{AccessKeyID: f["access_key_id"], SecretAccessKey: f["secret_access_key"]}}), nil
	case "cloudflare":
		return mailproviders.Cloudflare{AccountID: f["account_id"], Token: f["api_token"]}, nil
	case "mailgun":
		return mailproviders.Mailgun{Key: f["api_key"], Domain: f["domain"], Region: f["region"]}, nil
	case "postmark":
		return mailproviders.Postmark{Token: f["server_token"]}, nil
	case "mailjet":
		return mailproviders.Mailjet{Key: f["api_key"], Secret: f["secret_key"]}, nil
	case "resend":
		return &resend.Transport{Key: f["api_key"]}, nil
	}
	return nil, errors.New("mail: no provider is configured")
}

// PanelMailerName is the default mailer's name in panel mode.
const PanelMailerName = "panel"

// PanelMailer is the default mailer in panel mode: on every send it reads the
// settings of /admin/mail, so a change applies to web and worker at the next
// mail, and it sends from the panel's sender.
type PanelMailer struct {
	Logger *slog.Logger
}

// notConfigured warns once per process that mail only goes to the log.
var notConfigured sync.Once

func (m PanelMailer) Send(ctx context.Context, email *mail.Email) error {
	s, err := CurrentMailSettings(ctx)
	if err != nil {
		return err
	}
	if s.Unreadable {
		return errors.New("mail: the mail settings can't be decrypted (was APP_KEY changed?): save them again in /admin/mail")
	}
	if s.Provider == "" || s.Provider == "none" {
		logger := m.Logger
		if logger == nil {
			logger = slog.Default()
		}
		notConfigured.Do(func() {
			logger.WarnContext(ctx, "mail is not configured: emails, with their password reset and invitation links, are written to the log; configure it in /admin/mail")
		})
		return mail.LogTransport{Logger: logger}.Send(ctx, email)
	}
	transport, err := MailTransportFor(s)
	if err != nil {
		return err
	}
	email.From = mail.Address{Name: s.FromName, Email: s.FromAddress}
	provider, _ := mailProvider(s.Provider)
	var secrets []string
	for _, f := range provider.Fields {
		if f.Secret {
			secrets = append(secrets, s.Fields[f.Key])
		}
	}
	return mailproviders.Redact("", transport.Send(ctx, email), secrets...)
}

// MailPage is what /admin/mail shows: never a secret, only whether it is set.
func MailPage(s MailSettings) map[string]any {
	provider, _ := mailProvider(s.Provider)
	fields, set := map[string]string{}, map[string]bool{}
	for _, f := range provider.Fields {
		if f.Secret {
			set[f.Key] = s.Fields[f.Key] != ""
		} else {
			fields[f.Key] = s.Fields[f.Key]
		}
	}
	return map[string]any{
		"provider": s.Provider, "from_address": s.FromAddress, "from_name": s.FromName,
		"fields": fields, "secrets_set": set, "unreadable": s.Unreadable,
		"updated_by": s.UpdatedBy, "updated_at": s.UpdatedAt,
	}
}

// EnvMailer is the mailer the environment chooses: MAIL_MAILER, or smtp when
// it is empty and MAIL_HOST is set (inferred, as the old compose default did).
// "" means panel mode.
func EnvMailer(env *config.Env) (mailer string, inferred bool) {
	if m := strings.ToLower(strings.TrimSpace(env.String("MAIL_MAILER", ""))); m != "" {
		return m, false
	}
	if env.String("MAIL_HOST", "") != "" {
		return "smtp", true
	}
	return "", false
}

// MailNeedsSetup reports whether the instance admin should be warned that
// mail isn't really sent: no provider in panel mode, or log in production.
func MailNeedsSetup(ctx context.Context, envMailer string, production bool) (bool, error) {
	if envMailer != "" {
		return envMailer == "log" && production, nil
	}
	provider, err := db.SelectOne[*string](ctx, `select mail_provider from instance_settings`)
	if err != nil {
		return false, err
	}
	return provider == nil || *provider == "none", nil
}

// SendTestMail sends the test mail of /admin/mail to the admin, at once,
// through the default mailer of either mode.
func SendTestMail(ctx context.Context, user *models.User) error {
	return mail.To(user).Send(ctx, mails.TestMail{Name: user.Name})
}
