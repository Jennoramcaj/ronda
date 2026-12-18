package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addProjectWebhooks lets a channel belong to a project, with the rule that
// a project webhook keeps under it (docs/architecture.md, "Alerts"). Both
// columns are null for the organization's channels and rules.
func addProjectWebhooks(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table alert_channels add column project_id bigint references projects (id) on delete cascade;
		create index alert_channels_project_id_index on alert_channels (project_id) where project_id is not null;
		alter table alert_rules add column channel_id bigint references alert_channels (id) on delete cascade;
		create unique index alert_rules_channel_id_unique on alert_rules (channel_id) where channel_id is not null;`)
	return err
}
