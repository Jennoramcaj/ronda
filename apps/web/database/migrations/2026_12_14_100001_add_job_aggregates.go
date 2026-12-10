package migrations

import "context"

// addJobAggregates adds job_stats per minute, hour and day over the
// queue.process transactions (docs/architecture.md, "Job, monitor e log"),
// keyed like a job: name and queue. jobs counts first attempts, attempts
// all of them, failed_attempts those with a status other than ok; queue
// latency only of first attempts, since a retried job keeps the time it was
// first published. Counts are weighted by 1/sample_rate. It runs without a
// transaction, each statement idempotent.
func addJobAggregates(ctx context.Context) error {
	const first = `coalesce(retry_count, 0) = 0`
	statements := []string{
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
			sum(jobs) as jobs, sum(attempts) as attempts, sum(count) as count, sum(failed_attempts) as failed_attempts,
			sum(duration_sum) as duration_sum, rollup(durations) as durations,
			sum(latency_sum) as latency_sum, sum(latency_count) as latency_count, rollup(latencies) as latencies
		from aggregates.job_stats_1m
		group by 1, project_id, environment, name, queue
		with no data`,
		`create materialized view if not exists aggregates.job_stats_1d
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 day', bucket) as bucket, project_id, environment, name, queue,
			sum(jobs) as jobs, sum(attempts) as attempts, sum(count) as count, sum(failed_attempts) as failed_attempts,
			sum(duration_sum) as duration_sum, rollup(durations) as durations,
			sum(latency_sum) as latency_sum, sum(latency_count) as latency_count, rollup(latencies) as latencies
		from aggregates.job_stats_1h
		group by 1, project_id, environment, name, queue
		with no data`,
		compressAggregate("job_stats_1m"), compressAggregate("job_stats_1h"), compressAggregate("job_stats_1d"),
	}
	return withoutJobs(ctx, []string{"job_stats_1m", "job_stats_1h", "job_stats_1d"}, statements...)
}
