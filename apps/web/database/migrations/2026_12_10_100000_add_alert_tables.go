package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"app/actions"
	"app/models"
)

// addAlertTables adds alert channels, rules and deliveries, email changes
// and per-membership muting (docs/architecture.md, "Alert" and "Mail"), and
// gives existing organizations and projects the default channel and rule.
func addAlertTables(ctx context.Context) error {
	err := schema.Create(ctx, "alert_channels", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("organization_id").Constrained().CascadeOnDelete()
		table.String("name").Length(100)
		table.Enum("type", "email", "webhook")
		table.Text("config")
		table.Timestamps()
		table.Index("organization_id")
	})
	if err == nil {
		err = withTimeZone(ctx, "alert_channels", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	err = schema.Create(ctx, "alert_rules", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("project_id").Constrained().CascadeOnDelete()
		table.String("name").Length(100)
		table.Boolean("enabled").Default(true)
		table.Timestamps()
		table.Index("project_id")
	})
	if err == nil {
		_, err = db.Exec(ctx, `alter table alert_rules
			add column triggers text[] not null default '{}',
			add column environments text[] not null default '{}'`)
	}
	if err == nil {
		err = withTimeZone(ctx, "alert_rules", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	err = schema.Create(ctx, "alert_rule_channel", func(table *schema.Blueprint) {
		table.ForeignID("alert_rule_id").Constrained().CascadeOnDelete()
		table.ForeignID("alert_channel_id").Constrained().CascadeOnDelete()
		table.Primary("alert_rule_id", "alert_channel_id")
	})
	if err != nil {
		return err
	}

	// A deleted channel leaves its deliveries, without a channel, in the
	// log: one still pending fails as permanent.
	err = schema.Create(ctx, "alert_deliveries", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("channel_id").Nullable().References("alert_channels").NullOnDelete()
		table.ForeignID("project_id").Nullable().Constrained().CascadeOnDelete()
		table.JSONB("payload")
		table.Boolean("test").Default(false)
		table.Enum("status", "pending", "sent", "failed").Default("pending")
		table.Integer("attempts").Default(0)
		table.Timestamp("next_attempt_at")
		table.Text("last_error").Nullable()
		table.Timestamp("sent_at").Nullable()
		table.Timestamps()
		table.Index("status", "next_attempt_at")
		table.Index("channel_id", "created_at")
	})
	if err == nil {
		err = withTimeZone(ctx, "alert_deliveries", "next_attempt_at", "sent_at", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	err = schema.Create(ctx, "email_changes", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("email")
		table.Char("token_hash").Length(64).Unique()
		table.Timestamp("expires_at")
		table.Timestamp("used_at").Nullable()
		table.Timestamps()
	})
	if err == nil {
		err = withTimeZone(ctx, "email_changes", "expires_at", "used_at", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	// Muting belongs to one membership, and goes with it.
	err = schema.Alter(ctx, "organization_user", func(table *schema.Blueprint) {
		table.Boolean("alerts_muted").Default(false)
	})
	if err != nil {
		return err
	}

	// The outbox carries the environments of the events behind each line, for the rules' filters.
	_, err = db.Exec(ctx, `alter table issue_activity add column environments text[] not null default '{}'`)
	if err == nil {
		_, err = db.Exec(ctx, `grant insert (environments) on issue_activity to ronda_ingest`)
	}
	if err != nil {
		return err
	}

	return addDefaultAlerts(ctx)
}

// addDefaultAlerts gives every existing organization its default channel and
// every project its default rule, as creating them now does. On a fresh
// database there are none.
func addDefaultAlerts(ctx context.Context) error {
	orgs, err := db.Select[models.Organization](ctx, `select * from organizations order by id`)
	if err != nil {
		return err
	}
	for _, org := range orgs {
		if _, err := actions.CreateDefaultChannel(ctx, &org); err != nil {
			return err
		}
	}
	projects, err := db.Select[models.Project](ctx, `select * from projects where deletion_requested_at is null order by id`)
	if err != nil {
		return err
	}
	for _, p := range projects {
		if err := actions.CreateDefaultRule(ctx, &p); err != nil {
			return err
		}
	}
	return nil
}
