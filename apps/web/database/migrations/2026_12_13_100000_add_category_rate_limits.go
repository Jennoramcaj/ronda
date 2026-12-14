package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addCategoryRateLimits gives a project an ingest rate limit per category
// (docs/architecture.md, "Trace e correzioni").
func addCategoryRateLimits(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table projects add column errors_per_minute integer not null default 1000;
		alter table projects add column transactions_per_minute integer not null default 60000;
		grant select (errors_per_minute, transactions_per_minute) on projects to ronda_ingest;
	`)
	return err
}
