package telemetry

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.laravel.com/db"
)

// Range is the time a performance view reads, ending now, and the buckets of
// its charts (docs/architecture.md, "Viste di performance"). It is the only
// place that chooses which aggregates a query reads.
type Range struct {
	Period string    `json:"period"` // the preset, or the one "Reset" goes back to
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Step   int64     `json:"step"` // chart bucket, in seconds
	// Custom is a range chosen with from and to rather than a preset.
	Custom bool `json:"custom"`
	// noMinutes is a range that starts before the per-minute aggregates keep
	// data: it reads the hourly ones.
	noMinutes bool
}

// Bucket is the duration of a chart bucket.
func (r Range) Bucket() time.Duration { return time.Duration(r.Step) * time.Second }

// RangePeriods are the periods of the views with their chart buckets.
var RangePeriods = map[string]struct{ Period, Bucket time.Duration }{
	"1h":  {time.Hour, time.Minute},
	"6h":  {6 * time.Hour, 5 * time.Minute},
	"24h": {24 * time.Hour, 15 * time.Minute},
	"7d":  {7 * 24 * time.Hour, time.Hour},
	"30d": {30 * 24 * time.Hour, 6 * time.Hour},
}

// minuteLimit is the longest range totaled from the per-minute aggregates,
// hourLimit from the hourly ones; longer ranges are totaled by day.
const (
	minuteLimit = 6 * time.Hour
	hourLimit   = 24 * time.Hour
)

// NewRange is the range of a period ending at now: up to 6 hours it starts at
// a bucket boundary, up to a day at an hour boundary, beyond at a day
// boundary (UTC), so its whole hours or days come from the hourly or daily
// aggregates. Its last bucket is partial. An unknown period is 24h.
func NewRange(period string, now time.Time) Range {
	p, ok := RangePeriods[period]
	if !ok {
		period, p = "24h", RangePeriods["24h"]
	}
	now = now.UTC()
	var start time.Time
	switch {
	case p.Period <= minuteLimit:
		start = now.Truncate(p.Bucket).Add(p.Bucket - p.Period)
	case p.Period <= hourLimit:
		start = now.Truncate(time.Hour).Add(time.Hour - p.Period)
	default:
		start = now.Truncate(24 * time.Hour).Add(24*time.Hour - p.Period)
	}
	return SeriesRange(period, start, now, p.Bucket)
}

// SeriesRange is a range with its own buckets, as the issue charts use.
func SeriesRange(period string, start, end time.Time, bucket time.Duration) Range {
	return Range{Period: period, Start: start.UTC(), End: end.UTC(), Step: int64(bucket / time.Second)}
}

// Buckets is the number of chart buckets, the last one partial.
func (r Range) Buckets() int {
	return int((r.End.Sub(r.Start) + r.Bucket() - 1) / r.Bucket())
}

// totals is the aggregate of a family ("transaction_stats", "span_stats")
// that totals over the range read: per minute up to 6 hours, per hour up to
// a day, per day beyond. The hourly and daily aggregates are real-time, so
// they also cover what their refresh hasn't materialized yet, from the level
// below.
func (r Range) totals(family string) string {
	switch span := r.End.Sub(r.Start); {
	case span <= minuteLimit && !r.noMinutes:
		return "aggregates." + family + "_1m"
	case span <= hourLimit:
		return "aggregates." + family + "_1h"
	}
	return "aggregates." + family + "_1d"
}

// series is the aggregate a chart reads: buckets shorter than an hour come
// from the per-minute aggregates, the others from the hourly ones.
func (r Range) series(family string) string {
	if (r.Bucket() < time.Hour || r.End.Sub(r.Start) <= minuteLimit) && !r.noMinutes {
		return "aggregates." + family + "_1m"
	}
	return "aggregates." + family + "_1h"
}

// source is what a query of the views reads: an aggregate, with its totals
// and series tables, or a subquery shaped like one, with its arguments.
type source struct {
	totals, series string
	args           []any
}

func (r Range) aggregate(family string) source {
	return source{totals: r.totals(family), series: r.series(family)}
}

// requests is transaction_stats for the requests of a project, or of one of
// its users: the aggregates have no user, so a user's per-minute aggregate is
// computed from the raw transactions of the range, with the same columns.
// ponytail: scans the project's transactions in the range; a user column in
// the aggregates when projects send millions of requests a day.
func (r Range) requests(projectID int64, user string) source {
	if user == "" {
		return r.aggregate("transaction_stats")
	}
	class := func(c string) string {
		return `coalesce(sum(1 / sample_rate) filter (where http_status between ` + c + `00 and ` + c + `99), 0)`
	}
	sub := `(select time_bucket('1 minute', ts) as bucket, project_id, environment, op, http_method, name,
			sum(1 / sample_rate) as weighted_count, count(*) as count,
			count(*) filter (where case when http_status > 0 then http_status >= 500 else coalesce(status, '') not in ('', 'ok') end) as errors,
			` + class("2") + ` as status_2xx, ` + class("3") + ` as status_3xx,
			` + class("4") + ` as status_4xx, ` + class("5") + ` as status_5xx,
			sum(duration_ms) as duration_sum, uddsketch(200, 0.001, duration_ms) as durations
		from transactions
		where project_id = ? and ts >= ? and ts < ? and ` + isRequest + ` and "user"->>'id' = ?
		group by 1, 2, 3, 4, 5, 6) u`
	raw := r.raw()
	return source{totals: sub, series: sub, args: []any{projectID, raw.Start, raw.End, user}}
}

