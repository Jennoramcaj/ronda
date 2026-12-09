package migrations

import "context"

// recreateSpanAggregates rebuilds the span aggregates now that ingest names
// the segment of an http.server span with its method, "GET /users/{id}"
// (docs/architecture.md, "Trace e correzioni"): buckets materialized with the
// bare name would sum GET and POST. Phase 2 is not in production, so they are
// dropped; the definitions are those of phases 2A and 2B.
func recreateSpanAggregates(ctx context.Context) error {
	const isError = `case when http_status > 0 then http_status >= 500 else coalesce(status, '') not in ('', 'ok') end`
	const sums = `sum(weighted_count) as weighted_count, sum(count) as count, sum(errors) as errors,
		sum(duration_sum) as duration_sum, rollup(durations) as durations,
		sum(cache_hits) as cache_hits, sum(cache_lookups) as cache_lookups`
	const key = `project_id, environment, op, group_hash, segment_op, segment_name`
	return withoutJobs(ctx, []string{"span_stats_1m", "span_stats_1h", "span_stats_1d"},
		`drop materialized view if exists aggregates.span_stats_1d`,
		`drop materialized view if exists aggregates.span_stats_1h`,
		`drop materialized view if exists aggregates.span_stats_1m`,
		`create materialized view if not exists aggregates.span_stats_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, `+key+`,
			sum(1 / sample_rate) as weighted_count,
			count(*) as count,
			count(*) filter (where `+isError+`) as errors,
			sum(duration_ms) as duration_sum,
			uddsketch(200, 0.001, duration_ms) as durations,
			count(*) filter (where cache_hit) as cache_hits,
			count(cache_hit) as cache_lookups
		from spans
		group by bucket, `+key+`
		with no data`,
		`create materialized view if not exists aggregates.span_stats_1h
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 hour', bucket) as bucket, `+key+`, `+sums+`
		from aggregates.span_stats_1m
		group by 1, `+key+`
		with no data`,
		`create materialized view if not exists aggregates.span_stats_1d
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 day', bucket) as bucket, `+key+`, `+sums+`
		from aggregates.span_stats_1h
		group by 1, `+key+`
		with no data`,
		compressAggregate("span_stats_1m"),
		compressAggregate("span_stats_1h"),
		compressAggregate("span_stats_1d"),
	)
}
