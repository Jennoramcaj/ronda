package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createAlertTables adds alert channels (per organization), rules (per
// project) and deliveries, which are both the queue and the log of what was
// sent (docs/architecture.md, "Alerts").
func createAlertTables(ctx context.Context) error {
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
		err = withTimeZone(ctx, "alert_rules", "created_at", "updated_at")
	}
	if err == nil {
		_, err = db.Exec(ctx, `alter table alert_rules
			add column triggers text[] not null default '{}',
			add column environments text[] not null default '{}'`)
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
	return err
}