// within filters a table by project, range and environment: on column ts for
// the raw tables, bucket for the aggregates.
func (r Range) within(column string, projectID int64, environment string) (string, []any) {
	sql := ` project_id = ? and ` + column + ` >= ? and ` + column + ` < ?`
	args := []any{projectID, r.Start, r.End}
	switch environment {
	case "":
	case NoEnvironment:
		sql += ` and environment is null`
	default:
		sql += ` and environment = ?`
		args = append(args, environment)
	}
	return sql, args
}

// bucketOf is the chart bucket of a time column, aligned on the range start.
func (r Range) bucketOf(column string) (string, []any) {
	return `time_bucket(?::interval, ` + column + `, ?::timestamptz)`, []any{fmt.Sprintf("%d seconds", r.Step), r.Start}
}

// index is the chart bucket of t, or -1 outside the range.
func (r Range) index(t time.Time) int {
	i := int(t.Sub(r.Start) / r.Bucket())
	if t.Before(r.Start) || i >= r.Buckets() {
		return -1
	}
	return i
}

// The weighted measures, the same everywhere (docs/architecture.md, "Viste di
// performance"): duration_sum is the raw sum, so it is extrapolated like the
// counts, and an average is the total time over the weighted count.
const (
	weightedCount = `sum(weighted_count)`
	totalTime     = `sum(duration_sum * weighted_count / count)`
)

// isQuery is the op of a database query span, as normalize.IsQuery.
const isQuery = `(op = 'db' or op like 'db.%') and op <> 'db.transaction'`

// PerformanceFilter is what the performance views share in the query string.
type PerformanceFilter struct {
	Environment string `json:"environment"`
	Period      string `json:"period"`
	Sort        string `json:"sort"`
	User        string `json:"user"`       // a user's id: only the requests views read it
	Query       string `json:"query"`      // text searched in the names of a list
	Connection  string `json:"connection"` // a query's database: only the queries view reads it
	From        string `json:"from"`       // a custom range, RFC 3339 (CustomRange)
	To          string `json:"to"`
}

func (f PerformanceFilter) Normalize() PerformanceFilter {
	if _, ok := RangePeriods[f.Period]; !ok {
		f.Period = "24h"
	}
	if len(f.Environment) > 200 {
		f.Environment = ""
	}
	if len(f.Sort) > 32 {
		f.Sort = ""
	}
	if len(f.User) > 200 {
		f.User = ""
	}
	if len(f.Query) > 200 {
		f.Query = ""
	}
	if len(f.Connection) > 100 {
		f.Connection = ""
	}
	if len(f.From) > 40 || len(f.To) > 40 {
		f.From, f.To = "", ""
	}
	return f
}

// orderBy is the ORDER BY of a list: one of the whitelisted expressions, the
// default for anything else.
func orderBy(sorts map[string]string, sort, fallback string) string {
	if o, ok := sorts[sort]; ok {
		return o
	}
	return sorts[fallback]
}

// Tabs are the performance views a project has data for, in the retention of
// the hourly aggregates (real-time, so up to now) and of query_repeats.
type Tabs struct {
	Releases     bool `json:"releases"`
	Requests     bool `json:"requests"`
	Jobs         bool `json:"jobs"`
	Commands     bool `json:"commands"`
	Scheduler    bool `json:"scheduler"`
	Queries      bool `json:"queries"`
	NPlusOne     bool `json:"n_plus_one" db:"n_plus_one"`
	OutgoingHTTP bool `json:"outgoing_http" db:"outgoing_http"`
	Cache        bool `json:"cache"`
	Logs         bool `json:"logs"`
}

func ProjectTabs(ctx context.Context, projectID int64, threshold int64) (Tabs, error) {
	return db.SelectOne[Tabs](ctx, `
		select
			exists(select 1 from aggregates.session_stats_1h where project_id = ?)
				or exists(select 1 from issues where project_id = ? and first_release is not null) as releases,
			exists(select 1 from aggregates.transaction_stats_1h where project_id = ? and `+isRequest+`) as requests,
			exists(select 1 from aggregates.job_stats_1h where project_id = ?) as jobs,
			exists(select 1 from aggregates.transaction_stats_1h where project_id = ? and `+Commands.where+`) as commands,
			exists(select 1 from monitors where project_id = ?) as scheduler,
			exists(select 1 from aggregates.span_stats_1h where project_id = ? and `+isQuery+`) as queries,
			exists(select 1 from query_repeats where project_id = ? and repeats >= ?) as n_plus_one,
			exists(select 1 from aggregates.span_stats_1h where project_id = ? and op = 'http.client') as outgoing_http,
			exists(select 1 from aggregates.span_stats_1h where project_id = ? and op like 'cache.%') as cache,
			exists(select 1 from aggregates.log_counts_1m where project_id = ?) as logs`,
		projectID, projectID, projectID, projectID, projectID, projectID, projectID, projectID, threshold, projectID, projectID, projectID)
}

