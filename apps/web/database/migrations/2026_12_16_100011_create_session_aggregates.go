package migrations

import "context"

// createSessionAggregates counts release health per project, environment and
// release (docs/architecture.md, "Release health"): sessions started,
// exited, crashed, abnormal and unhandled are sums, since each counts once
// per session; errored sessions and users are distinct counts, as
// hyperloglog sketches that roll up across buckets. terminal_updates are
// the crashed, abnormal and unhandled updates, which the errored count
// leaves out, as the protocol says.
func createSessionAggregates(ctx context.Context) error {
	const totals = `sum(started) as started, sum(exited) as exited, sum(crashed) as crashed,
		sum(abnormal) as abnormal, sum(unhandled) as unhandled, sum(errored_count) as errored_groups`
	const rolled = `sum(started) as started, sum(exited) as exited, sum(crashed) as crashed,
		sum(abnormal) as abnormal, sum(unhandled) as unhandled, sum(errored_groups) as errored_groups,
		sum(terminal_updates) as terminal_updates, rollup(errored_sessions) as errored_sessions,
		rollup(users) as users, rollup(crashed_users) as crashed_users`
	return withoutJobs(ctx, []string{"session_stats_1m", "session_stats_1h", "session_stats_1d"},
		`create materialized view if not exists aggregates.session_stats_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, project_id, environment, release, `+totals+`,
			coalesce(sum(crashed + abnormal + unhandled) filter (where not aggregate), 0) as terminal_updates,
			hyperloglog(4096, sid) filter (where errored and sid is not null) as errored_sessions,
			hyperloglog(4096, did_hash) filter (where started > 0 and did_hash is not null) as users,
			hyperloglog(4096, did_hash) filter (where crashed > 0 and did_hash is not null) as crashed_users
		from session_updates
		group by bucket, project_id, environment, release
		with no data`,
		`create materialized view if not exists aggregates.session_stats_1h
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 hour', bucket) as bucket, project_id, environment, release, `+rolled+`
		from aggregates.session_stats_1m
		group by 1, project_id, environment, release
		with no data`,
		`create materialized view if not exists aggregates.session_stats_1d
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 day', bucket) as bucket, project_id, environment, release, `+rolled+`
		from aggregates.session_stats_1h
		group by 1, project_id, environment, release
		with no data`,
		compressAggregate("session_stats_1m"), compressAggregate("session_stats_1h"), compressAggregate("session_stats_1d"),
	)
}
