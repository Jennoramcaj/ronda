package migrations

import (
	"context"

	"go.laravel.com/db"
)

// createRondaIngestRole creates the role the ingestion service connects as.
// NOLOGIN: password and LOGIN are set by hand at deploy. Roles are
// cluster-wide, so it may already exist (for example in test databases).
func createRondaIngestRole(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		do $$
		begin
			create role ronda_ingest nologin;
		exception when duplicate_object then
			null;
		end
		$$;
	`)
	if err != nil {
		return err
	}

	// The staging table of each batch is a temporary table.
	_, err = db.Exec(ctx, `
		do $$
		begin
			execute format('grant connect, temporary on database %I to ronda_ingest', current_database());
		end
		$$;
		grant usage on schema public to ronda_ingest;
	`)
	return err
}