// PerformanceEnvironments are the environments of a project's transactions
// in the last 30 days, for the filter.
func PerformanceEnvironments(ctx context.Context, projectID int64, now time.Time) ([]string, error) {
	return db.Select[string](ctx, `
		select distinct coalesce(environment, '') from aggregates.transaction_stats_1h
		where project_id = ? and bucket >= ? order by 1 limit 50`, projectID, now.Add(-30*24*time.Hour))
}

// Stats are the totals of a set of transactions or spans over a range.
type Stats struct {
	Count     float64  `json:"count"`
	Errors    float64  `json:"errors"`
	TotalTime float64  `json:"total_time"`
	Avg       *float64 `json:"avg"`
	P50       *float64 `json:"p50" db:"p50"`
	P95       *float64 `json:"p95" db:"p95"`
	P99       *float64 `json:"p99" db:"p99"`
}

// StatPoint is one chart bucket.
type StatPoint struct {
	T         time.Time `json:"t"`
	Count     float64   `json:"count"`
	Errors    float64   `json:"errors"`
	Avg       *float64  `json:"avg"`
	P50       *float64  `json:"p50" db:"p50"`
	P95       *float64  `json:"p95" db:"p95"`
	Status2xx float64   `json:"status_2xx" db:"status_2xx"`
	Status3xx float64   `json:"status_3xx" db:"status_3xx"`
	Status4xx float64   `json:"status_4xx" db:"status_4xx"`
	Status5xx float64   `json:"status_5xx" db:"status_5xx"`
}

// fill puts the rows of a chart in their buckets; empty buckets are zero.
func (r Range) fill(rows []StatPoint) []StatPoint {
	return fillBuckets(r, rows, func(p *StatPoint) *time.Time { return &p.T })
}

// fillBuckets puts rows in the buckets of a range by the time at returns:
// one row a bucket, the empty ones zero with only their time.
func fillBuckets[T any](r Range, rows []T, at func(*T) *time.Time) []T {
	out := make([]T, r.Buckets())
	for i := range out {
		*at(&out[i]) = r.Start.Add(time.Duration(i) * r.Bucket())
	}
	for _, row := range rows {
		if i := r.index(*at(&row)); i >= 0 {
			*at(&row) = *at(&out[i])
			out[i] = row
		}
	}
	return out
}

// percentiles is the outer select of a query that rolled up a sketch.
const percentiles = `approx_percentile(0.5, sketch) as p50, approx_percentile(0.95, sketch) as p95, approx_percentile(0.99, sketch) as p99`

// statsOf totals the rows of a source matching where, with errors as the
// expression of the weighted errors.
func (r Range) statsOf(ctx context.Context, src source, projectID int64, environment, errors, where string, args ...any) (Stats, error) {
	filter, fargs := r.within("bucket", projectID, environment)
	sql := `select count, errors, total_time, total_time / nullif(count, 0) as avg, ` + percentiles + ` from (
		select coalesce(` + weightedCount + `, 0) as count, coalesce(` + errors + `, 0) as errors,
			coalesce(` + totalTime + `, 0) as total_time, rollup(durations) as sketch
		from ` + src.totals + ` where` + filter + ` and ` + where + `) s`
	return db.SelectOne[Stats](ctx, sql, slices.Concat(src.args, fargs, args)...)
}

// seriesOf charts the rows of a source matching where; withClasses adds the
// HTTP status classes of the transaction aggregates.
func (r Range) seriesOf(ctx context.Context, src source, projectID int64, environment, errors string, withClasses bool, where string, args ...any) ([]StatPoint, error) {
	filter, fargs := r.within("bucket", projectID, environment)
	bucket, bargs := r.bucketOf("bucket")
	outer, inner := "", ""
	if withClasses {
		outer = `, status_2xx, status_3xx, status_4xx, status_5xx`
		inner = `, sum(status_2xx) as status_2xx, sum(status_3xx) as status_3xx, sum(status_4xx) as status_4xx, sum(status_5xx) as status_5xx`
	}
	sql := `select t, count, errors, total_time / nullif(count, 0) as avg,
			approx_percentile(0.5, sketch) as p50, approx_percentile(0.95, sketch) as p95` + outer + ` from (
		select ` + bucket + ` as t, ` + weightedCount + ` as count, ` + errors + ` as errors, ` + totalTime + ` as total_time,
			rollup(durations) as sketch` + inner + `
		from ` + src.series + ` where` + filter + ` and ` + where + ` group by 1) s`
	rows, err := db.Select[StatPoint](ctx, sql, slices.Concat(bargs, src.args, fargs, args)...)
	if err != nil {
		return nil, err
	}
	return r.fill(rows), nil
}

// The weighted errors of each family: 5xx responses for requests; for spans
// the error count, extrapolated like the duration.
const (
	requestErrors = `sum(status_5xx)`
	spanErrors    = `sum(errors * weighted_count / count)`
)
