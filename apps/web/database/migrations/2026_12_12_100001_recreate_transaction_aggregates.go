package migrations

import "context"

// recreateTransactionAggregates rebuilds the transaction aggregates of phase
// 2A with the HTTP method in their key and weighted counts per status class
// (docs/architecture.md, "Viste di performance"): phase 2 is not in
// production, so the buckets materialized so far are dropped. It also makes
// every hourly aggregate real-time, so reading one covers the hours its
// refresh hasn't materialized yet. It runs without a transaction, each
// statement idempotent, and without the jobs of the views it changes.
func recreateTransactionAggregates(ctx context.Context) error {
	const isError = `case when http_status > 0 then http_status >= 500 else coalesce(status, '') not in ('', 'ok') end`
	class := func(c string) string {
		return `coalesce(sum(1 / sample_rate) filter (where http_status between ` + c + `00 and ` + c + `99), 0)`
	}
	statements := []string{
		`drop materialized view if exists aggregates.transaction_stats_1h`,
		`drop materialized view if exists aggregates.transaction_stats_1m`,
		`create materialized view if not exists aggregates.transaction_stats_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, project_id, environment, op, http_method, name,
			sum(1 / sample_rate) as weighted_count,
			count(*) as count,
			count(*) filter (where ` + isError + `) as errors,
			` + class("2") + ` as status_2xx,
			` + class("3") + ` as status_3xx,
			` + class("4") + ` as status_4xx,
			` + class("5") + ` as status_5xx,
			sum(duration_ms) as duration_sum,
			uddsketch(200, 0.001, duration_ms) as durations
		from transactions
		group by bucket, project_id, environment, op, http_method, name
		with no data`,
		`create materialized view if not exists aggregates.transaction_stats_1h
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 hour', bucket) as bucket, project_id, environment, op, http_method, name,
			sum(weighted_count) as weighted_count, sum(count) as count, sum(errors) as errors,
			sum(status_2xx) as status_2xx, sum(status_3xx) as status_3xx,
			sum(status_4xx) as status_4xx, sum(status_5xx) as status_5xx,
			sum(duration_sum) as duration_sum, rollup(durations) as durations
		from aggregates.transaction_stats_1m
		group by 1, project_id, environment, op, http_method, name
		with no data`,
		`alter materialized view aggregates.span_stats_1h set (timescaledb.materialized_only = false)`,
		`alter materialized view aggregates.issue_counts_1h set (timescaledb.materialized_only = false)`,
		compressAggregate("transaction_stats_1m"),
		compressAggregate("transaction_stats_1h"),
	}
	return withoutJobs(ctx, []string{"transaction_stats_1m", "transaction_stats_1h", "span_stats_1h", "issue_counts_1h"}, statements...)
}
