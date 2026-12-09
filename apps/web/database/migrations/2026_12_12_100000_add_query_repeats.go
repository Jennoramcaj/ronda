package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addQueryRepeats stores the N+1 candidates of phase 2B (docs/architecture.md,
// "Viste di performance"): ingest counts the repeats of each query group in a
// static transaction and writes those repeated at least twice. The threshold
// is the project's, applied when reading, so changing it covers the past too.
func addQueryRepeats(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table projects add column n_plus_one_threshold integer not null default 5
			check (n_plus_one_threshold between 2 and 100);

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

		grant insert on query_repeats to ronda_ingest;
		grant select (project_id, segment_id, group_hash, ts) on query_repeats to ronda_ingest;
	`)
	return err
}
