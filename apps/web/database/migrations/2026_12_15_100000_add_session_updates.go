package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addSessionUpdates stores release health (docs/architecture.md, "Release
// health"): one row per update of a session or per group of a `sessions`
// item, already in the counts the aggregates sum. key is a hash ingest makes
// of the item and the group, so a resent item repeats it and the unique key
// drops the copy. did_hash is sha256 of project and did: the did itself is
// never stored.
func addSessionUpdates(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		create table session_updates (
			ts            timestamptz not null,
			project_id    bigint      not null,
			key           uuid        not null,
			environment   text,
			release       text        not null,
			sid           uuid,
			did_hash      text,
			aggregate     boolean     not null default false,
			started       integer     not null default 0,
			exited        integer     not null default 0,
			crashed       integer     not null default 0,
			abnormal      integer     not null default 0,
			unhandled     integer     not null default 0,
			errored_count integer     not null default 0,
			errored       boolean     not null default false
		);
		select create_hypertable('session_updates', by_range('ts', interval '1 day'), create_default_indexes => false);
		create unique index session_updates_project_id_key_ts_unique on session_updates (project_id, key, ts);
		alter table session_updates set (
			timescaledb.compress,
			timescaledb.compress_segmentby = 'project_id',
			timescaledb.compress_orderby = 'ts desc'
		);
		select add_compression_policy('session_updates', interval '1 day');
		select add_retention_policy('session_updates', interval '30 days');

		grant insert on session_updates to ronda_ingest;
		grant select (project_id, key, ts) on session_updates to ronda_ingest;
	`)
	return err
}
