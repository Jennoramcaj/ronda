package migrations

import (
	"context"

	"go.laravel.com/db"
)

// restrictActivityOfIngest keeps ingest to its own kinds of outbox lines: a
// user's activity always has its data, which ronda_ingest may not write, so
// a compromised ingest can't make up assignments or status changes that
// email people (docs/security-review.md, 4D).
func restrictActivityOfIngest(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table issue_activity add constraint issue_activity_data_of_users
			check (kind in ('new', 'regressed') or data is not null)`)
	return err
}
