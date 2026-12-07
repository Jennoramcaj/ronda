package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createIssuesTables creates issues and their outbox. The ingestion service
// writes both with a hand-written upsert, so ronda_ingest gets only the
// columns that upsert touches (docs/architecture.md, "Elaborazione
// nell'ingestion"). The SELECT columns are the ones Postgres requires for the
// WHERE, ON CONFLICT and RETURNING clauses of those statements.
func createIssuesTables(ctx context.Context) error {
	err := schema.Create(ctx, "issues", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("project_id").Constrained().CascadeOnDelete()
		table.Char("fingerprint").Length(32)
		table.JSONB("fingerprint_parts")
		table.String("title")
		table.Text("culprit")
		table.String("level").Length(16)
		table.String("platform").Length(32)
		table.Enum("status", "unresolved", "resolved", "ignored").Default("unresolved")
		table.Timestamp("first_seen")
		table.Timestamp("last_seen")
		table.BigInteger("times_seen")
		table.String("first_release").Nullable()
		table.String("last_release").Nullable()
		table.ForeignID("assignee_id").Nullable().References("users").NullOnDelete()
		table.Timestamps()
		table.Unique("project_id", "fingerprint")
		table.Index("project_id", "status", "last_seen")
	})
	if err == nil {
		err = withTimeZone(ctx, "issues", "first_seen", "last_seen", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	err = schema.Create(ctx, "issue_activity", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("issue_id").Constrained().CascadeOnDelete()
		table.Enum("kind", "new", "regressed")
		table.Timestamp("created_at").UseCurrent()
	})
	if err == nil {
		err = withTimeZone(ctx, "issue_activity", "created_at")
	}
	if err != nil {
		return err
	}

	_, err = db.Exec(ctx, `
		grant insert (project_id, fingerprint, fingerprint_parts, title, culprit, level, platform,
		              first_seen, last_seen, times_seen, first_release, last_release, created_at, updated_at)
			on issues to ronda_ingest;
		grant update (status, last_seen, times_seen, last_release, updated_at) on issues to ronda_ingest;
		grant select (id, project_id, fingerprint, status, last_seen, times_seen, last_release, created_at)
			on issues to ronda_ingest;
		grant insert (issue_id, kind) on issue_activity to ronda_ingest;
		grant usage on sequence issues_id_seq, issue_activity_id_seq to ronda_ingest;
	`)
	return err
}
