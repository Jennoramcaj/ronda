package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addTraceAggregates creates the continuous aggregates of phase 2
// (docs/architecture.md, "Aggregati"): per minute from the raw tables, with
// real-time on, and per hour from the minutes, rolled up. Continuous
// aggregates can't be created inside a transaction, so this migration runs
// without one and each statement is idempotent. They live in the schema
// aggregates, outside the search path: migrate:fresh drops the views it
// finds with DROP VIEW, which TimescaleDB refuses for them, while dropping
// the hypertables takes them along.
//
// A transaction or span is an error when its HTTP status is 5xx or, without
// one, when its status is set and not "ok": a 404 is not_found but no failure.
func addTraceAggregates(ctx context.Context) error {
	const isError = `case when http_status > 0 then http_status >= 500 else coalesce(status, '') not in ('', 'ok') end`
	statements := []string{
		`create schema if not exists aggregates`,
		`create materialized view if not exists aggregates.transaction_stats_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, project_id, environment, op, name,
			sum(1 / sample_rate) as weighted_count,
			count(*) as count,
			count(*) filter (where ` + isError + `) as errors,
			sum(duration_ms) as duration_sum,
			uddsketch(200, 0.001, duration_ms) as durations
		from transactions
		group by bucket, project_id, environment, op, name
		with no data`,

		`create materialized view if not exists aggregates.span_stats_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, project_id, environment, op, group_hash, segment_op, segment_name,
			sum(1 / sample_rate) as weighted_count,
			count(*) as count,
			count(*) filter (where ` + isError + `) as errors,
			sum(duration_ms) as duration_sum,
			uddsketch(200, 0.001, duration_ms) as durations,
			count(*) filter (where cache_hit) as cache_hits,
			count(cache_hit) as cache_lookups
		from spans
		group by bucket, project_id, environment, op, group_hash, segment_op, segment_name
		with no data`,

		`create materialized view if not exists aggregates.issue_counts_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, project_id, fingerprint, count(*) as count
		from events
		group by bucket, project_id, fingerprint
		with no data`,

		`create materialized view if not exists aggregates.transaction_stats_1h
		with (timescaledb.continuous, timescaledb.materialized_only = true) as
		select time_bucket('1 hour', bucket) as bucket, project_id, environment, op, name,
			sum(weighted_count) as weighted_count, sum(count) as count, sum(errors) as errors,
			sum(duration_sum) as duration_sum, rollup(durations) as durations
		from aggregates.transaction_stats_1m
		group by 1, project_id, environment, op, name
		with no data`,

		`create materialized view if not exists aggregates.span_stats_1h
		with (timescaledb.continuous, timescaledb.materialized_only = true) as
		select time_bucket('1 hour', bucket) as bucket, project_id, environment, op, group_hash, segment_op, segment_name,
			sum(weighted_count) as weighted_count, sum(count) as count, sum(errors) as errors,
			sum(duration_sum) as duration_sum, rollup(durations) as durations,
			sum(cache_hits) as cache_hits, sum(cache_lookups) as cache_lookups
		from aggregates.span_stats_1m
		group by 1, project_id, environment, op, group_hash, segment_op, segment_name
		with no data`,

		`create materialized view if not exists aggregates.issue_counts_1h
		with (timescaledb.continuous, timescaledb.materialized_only = true) as
		select time_bucket('1 hour', bucket) as bucket, project_id, fingerprint, sum(count) as count
		from aggregates.issue_counts_1m
		group by 1, project_id, fingerprint
		with no data`,
	}
	// The window a refresh recomputes must stay inside the raw retention
	// (spans: 7 days), or a refresh would empty buckets whose rows are gone.
	for _, view := range []string{"transaction_stats_1m", "span_stats_1m", "issue_counts_1m"} {
		statements = append(statements,
			`select add_continuous_aggregate_policy('aggregates.`+view+`', start_offset => interval '3 hours', end_offset => interval '1 minute', schedule_interval => interval '1 minute', if_not_exists => true)`,
			`select add_retention_policy('aggregates.`+view+`', interval '30 days', if_not_exists => true)`)
	}
	for _, view := range []string{"transaction_stats_1h", "span_stats_1h", "issue_counts_1h"} {
		statements = append(statements,
			`select add_continuous_aggregate_policy('aggregates.`+view+`', start_offset => interval '3 days', end_offset => interval '1 hour', schedule_interval => interval '1 hour', if_not_exists => true)`,
			`select add_retention_policy('aggregates.`+view+`', interval '395 days', if_not_exists => true)`)
	}

	for _, sql := range statements {
		if _, err := db.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}
