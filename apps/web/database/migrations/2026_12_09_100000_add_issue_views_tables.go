package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// addIssueViewsTables adds what the issue views of phase 1B-2 read and write
// (docs/architecture.md, "Viste delle issue"): per-environment counts kept by
// the ingestion service, the resolution and regression times, and the
// history of what users did to an issue.
func addIssueViewsTables(ctx context.Context) error {
	err := schema.Alter(ctx, "issues", func(table *schema.Blueprint) {
		table.Timestamp("resolved_at").Nullable()
		table.Timestamp("regressed_at").Nullable()
		table.Index("project_id", "status", "first_seen")
		table.Index("project_id", "status", "times_seen")
	})
	if err == nil {
		err = withTimeZone(ctx, "issues", "resolved_at", "regressed_at")
	}
	if err != nil {
		return err
	}

	err = schema.Create(ctx, "issue_environments", func(table *schema.Blueprint) {
		table.ForeignID("issue_id").Constrained().CascadeOnDelete()
		table.String("environment").Length(200).Default("")
		table.Timestamp("first_seen")
		table.Timestamp("last_seen")
		table.BigInteger("times_seen")
		table.Primary("issue_id", "environment")
	})
	if err == nil {
		err = withTimeZone(ctx, "issue_environments", "first_seen", "last_seen")
	}
	if err != nil {
		return err
	}

	err = schema.Create(ctx, "issue_history", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("issue_id").Constrained().CascadeOnDelete()
		table.ForeignID("user_id").Nullable().Constrained().NullOnDelete()
		table.Enum("action", "resolved", "ignored", "reopened", "assigned", "merged")
		table.JSONB("data").Nullable()
		table.Timestamp("created_at").UseCurrent()
		table.Index("issue_id", "created_at")
	})
	if err == nil {
		err = withTimeZone(ctx, "issue_history", "created_at")
	}
	if err != nil {
		return err
	}

	// See apps/ingest/README.md for why each column is granted.
	_, err = db.Exec(ctx, `
		grant update (resolved_at, regressed_at), select (resolved_at) on issues to ronda_ingest;
		grant insert (issue_id, environment, first_seen, last_seen, times_seen),
		      update (first_seen, last_seen, times_seen),
		      select (issue_id, environment, first_seen, last_seen, times_seen)
			on issue_environments to ronda_ingest;
	`)
	return err
}
