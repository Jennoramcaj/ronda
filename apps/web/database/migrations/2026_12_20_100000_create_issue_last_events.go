package migrations

import (
	"context"

	"go.laravel.com/db"
)

// createIssueLastEvents keeps each issue's latest event past the events
// retention (docs/architecture.md, "Retention"): one row per issue, outside
// the hypertables, deleted with its issue. Ingest writes it with the issue in
// the batch's transaction, at most once an hour per issue, and counts the rows
// of each project at every key reload for its cap; the issue page and
// the MCP tools read it when every event of the issue is gone. Existing
// issues start from their latest event still kept.
func createIssueLastEvents(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		create table issue_last_events (
			issue_id    bigint      primary key references issues (id) on delete cascade,
			project_id  bigint      not null,
			event_id    uuid        not null,
			ts          timestamptz not null,
			received_at timestamptz not null,
			level       text        not null,
			platform    text        not null,
			environment text,
			release     text,
			trace_id    uuid,
			payload     jsonb       not null
		);
		grant insert on issue_last_events to ronda_ingest;
		grant select (issue_id, project_id, event_id, ts, received_at, level, platform, environment, release, trace_id, payload)
			on issue_last_events to ronda_ingest;
		grant update (event_id, ts, received_at, level, platform, environment, release, trace_id, payload)
			on issue_last_events to ronda_ingest;

		insert into issue_last_events (issue_id, project_id, event_id, ts, received_at, level, platform,
		                               environment, release, trace_id, payload)
		select i.id, e.project_id, e.event_id, e.ts, e.received_at, e.level, e.platform,
		       e.environment, e.release, e.trace_id, e.payload
		from issues i
		cross join lateral (
			select * from events e
			where e.project_id = i.project_id
			  and e.fingerprint in (select i.fingerprint union all
			                        select a.fingerprint from issue_aliases a where a.issue_id = i.id)
			order by e.ts desc, e.event_id desc limit 1
		) e;`)
	return err
}
