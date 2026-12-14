package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createProjectTables adds the projects and their DSN keys
// (docs/architecture.md, "Multi-utente e multi-progetto"). The settings the
// schema builder can't write are columns of their own: the origins allowed
// to send from a browser (empty: no CORS headers), the deletion request, the
// N+1 threshold, applied when reading so a change covers the past, and the
// ingest rate limits per category ("Rate limit").
func createProjectTables(ctx context.Context) error {
	err := schema.Create(ctx, "projects", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("organization_id").Constrained().CascadeOnDelete()
		table.String("name")
		table.String("slug")
		table.Enum("platform", "laravel", "javascript", "react-native", "other")
		table.Timestamps()
		table.Unique("organization_id", "slug")
	})
	if err == nil {
		err = withTimeZone(ctx, "projects", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `
		alter table projects
			add column allowed_origins         text[]      not null default '{}',
			add column deletion_requested_at   timestamptz,
			add column n_plus_one_threshold    integer     not null default 5 check (n_plus_one_threshold between 2 and 100),
			add column errors_per_minute       integer     not null default 1000,
			add column transactions_per_minute integer     not null default 60000,
			add column logs_per_minute         integer     not null default 120000
	`); err != nil {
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
	return err
}
