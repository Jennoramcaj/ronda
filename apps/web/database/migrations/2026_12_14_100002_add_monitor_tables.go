package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addMonitorTables stores the scheduler monitors and their check-ins
// (docs/architecture.md, "Job, monitor e log"). Ingest creates a monitor on
// its first check-in and writes its configuration and last check-in; the
// state, the next expected run and muted are the worker's and the
// dashboard's, and the column grants keep ingest from writing them.
// check_ins is unique per (check_in_id, status, ts): a run has a row per
// status, and a resent envelope repeats its sent_at, so its ts.
func addMonitorTables(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		create table monitors (
			id               bigserial   primary key,
			project_id       bigint      not null references projects (id) on delete cascade,
			environment      text        not null default '',
			slug             text        not null,
			schedule_type    text,
			schedule_value   text,
			schedule_unit    text,
			timezone         text        not null default 'UTC',
			checkin_margin   integer     not null default 1,
			max_runtime      integer     not null default 30,
			state            text        not null default 'unknown',
			last_checkin_at  timestamptz,
			last_status      text,
			next_expected_at timestamptz,
			evaluated_at     timestamptz,
			muted            boolean     not null default false,
			created_at       timestamptz not null default now(),
			updated_at       timestamptz not null default now()
		);
		create unique index monitors_project_id_environment_slug_unique on monitors (project_id, environment, slug);

		create table check_ins (
			ts          timestamptz      not null,
			project_id  bigint           not null,
			environment text             not null default '',
			monitor_id  bigint           not null,
			check_in_id uuid             not null,
			status      text             not null,
			duration_ms double precision,
			trace_id    uuid
		);
		select create_hypertable('check_ins', by_range('ts', interval '1 day'), create_default_indexes => false);
		create unique index check_ins_project_id_check_in_id_status_ts_unique on check_ins (project_id, check_in_id, status, ts);
		create index check_ins_project_id_monitor_id_ts_index on check_ins (project_id, monitor_id, ts desc);
		alter table check_ins set (
			timescaledb.compress,
			timescaledb.compress_segmentby = 'project_id',
			timescaledb.compress_orderby = 'monitor_id, ts desc'
		);
		select add_compression_policy('check_ins', interval '1 day');
		select add_retention_policy('check_ins', interval '30 days');

		-- Outbox of the monitors' state changes, written by the worker, read by the alert tick.
		create table monitor_activity (
			id               bigserial   primary key,
			monitor_id       bigint      not null references monitors (id) on delete cascade,
			kind             text        not null,
			state            text        not null,
			previous_state   text        not null,
			last_checkin_at  timestamptz,
			last_status      text,
			next_expected_at timestamptz,
			created_at       timestamptz not null default now()
		);

		grant insert (project_id, environment, slug) on monitors to ronda_ingest;
		grant update (schedule_type, schedule_value, schedule_unit, timezone, checkin_margin, max_runtime,
			last_checkin_at, last_status, updated_at) on monitors to ronda_ingest;
		grant select (id, project_id, environment, slug, last_checkin_at) on monitors to ronda_ingest;
		grant usage on sequence monitors_id_seq to ronda_ingest;
		grant insert on check_ins to ronda_ingest;
		grant select (project_id, check_in_id, status, ts) on check_ins to ronda_ingest;
	`)
	return err
}
