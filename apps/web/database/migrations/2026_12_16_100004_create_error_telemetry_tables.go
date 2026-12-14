package migrations

import (
	"context"
	"errors"

	"go.laravel.com/db"
)

// createErrorTelemetryTables creates the first TimescaleDB hypertables
// (docs/architecture.md, "Telemetria"): events, and client_outcomes, the
// counts of what the SDKs and ingest dropped. Chunks are daily and compress
// after a day, segmented by project, since every query filters by it; the
// retention policies are the defaults of instance_settings, which the admin
// area changes.
//
// The aggregates need timescaledb_toolkit, which only the superuser can
// create (deploy/db-setup.sql): checking it first stops a fresh install
// before any hypertable.
func createErrorTelemetryTables(ctx context.Context) error {
	toolkit, err := db.SelectOne[bool](ctx, `select exists(select 1 from pg_extension where extname = 'timescaledb_toolkit')`)
	if err != nil {
		return err
	}
	if !toolkit {
		return errors.New("the timescaledb_toolkit extension is missing: run deploy/db-setup.sql as the database superuser before migrating (docs/deploy.md)")
	}

	_, err = db.Exec(ctx, `
		create extension if not exists timescaledb;

		-- trace_id links errors to traces, transaction lists the issues of a route.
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
			payload     jsonb       not null,
			trace_id    uuid,
			transaction text
		);
		select create_hypertable('events', by_range('ts', interval '1 day'));
		create unique index events_project_id_event_id_ts_unique on events (project_id, event_id, ts);
		create index events_project_id_fingerprint_ts_index on events (project_id, fingerprint, ts desc);
		create index events_project_id_trace_id_index on events (project_id, trace_id) where trace_id is not null;
		create index events_project_id_transaction_ts_index on events (project_id, transaction, ts desc) where transaction is not null;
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
	`)
	return err
}
