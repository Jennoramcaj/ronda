package migrations

import (
	"context"

	"go.laravel.com/db"
)

// createTraceTables creates the trace tables written by ingest
// (docs/architecture.md, "Traces and performance", "Jobs, monitors and logs").
// Deduplication keys: a transaction is its root span, (trace_id, segment_id),
// and a span is (segment_id, span_id); both include ts because a
// hypertable's unique indexes must contain its time column, and a resent
// envelope repeats it. The unique indexes also serve the lookups by trace and
// by segment. A queue.process transaction is one attempt of a job: the
// attempts share its message_id, and other transactions leave the job
// columns null.
func createTraceTables(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		create table transactions (
			ts               timestamptz      not null,
			received_at      timestamptz      not null,
			project_id       bigint           not null,
			environment      text,
			release          text,
			trace_id         uuid             not null,
			segment_id       bigint           not null,
			name             text             not null,
			source           text,
			op               text             not null,
			status           text,
			http_method      text,
			http_status      smallint,
			duration_ms      double precision not null,
			sample_rate      double precision not null,
			spans_dropped    integer          not null default 0,
			"user"           jsonb,
			payload          jsonb            not null,
			message_id       text,
			retry_count      integer,
			queue            text,
			queue_latency_ms double precision
		);
		select create_hypertable('transactions', by_range('ts', interval '1 day'));
		create unique index transactions_project_id_trace_id_segment_id_ts_unique on transactions (project_id, trace_id, segment_id, ts);
		create index transactions_project_id_op_name_ts_index on transactions (project_id, op, name, ts desc);
		create index transactions_project_id_message_id_index on transactions (project_id, message_id) where message_id is not null;
		-- The user filter and the users view: only the transactions of signed-in users
		-- (sentry-laravel sends the user with send_default_pii).
		create index transactions_project_id_user_id_ts_index on transactions (project_id, ("user"->>'id'), ts desc)
			where "user"->>'id' is not null;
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

		-- The N+1 candidates: ingest counts the repeats of each query group in a
		-- static transaction and writes those repeated at least twice; the
		-- project's threshold applies when reading.
		create table query_repeats (
			ts                timestamptz      not null,
			project_id        bigint           not null,
			environment       text,
			segment_op        text             not null,
			segment_name      text             not null,
			trace_id          uuid             not null,
			segment_id        bigint           not null,
			group_hash        bigint           not null,
			repeats           integer          not null,
			total_duration_ms double precision not null,
			sample_rate       double precision not null
		);
		select create_hypertable('query_repeats', by_range('ts', interval '1 day'));
		create unique index query_repeats_project_id_segment_id_group_hash_ts_unique on query_repeats (project_id, segment_id, group_hash, ts);
		create index query_repeats_project_id_group_hash_segment_name_ts_index on query_repeats (project_id, group_hash, segment_name, ts desc);
		alter table query_repeats set (
			timescaledb.compress,
			timescaledb.compress_segmentby = 'project_id',
			timescaledb.compress_orderby = 'ts desc, segment_id'
		);
		select add_compression_policy('query_repeats', interval '1 day');
		select add_retention_policy('query_repeats', interval '30 days');
	`)
	return err
}
