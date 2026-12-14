package migrations

import "context"

// createLogAggregates counts logs per minute and level, for the histograms of
// the log view. It runs without a transaction, each statement idempotent.
func createLogAggregates(ctx context.Context) error {
	return withoutJobs(ctx, []string{"log_counts_1m"},
		`create materialized view if not exists aggregates.log_counts_1m
		with (timescaledb.continuous, timescaledb.materialized_only = false) as
		select time_bucket('1 minute', ts) as bucket, project_id, environment, level, count(*) as count
		from logs
		group by bucket, project_id, environment, level
		with no data`,
		compressAggregate("log_counts_1m"),
	)
}
