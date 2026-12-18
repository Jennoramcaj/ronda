package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addPersonalNotifications lets a delivery go to a user instead of a
// channel, for the emails about issues they are assigned to or assigned
// (docs/architecture.md, "Alerts"), and keeps each user's choice of those
// emails. A delivery has a channel or a user, never both; it may have
// neither once its channel is deleted. A user's deliveries go with them.
// Without a row in notification_settings, both emails are on.
func addPersonalNotifications(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table alert_deliveries
			add column user_id bigint references users (id) on delete cascade,
			add constraint alert_deliveries_channel_or_user check (channel_id is null or user_id is null);
		create index alert_deliveries_user_id_index on alert_deliveries (user_id, created_at) where user_id is not null;
		create table notification_settings (
			user_id        bigint primary key references users (id) on delete cascade,
			assigned       boolean not null default true,
			status_changed boolean not null default true,
			updated_at     timestamptz not null default now()
		);`)
	return err
}
