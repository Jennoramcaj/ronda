package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addCategoryRateLimits splits the ingest rate limit of a project by category
// (docs/architecture.md, "Trace e correzioni"): errors_per_minute takes the
// values of events_per_minute, which stays, written along with it, because
// the phase 1 image reads it after a rollback; a later release drops it.
func addCategoryRateLimits(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table projects add column errors_per_minute integer not null default 1000;
		update projects set errors_per_minute = events_per_minute;
		alter table projects add column transactions_per_minute integer not null default 60000;
		grant select (errors_per_minute, transactions_per_minute) on projects to ronda_ingest;
	`)
	return err
}
