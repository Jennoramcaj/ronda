package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addIssueAliases maps the fingerprints of issues merged into another to it
// (docs/architecture.md, "Unione delle issue"): ingest sends their events to
// that issue, its views read them, and the merged fingerprints keep their
// parts for the issue page. An issue's own fingerprint has no alias.
func addIssueAliases(ctx context.Context) error {
	_, err := db.Exec(ctx, `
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
		grant select (project_id, fingerprint, issue_id) on issue_aliases to ronda_ingest;
	`)
	return err
}
