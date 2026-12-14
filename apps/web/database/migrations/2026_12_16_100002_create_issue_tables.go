package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createIssueTables adds the issues (docs/architecture.md, "Elaborazione
// nell'ingestion", "Viste delle issue", "Unione delle issue"): ingest writes
// issues, their per-environment counts and the outbox of new issues and
// regressions with a hand-written upsert; the dashboard changes status,
// resolution and assignee, keeps the history of what users did, and merges
// issues through the aliases of their fingerprints.
func createIssueTables(ctx context.Context) error {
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
		table.Timestamp("resolved_at").Nullable()
		table.Timestamp("regressed_at").Nullable()
		table.Unique("project_id", "fingerprint")
		table.Index("project_id", "status", "last_seen")
		table.Index("project_id", "status", "first_seen")
		table.Index("project_id", "status", "times_seen")
	})
	if err == nil {
		err = withTimeZone(ctx, "issues", "first_seen", "last_seen", "created_at", "updated_at", "resolved_at", "regressed_at")
	}
	if err != nil {
		return err
	}

	// The outbox carries the environments of the events behind each line, for the rules' filters.
	err = schema.Create(ctx, "issue_activity", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("issue_id").Constrained().CascadeOnDelete()
		table.Enum("kind", "new", "regressed")
		table.Timestamp("created_at").UseCurrent()
	})
	if err == nil {
		err = withTimeZone(ctx, "issue_activity", "created_at")
	}
	if err == nil {
		_, err = db.Exec(ctx, `alter table issue_activity add column environments text[] not null default '{}'`)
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

	// The fingerprints of issues merged into another map to it: ingest sends
	// their events to that issue, its views read them, and the merged
	// fingerprints keep their parts for the issue page. An issue's own
	// fingerprint has no alias.
	_, err = db.Exec(ctx, `
		create table issue_aliases (
			project_id        bigint   not null references projects (id) on delete cascade,
			fingerprint       char(32) not null,
			issue_id          bigint   not null references issues (id) on delete cascade,
			fingerprint_parts jsonb    not null default '[]',
			title             text     not null default '',
			created_at        timestamptz not null default now(),
			primary key (project_id, fingerprint)
		);
		create index issue_aliases_issue_id_index on issue_aliases (issue_id);
	`)
	return err
}
