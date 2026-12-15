package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addSpanGroupConnection keeps a query group's connection, the database the
// SDK names (db.name): part of the group, so the query list filters by it
// (docs/architecture.md, "Viste di performance"). Ingest writes it with its
// INSERT on span_groups; groups of other spans, and older ones, have none.
func addSpanGroupConnection(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table span_groups add column connection text;
		create index span_groups_project_id_connection_index on span_groups (project_id, connection) where connection is not null;`)
	return err
}
