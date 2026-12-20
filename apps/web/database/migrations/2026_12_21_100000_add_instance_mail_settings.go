package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addInstanceMailSettings holds the mail settings chosen in /admin/mail
// (docs/architecture.md, "Mail"): the provider and the sender in the clear,
// every provider field, secrets included, in mail_config, encrypted with
// APP_KEY. Null provider: not configured.
func addInstanceMailSettings(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table instance_settings
			add column mail_provider text check (mail_provider in
				('none', 'smtp', 'ses', 'cloudflare', 'mailgun', 'postmark', 'mailjet', 'resend')),
			add column mail_from_address text,
			add column mail_from_name text,
			add column mail_config text,
			add column mail_updated_by bigint references users (id) on delete set null,
			add column mail_updated_at timestamptz;
	`)
	return err
}
