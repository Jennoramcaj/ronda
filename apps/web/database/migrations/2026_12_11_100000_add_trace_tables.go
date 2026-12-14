package migrations

import (
	"context"
	"errors"

	"go.laravel.com/db"
)

// addTraceTables creates the phase 2 tables written by ingestion
// (docs/architecture.md, "Trace e performance"). Deduplication keys:
// a transaction is its root span, (trace_id, segment_id), and a span is
// (segment_id, span_id); both include ts because a hypertable's unique
// indexes must contain its time column, and a resent envelope repeats it.
// The unique indexes also serve the lookups by trace and by segment.
func addTraceTables(ctx context.Context) error {
	toolkit, err := db.SelectOne[bool](ctx, `select exists(select 1 from pg_extension where extname = 'timescaledb_toolkit')`)
	if err != nil {
		return err
	}
	if !toolkit {
		return errors.New("the timescaledb_toolkit extension is missing: run deploy/db-setup.sql as the database superuser before migrating (docs/deploy.md)")
	}

	_, err = db.Exec(ctx, `
		alter table events add column trace_id uuid;
		create index events_project_id_trace_id_index on events (project_id, trace_id) where trace_id is not null;

		create table transactions (
			ts            timestamptz      not null,
			received_at   timestamptz      not null,
			project_id    bigint           not null,
			environment   text,
			release       text,
			trace_id      uuid             not null,
			segment_id    bigint           not null,
			name          text             not null,
			source        text,
			op            text             not null,
			status        text,
			http_method   text,
			http_status   smallint,
			duration_ms   double precision not null,
			sample_rate   double precision not null,
			spans_dropped integer          not null default 0,
			"user"        jsonb,
			payload       jsonb            not null
		);
		select create_hypertable('transactions', by_range('ts', interval '1 day'));
		create unique index transactions_project_id_trace_id_segment_id_ts_unique on transactions (project_id, trace_id, segment_id, ts);
		create index transactions_project_id_op_name_ts_index on transactions (project_id, op, name, ts desc);
		-- Every query filters by project_id, so it segments the compressed batches;
		-- inside one, rows in time order, as the lists read them.
		alter table transactions set (
			timescaledb.compress,
			timescaledb.compress_segmentby = 'project_id',
			timescaledb.compress_orderby = 'ts desc, segment_id'
		);
		select add_compression_policy('transactions', interval '1 day');
		select add_retention_policy('transactions', interval '30 days');

		-- sample_rate is the transaction's, repeated so span aggregates can weigh their counts.
		create table spans (
			ts             timestamptz      not null,
			project_id     bigint           not null,
			environment    text,
			trace_id       uuid             not null,
			segment_id     bigint           not null,
			span_id        bigint           not null,
			parent_span_id bigint,
			op             text             not null,
			group_hash     bigint           not null,
			segment_name   text,
			segment_op     text,
			status         text,
			duration_ms    double precision not null,
			sample_rate    double precision not null,
			http_status    smallint,
			cache_hit      boolean
		);
		select create_hypertable('spans', by_range('ts', interval '1 day'));
		create unique index spans_project_id_segment_id_span_id_ts_unique on spans (project_id, segment_id, span_id, ts);
		create index spans_project_id_group_hash_ts_index on spans (project_id, group_hash, ts desc);
		-- Ordered by segment, the spans of one transaction sit together: the waterfall
		-- reads them by segment_id (min/max of each batch skips the others), and
		-- trace_id, segment_name, segment_op and environment repeat, so they compress well.
		alter table spans set (
			timescaledb.compress,
			timescaledb.compress_segmentby = 'project_id',
			timescaledb.compress_orderby = 'segment_id, span_id'
		);
		select add_compression_policy('spans', interval '1 day');
		select add_retention_policy('spans', interval '7 days');

		-- One row per group: the normalized description is stored once here, never in spans.
		create table span_groups (
			project_id  bigint      not null,
			group_hash  bigint      not null,
			op          text        not null,
			description text        not null,
			first_seen  timestamptz not null,
			primary key (project_id, group_hash)
		);

		grant insert on transactions, spans, span_groups to ronda_ingest;
		grant select (project_id, trace_id, segment_id, ts) on transactions to ronda_ingest;
		grant select (project_id, segment_id, span_id, ts) on spans to ronda_ingest;
		grant select (project_id, group_hash) on span_groups to ronda_ingest;
	`)
	return err
}
