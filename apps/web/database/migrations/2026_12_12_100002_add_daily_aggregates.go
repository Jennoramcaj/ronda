package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addDailyAggregates adds a daily level over the hourly trace aggregates, for
// the totals of periods past a day (docs/architecture.md, "Viste di
// performance"): over 30 days the hourly rows of a busy project are more than
// a million sketches to roll up, the daily ones about a thirtieth. Real-time
// like the hourly ones: what the daily refresh hasn't materialized yet comes
// from the hours. It runs without a transaction, each statement idempotent.
func addDailyAggregates(ctx context.Context) error {
	statements := []string{
		`create materialized view if not exists aggregates.transaction_stats_1d
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 day', bucket) as bucket, project_id, environment, op, http_method, name,
			sum(weighted_count) as weighted_count, sum(count) as count, sum(errors) as errors,
			sum(status_2xx) as status_2xx, sum(status_3xx) as status_3xx,
			sum(status_4xx) as status_4xx, sum(status_5xx) as status_5xx,
			sum(duration_sum) as duration_sum, rollup(durations) as durations
		from aggregates.transaction_stats_1h
		group by 1, project_id, environment, op, http_method, name
		with no data`,
		`create materialized view if not exists aggregates.span_stats_1d
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 day', bucket) as bucket, project_id, environment, op, group_hash, segment_op, segment_name,
			sum(weighted_count) as weighted_count, sum(count) as count, sum(errors) as errors,
			sum(duration_sum) as duration_sum, rollup(durations) as durations,
			sum(cache_hits) as cache_hits, sum(cache_lookups) as cache_lookups
		from aggregates.span_stats_1h
		group by 1, project_id, environment, op, group_hash, segment_op, segment_name
		with no data`,
	}
	// Compression set before the policies: a refresh job starts as soon as its
	// policy exists, and an ALTER racing it deadlocks.
	for _, view := range []string{"transaction_stats_1d", "span_stats_1d"} {
		statements = append(statements,
			`alter materialized view aggregates.`+view+` set (timescaledb.compress = true,
				timescaledb.compress_segmentby = 'project_id', timescaledb.compress_orderby = 'bucket desc')`,
			`select add_continuous_aggregate_policy('aggregates.`+view+`', start_offset => interval '3 days', end_offset => interval '1 hour', schedule_interval => interval '1 hour', if_not_exists => true)`,
			`select add_retention_policy('aggregates.`+view+`', interval '395 days', if_not_exists => true)`,
			`select add_compression_policy('aggregates.`+view+`', compress_after => interval '7 days', if_not_exists => true)`)
	}
	for _, sql := range statements {
		if _, err := db.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}
