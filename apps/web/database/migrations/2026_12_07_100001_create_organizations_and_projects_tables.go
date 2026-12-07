package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createOrganizationsAndProjectsTables(ctx context.Context) error {
	err := schema.Create(ctx, "organizations", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("slug").Unique()
		table.Timestamps()
	})
	if err == nil {
		err = withTimeZone(ctx, "organizations", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	err = schema.Create(ctx, "organization_user", func(table *schema.Blueprint) {
		table.ForeignID("organization_id").Constrained().CascadeOnDelete()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.Enum("role", "owner", "admin", "member")
		table.Timestamps()
		table.Primary("organization_id", "user_id")
	})
	if err == nil {
		err = withTimeZone(ctx, "organization_user", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	err = schema.Create(ctx, "projects", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("organization_id").Constrained().CascadeOnDelete()
		table.String("name")
		table.String("slug")
		table.Enum("platform", "laravel", "javascript", "react-native", "other")
		table.Integer("events_per_minute").Default(1000)
		table.Timestamps()
		table.Unique("organization_id", "slug")
	})
	if err == nil {
		err = withTimeZone(ctx, "projects", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}
	// Origins allowed to send events from a browser; empty means no CORS headers.
	if _, err := db.Exec(ctx, `alter table projects add column allowed_origins text[] not null default '{}'`); err != nil {
		return err
	}

	err = schema.Create(ctx, "project_keys", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("project_id").Constrained().CascadeOnDelete()
		table.Char("public_key").Length(32).Unique()
		table.String("label")
		table.Timestamp("revoked_at").Nullable()
		table.Timestamps()
	})
	if err == nil {
		err = withTimeZone(ctx, "project_keys", "revoked_at", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	_, err = db.Exec(ctx, `
		grant select (id, events_per_minute, allowed_origins) on projects to ronda_ingest;
		grant select (project_id, public_key, revoked_at) on project_keys to ronda_ingest;
	`)
	return err
}
