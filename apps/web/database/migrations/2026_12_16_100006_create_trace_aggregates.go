package migrations

import "context"

// createTraceAggregates creates the continuous aggregates of transactions,
// spans, events and jobs (docs/architecture.md, "Aggregates"): per minute from
// the raw tables, per hour from the minutes and per day from the hours, with
// the sketches rolled up, all real-time. They live in the schema aggregates,
// outside the search path: migrate:fresh drops the views it finds with DROP
// VIEW, which TimescaleDB refuses for them, while dropping the hypertables
// takes them along.
//
// Continuous aggregates can't be created inside a transaction, so this
// migration runs without one and each statement is idempotent. withoutJobs
// adds the policies (aggregatePolicies) after the compression is on.
//
// A transaction or span is an error when its HTTP status is 5xx or, without
// one, when its status is set and not "ok": a 404 is not_found but no
// failure. The HTTP method is in the key of the transactions, since a
// sentry-laravel transaction is named by the route's path alone. Jobs count
// first attempts, all attempts and failed ones, and the queue latency only
// of first attempts: a retried job keeps the time it was first published.
func createTraceAggregates(ctx context.Context) error {
	const isError = `case when http_status > 0 then http_status >= 500 else coalesce(status, '') not in ('', 'ok') end`
	class := func(c string) string {
		return `coalesce(sum(1 / sample_rate) filter (where http_status between ` + c + `00 and ` + c + `99), 0)`
	}
	const txKey = `project_id, environment, op, http_method, name`
	const txSums = `sum(weighted_count) as weighted_count, sum(count) as count, sum(errors) as errors,
			sum(status_2xx) as status_2xx, sum(status_3xx) as status_3xx,
			sum(status_4xx) as status_4xx, sum(status_5xx) as status_5xx,
			sum(duration_sum) as duration_sum, rollup(durations) as durations`
	const spanKey = `project_id, environment, op, group_hash, segment_op, segment_name`
	const spanSums = `sum(weighted_count) as weighted_count, sum(count) as count, sum(errors) as errors,
		sum(duration_sum) as duration_sum, rollup(durations) as durations,
		sum(cache_hits) as cache_hits, sum(cache_lookups) as cache_lookups`
	const first = `coalesce(retry_count, 0) = 0`
	const jobSums = `sum(jobs) as jobs, sum(attempts) as attempts, sum(count) as count, sum(failed_attempts) as failed_attempts,
			sum(duration_sum) as duration_sum, rollup(durations) as durations,
			sum(latency_sum) as latency_sum, sum(latency_count) as latency_count, rollup(latencies) as latencies`

	views := []string{
		"transaction_stats_1m", "transaction_stats_1h", "transaction_stats_1d",
		"span_stats_1m", "span_stats_1h", "span_stats_1d",
		"issue_counts_1m", "issue_counts_1h",
		"job_stats_1m", "job_stats_1h", "job_stats_1d",
	}
	statements := []string{
		`create schema if not exists aggregates`,

		`create materialized view if not exists aggregates.transaction_stats_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, ` + txKey + `,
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
		group by bucket, ` + txKey + `
		with no data`,
		`create materialized view if not exists aggregates.transaction_stats_1h
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 hour', bucket) as bucket, ` + txKey + `,
			` + txSums + `
		from aggregates.transaction_stats_1m
		group by 1, ` + txKey + `
		with no data`,
		`create materialized view if not exists aggregates.transaction_stats_1d
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 day', bucket) as bucket, ` + txKey + `,
			` + txSums + `
		from aggregates.transaction_stats_1h
		group by 1, ` + txKey + `
		with no data`,

		`create materialized view if not exists aggregates.span_stats_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, ` + spanKey + `,
			sum(1 / sample_rate) as weighted_count,
			count(*) as count,
			count(*) filter (where ` + isError + `) as errors,
			sum(duration_ms) as duration_sum,
			uddsketch(200, 0.001, duration_ms) as durations,
			count(*) filter (where cache_hit) as cache_hits,
			count(cache_hit) as cache_lookups
		from spans
		group by bucket, ` + spanKey + `
		with no data`,
		`create materialized view if not exists aggregates.span_stats_1h
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 hour', bucket) as bucket, ` + spanKey + `, ` + spanSums + `
		from aggregates.span_stats_1m
		group by 1, ` + spanKey + `
		with no data`,
		`create materialized view if not exists aggregates.span_stats_1d
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 day', bucket) as bucket, ` + spanKey + `, ` + spanSums + `
		from aggregates.span_stats_1h
		group by 1, ` + spanKey + `
		with no data`,

		`create materialized view if not exists aggregates.issue_counts_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, project_id, fingerprint, count(*) as count
		from events
		group by bucket, project_id, fingerprint
		with no data`,
		`create materialized view if not exists aggregates.issue_counts_1h
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 hour', bucket) as bucket, project_id, fingerprint, sum(count) as count
		from aggregates.issue_counts_1m
		group by 1, project_id, fingerprint
		with no data`,

		`create materialized view if not exists aggregates.job_stats_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, project_id, environment, name, queue,
			coalesce(sum(1 / sample_rate) filter (where ` + first + `), 0) as jobs,
			sum(1 / sample_rate) as attempts,
			count(*) as count,
			coalesce(sum(1 / sample_rate) filter (where coalesce(status, '') not in ('', 'ok')), 0) as failed_attempts,
			sum(duration_ms) as duration_sum,
			uddsketch(200, 0.001, duration_ms) as durations,
			coalesce(sum(queue_latency_ms) filter (where ` + first + `), 0) as latency_sum,
			count(queue_latency_ms) filter (where ` + first + `) as latency_count,
			uddsketch(200, 0.001, queue_latency_ms) filter (where ` + first + ` and queue_latency_ms is not null) as latencies
		from transactions
		where op = 'queue.process'
		group by bucket, project_id, environment, name, queue
		with no data`,
		`create materialized view if not exists aggregates.job_stats_1h
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 hour', bucket) as bucket, project_id, environment, name, queue,
			` + jobSums + `
		from aggregates.job_stats_1m
		group by 1, project_id, environment, name, queue
		with no data`,
		`create materialized view if not exists aggregates.job_stats_1d
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 day', bucket) as bucket, project_id, environment, name, queue,
			` + jobSums + `
		from aggregates.job_stats_1h
		group by 1, project_id, environment, name, queue
		with no data`,
	}
	for _, view := range views {
		statements = append(statements, compressAggregate(view))
	}
	return withoutJobs(ctx, views, statements...)
}
