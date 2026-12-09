package migrations

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/db"
)

// recreateTransactionAggregates rebuilds the transaction aggregates of phase
// 2A with the HTTP method in their key and weighted counts per status class
// (docs/architecture.md, "Viste di performance"): phase 2 is not in
// production, so the buckets materialized so far are dropped. It also makes
// every hourly aggregate real-time, so reading one covers the hours its
// refresh hasn't materialized yet. Like the first aggregates migration it
// runs without a transaction and each statement is idempotent.
func recreateTransactionAggregates(ctx context.Context) error {
	const isError = `case when http_status > 0 then http_status >= 500 else coalesce(status, '') not in ('', 'ok') end`
	class := func(c string) string {
		return `coalesce(sum(1 / sample_rate) filter (where http_status between ` + c + `00 and ` + c + `99), 0)`
	}
	// Their refresh jobs, scheduled by the previous migration, may be running:
	// unschedule them first, then retry the drops a job got in the way of.
	if _, err := db.Exec(ctx, `select delete_job(job_id) from timescaledb_information.jobs
		where hypertable_schema = 'aggregates' and hypertable_name in ('transaction_stats_1m', 'transaction_stats_1h')`); err != nil {
		return err
	}
	for _, view := range []string{"transaction_stats_1h", "transaction_stats_1m"} {
		for attempt := 0; ; attempt++ {
			_, err := db.Exec(ctx, `drop materialized view if exists aggregates.`+view)
			if err == nil {
				break
			}
			if attempt == 20 || !strings.Contains(err.Error(), "concurrently") {
				return err
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	statements := []string{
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
	}
	// Every ALTER before the policies: a refresh job starts as soon as its
	// policy exists, and an ALTER racing it deadlocks.
	for _, view := range []string{"transaction_stats_1m", "transaction_stats_1h"} {
		statements = append(statements, `alter materialized view aggregates.`+view+` set (timescaledb.compress = true,
			timescaledb.compress_segmentby = 'project_id', timescaledb.compress_orderby = 'bucket desc')`)
	}
	statements = append(statements,
		`select add_continuous_aggregate_policy('aggregates.transaction_stats_1m', start_offset => interval '3 hours', end_offset => interval '1 minute', schedule_interval => interval '1 minute', if_not_exists => true)`,
		`select add_retention_policy('aggregates.transaction_stats_1m', interval '30 days', if_not_exists => true)`,
		`select add_compression_policy('aggregates.transaction_stats_1m', compress_after => interval '1 day', if_not_exists => true)`,
		`select add_continuous_aggregate_policy('aggregates.transaction_stats_1h', start_offset => interval '3 days', end_offset => interval '1 hour', schedule_interval => interval '1 hour', if_not_exists => true)`,
		`select add_retention_policy('aggregates.transaction_stats_1h', interval '395 days', if_not_exists => true)`,
		`select add_compression_policy('aggregates.transaction_stats_1h', compress_after => interval '7 days', if_not_exists => true)`)
	for _, sql := range statements {
		if _, err := db.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}
