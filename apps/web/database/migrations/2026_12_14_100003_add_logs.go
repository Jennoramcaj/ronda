package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addLogs stores structured logs (docs/architecture.md, "Job, monitor e
// log"). id is a uuidv7 made by ingest from the log's time and a hash of its
// content, so a resent envelope repeats it and the unique key drops the copy.
// logs_per_minute is the project's rate limit of the log_item category.
func addLogs(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table projects add column logs_per_minute integer not null default 120000;
		grant select (logs_per_minute) on projects to ronda_ingest;

		create table logs (
			id          uuid        not null,
			ts          timestamptz not null,
			project_id  bigint      not null,
			environment text,
			release     text,
			level       text        not null,
			body        text        not null,
			template    text,
			trace_id    uuid,
			span_id     bigint,
			attributes  jsonb       not null default '{}'
		);
		-- Every query filters by project_id first: no index on ts alone.
		select create_hypertable('logs', by_range('ts', interval '1 day'), create_default_indexes => false);
		create unique index logs_project_id_id_ts_unique on logs (project_id, id, ts);
		create index logs_project_id_ts_index on logs (project_id, ts desc);
		create index logs_project_id_trace_id_index on logs (project_id, trace_id) where trace_id is not null;
		alter table logs set (
			timescaledb.compress,
			timescaledb.compress_segmentby = 'project_id',
			timescaledb.compress_orderby = 'ts desc'
		);
		select add_compression_policy('logs', interval '1 day');
		select add_retention_policy('logs', interval '30 days');

		grant insert on logs to ronda_ingest;
		grant select (project_id, id, ts) on logs to ronda_ingest;
	`)
	return err
}
