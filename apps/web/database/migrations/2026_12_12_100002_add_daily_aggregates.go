package migrations

import "context"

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
	statements = append(statements, compressAggregate("transaction_stats_1d"), compressAggregate("span_stats_1d"))
	// The hourly views are read, not changed, but a refresh of theirs can
	// still meet the creation of the daily ones.
	return withoutJobs(ctx, []string{"transaction_stats_1d", "span_stats_1d", "transaction_stats_1h", "span_stats_1h"}, statements...)
}
