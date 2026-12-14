package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addIssueActivityOfUsers lets the outbox carry what users do to issues
// (docs/architecture.md, "Viste delle issue", "Alert"): assignments and
// status changes, with who did it and what it was before. The kinds only
// widen, so the image before keeps working with the table.
func addIssueActivityOfUsers(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table issue_activity
			drop constraint issue_activity_kind_check,
			add constraint issue_activity_kind_check
				check (kind in ('new', 'regressed', 'assigned', 'resolved', 'ignored', 'reopened')),
			add column actor_id bigint references users (id) on delete set null,
			add column data jsonb`)
	return err
}
