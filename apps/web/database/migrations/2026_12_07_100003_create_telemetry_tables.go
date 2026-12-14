package migrations

import (
	"context"

	"go.laravel.com/db"
)

// createTelemetryTables creates the TimescaleDB hypertables written by the
// ingestion service. Retention here is the global policy; per-project
// retention comes in phase 4 (docs/architecture.md, "Retention").
func createTelemetryTables(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		create extension if not exists timescaledb;

		create table events (
			ts          timestamptz not null,
			received_at timestamptz not null,
			project_id  bigint      not null,
			event_id    uuid        not null,
			fingerprint char(32)    not null,
			level       text        not null,
			platform    text        not null,
			environment text,
			release     text,
			title       text        not null,
			culprit     text        not null,
			"user"      jsonb,
			tags        jsonb       not null default '{}',
			payload     jsonb       not null
		);
		select create_hypertable('events', by_range('ts', interval '1 day'));
		create unique index events_project_id_event_id_ts_unique on events (project_id, event_id, ts);
		create index events_project_id_fingerprint_ts_index on events (project_id, fingerprint, ts desc);
		alter table events set (
			timescaledb.compress,
			timescaledb.compress_segmentby = 'project_id',
			timescaledb.compress_orderby = 'ts desc, event_id'
		);
		select add_compression_policy('events', interval '1 day');
		select add_retention_policy('events', interval '30 days');

		-- Counts of what was dropped, one row per minute and key: source sdk for the
		-- client_report items of the SDKs, server for ingest's own drops. A client
		-- report's reason is the SDK's text, so only the source tells them apart.
		create table client_outcomes (
			bucket     timestamptz not null,
			project_id bigint      not null,
			source     text        not null,
			category   text        not null,
			reason     text        not null,
			quantity   bigint      not null
		);
		select create_hypertable('client_outcomes', by_range('bucket', interval '7 days'));
		create unique index client_outcomes_key_unique on client_outcomes (project_id, bucket, source, category, reason);
		select add_retention_policy('client_outcomes', interval '30 days');

		-- RETURNING, the ON CONFLICT target and DO UPDATE read these columns, so Postgres asks for SELECT on them.
		grant insert on events to ronda_ingest;
		grant select (project_id, event_id, ts) on events to ronda_ingest;
		grant insert on client_outcomes to ronda_ingest;
		grant update (quantity), select (bucket, project_id, source, category, reason, quantity) on client_outcomes to ronda_ingest;
	`)
	return err
}
