package migrations

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
)

// aggregatePolicy is how a continuous aggregate is kept: refresh window and
// interval, retention, compression (docs/architecture.md, "Aggregates").
// batches, when set, caps the work of a run: buckets per batch and batches
// per run, newest first; what is left waits for the next runs.
type aggregatePolicy struct {
	start, end, every, retention, compressAfter string
	batchBuckets, maxBatches                    int
}

// The per-minute aggregates refresh 25 hours back: ingest accepts rows up to
// a day old (store.LateAfter), and a refresh recomputes only the buckets
// those rows invalidated. Compression must start past the refresh window.
// The hourly and daily ones refresh 3 days back, which covers it; rows
// reach them through the per-minute aggregates they read.
// TestIntegrationLateAfterFitsCompression (ingest) checks the windows.
//
// Invalidations are time ranges of the whole table, not of a project: late
// rows spread over the day make a refresh recompute the whole day, for every
// project (55 s for 15 million logs). A run of a per-minute aggregate does at
// most 3 batches of 60 buckets, the newest first: 3 hours, the window before
// 4A, and late rows catch up over the next runs (docs/architecture.md,
// "Aggregates").
var (
	minutePolicy = aggregatePolicy{"25 hours", "1 minute", "1 minute", "30 days", "2 days", 60, 3}
	hourPolicy   = aggregatePolicy{"3 days", "1 hour", "1 hour", "395 days", "7 days", 0, 0}
)

// aggregatePolicies are the policies of every continuous aggregate, by view.
var aggregatePolicies = map[string]aggregatePolicy{
	"transaction_stats_1m": minutePolicy, "span_stats_1m": minutePolicy, "issue_counts_1m": minutePolicy,
	"transaction_stats_1h": hourPolicy, "span_stats_1h": hourPolicy, "issue_counts_1h": hourPolicy,
	"transaction_stats_1d": hourPolicy, "span_stats_1d": hourPolicy,
	"job_stats_1m": minutePolicy, "job_stats_1h": hourPolicy, "job_stats_1d": hourPolicy,
	"log_counts_1m":    minutePolicy,
	"session_stats_1m": minutePolicy, "session_stats_1h": hourPolicy, "session_stats_1d": hourPolicy,
}

// withoutJobs changes continuous aggregates with no job of theirs around: a
// refresh job starts as soon as its policy exists, and an ALTER or DROP on
// its view racing it deadlocks or fails with "tuple concurrently updated".
// It deletes the jobs of views, waits for those running to end, runs the
// statements, then adds the policies of the views that exist, compression
// included, so their compression must be on. The first run of each job is
// one interval later, so a migration right after this one meets no job.
// Statements must be idempotent: the migration runs without a transaction.
func withoutJobs(ctx context.Context, views []string, statements ...string) error {
	jobs, err := db.Select[int64](ctx, `select job_id from timescaledb_information.jobs
		where hypertable_schema = 'aggregates' and hypertable_name in (?)`, db.In(views))
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if err := retryOnJobs(ctx, fmt.Sprintf(`select delete_job(%d)`, job)); err != nil {
			return err
		}
	}
	for _, job := range jobs {
		// A deleted job that was running keeps its background worker until it ends.
		for range 600 {
			running, err := db.SelectOne[bool](ctx, `select exists(select 1 from pg_stat_activity where application_name like ?)`,
				fmt.Sprintf("%%[%d]", job))
			if err != nil {
				return err
			}
			if !running {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	for _, sql := range statements {
		if err := retryOnJobs(ctx, sql); err != nil {
			return err
		}
	}
	for _, view := range views {
		exists, err := db.SelectOne[bool](ctx, `select exists(select 1 from timescaledb_information.continuous_aggregates
			where view_schema = 'aggregates' and view_name = ?)`, view)
		if err != nil {
			return err
		}
		if exists {
			if err := addAggregatePolicies(ctx, view); err != nil {
				return err
			}
		}
	}
	return nil
}

func addAggregatePolicies(ctx context.Context, view string) error {
	p, ok := aggregatePolicies[view]
	if !ok {
		return fmt.Errorf("no policies for aggregates.%s", view)
	}
	name := "aggregates." + view
	batches := ""
	if p.maxBatches > 0 {
		batches = fmt.Sprintf(`, buckets_per_batch => %d, max_batches_per_execution => %d, refresh_newest_first => true`, p.batchBuckets, p.maxBatches)
	}
	for _, sql := range []string{
		`select add_continuous_aggregate_policy('` + name + `', start_offset => interval '` + p.start + `', end_offset => interval '` + p.end + `',
			schedule_interval => interval '` + p.every + `', initial_start => now() + interval '` + p.every + `', if_not_exists => true` + batches + `)`,
		`select add_retention_policy('` + name + `', interval '` + p.retention + `', initial_start => now() + interval '1 day', if_not_exists => true)`,
		`select add_compression_policy('` + name + `', compress_after => interval '` + p.compressAfter + `', initial_start => now() + interval '1 hour', if_not_exists => true)`,
	} {
		if err := retryOnJobs(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}

// retryOnJobs runs sql, again while a background job of another aggregate
// gets in its way (a shared catalog row, a lock taken in another order).
func retryOnJobs(ctx context.Context, sql string) error {
	var err error
	for range 50 {
		if _, err = db.Exec(ctx, sql); err == nil {
			return nil
		}
		if msg := err.Error(); !strings.Contains(msg, "deadlock detected") && !strings.Contains(msg, "tuple concurrently") {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}

// compressAggregate turns on the compression of a continuous aggregate,
// segmented by project like the raw tables, since every query filters by it.
func compressAggregate(view string) string {
	return `alter materialized view aggregates.` + view + ` set (timescaledb.compress = true,
		timescaledb.compress_segmentby = 'project_id', timescaledb.compress_orderby = 'bucket desc')`
}
