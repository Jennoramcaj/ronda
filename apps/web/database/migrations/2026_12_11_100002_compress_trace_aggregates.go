package migrations

import (
	"context"

	"go.laravel.com/db"
)

// compressTraceAggregates compresses the materialized buckets of the trace
// aggregates once no refresh touches them: per minute after a day, per hour
// after a week, both past their refresh window (3 hours, 3 days). With sparse
// traffic a minute bucket holds about one row per span group and route, and
// its sketch makes it as large as the raw spans; compressed, it is about a
// tenth (docs/architecture.md, "Aggregati"). Segmented by project_id like the
// raw tables, since every query filters by it.
func compressTraceAggregates(ctx context.Context) error {
	for view, after := range map[string]string{
		"transaction_stats_1m": "1 day", "span_stats_1m": "1 day", "issue_counts_1m": "1 day",
		"transaction_stats_1h": "7 days", "span_stats_1h": "7 days", "issue_counts_1h": "7 days",
	} {
		for _, sql := range []string{
			`alter materialized view aggregates.` + view + ` set (timescaledb.compress = true,
				timescaledb.compress_segmentby = 'project_id', timescaledb.compress_orderby = 'bucket desc')`,
			`select add_compression_policy('aggregates.` + view + `', compress_after => interval '` + after + `', if_not_exists => true)`,
		} {
			if _, err := db.Exec(ctx, sql); err != nil {
				return err
			}
		}
	}
	return nil
}
