package migrations

import "context"

// compressTraceAggregates turns on the compression of the trace aggregates
// and adds their policies (aggregatePolicies): refresh, retention, and
// compression of the buckets no refresh touches any more, per minute after a
// day and per hour after a week, past their refresh window (3 hours, 3 days).
// With sparse traffic a minute bucket holds about one row per span group and
// route, and its sketch makes it as large as the raw spans; compressed, it is
// about a tenth (docs/architecture.md, "Aggregati").
func compressTraceAggregates(ctx context.Context) error {
	views := []string{"transaction_stats_1m", "span_stats_1m", "issue_counts_1m", "transaction_stats_1h", "span_stats_1h", "issue_counts_1h"}
	var statements []string
	for _, view := range views {
		statements = append(statements, compressAggregate(view))
	}
	return withoutJobs(ctx, views, statements...)
}
