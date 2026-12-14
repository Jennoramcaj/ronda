package telemetry

import (
	"context"
	"time"

	"go.laravel.com/db"
)

// UsagePeriods are the periods of a project's usage page, with their buckets.
var UsagePeriods = map[string]struct{ Period, Bucket time.Duration }{
	"24h": {24 * time.Hour, time.Hour},
	"7d":  {7 * 24 * time.Hour, 24 * time.Hour},
	"30d": {30 * 24 * time.Hour, 24 * time.Hour},
}

// UsageRetention is how long client_outcomes keeps its rows, and so how far
// back the usage page goes.
const UsageRetention = 30 * 24 * time.Hour

// UsageRange is a usage period ending now, starting at a bucket boundary.
func UsageRange(period string, now time.Time) Range {
	p, ok := UsagePeriods[period]
	if !ok {
		period, p = "24h", UsagePeriods["24h"]
	}
	now = now.UTC()
	return SeriesRange(period, now.Truncate(p.Bucket).Add(p.Bucket-p.Period), now, p.Bucket)
}

// Usage categories, named as client_outcomes names them.
const (
	UsageErrors       = "error"
	UsageTransactions = "transaction"
	UsageSpans        = "span"
	UsageLogs         = "log_item"
	UsageCheckIns     = "monitor"
)

// accepted is what a project stored, per category and hour, over a range:
// from the hourly aggregates where there are some, from the per-minute log
// counts, and from the check-ins themselves, a small table.
func accepted(projectID int64, r Range) (string, []any) {
	var args []any
	for range 5 {
		args = append(args, projectID, r.Start, r.End)
	}
	return `
	select 'error' as category, bucket, sum(count) as n from aggregates.issue_counts_1h
		where project_id = ? and bucket >= ? and bucket < ? group by 2
	union all
	select 'transaction', bucket, sum(count) from aggregates.transaction_stats_1h
		where project_id = ? and bucket >= ? and bucket < ? group by 2
	union all
	select 'span', bucket, sum(count) from aggregates.span_stats_1h
		where project_id = ? and bucket >= ? and bucket < ? group by 2
	union all
	select 'log_item', time_bucket('1 hour', bucket), sum(count) from aggregates.log_counts_1m
		where project_id = ? and bucket >= ? and bucket < ? group by 2
	union all
	select 'monitor', time_bucket('1 hour', ts), count(*) from check_ins
		where project_id = ? and ts >= ? and ts < ? group by 2`, args
}

// UsageCategory is a category's accepted and dropped items over a period.
type UsageCategory struct {
	Category string `json:"category"`
	Accepted int64  `json:"accepted"`
	Dropped  int64  `json:"dropped"`
}

// UsageDrop is what a source dropped for a reason, in a category.
type UsageDrop struct {
	Source   string `json:"source"` // sdk or server
	Category string `json:"category"`
	Reason   string `json:"reason"`
	Quantity int64  `json:"quantity"`
}

// UsagePoint is a chart bucket: items accepted and dropped, all categories.
type UsagePoint struct {
	T        time.Time `json:"t"`
	Accepted int64     `json:"accepted"`
	Dropped  int64     `json:"dropped"`
}

// Usage is a project's usage page over a range.
type Usage struct {
	Categories []UsageCategory `json:"categories"`
	Drops      []UsageDrop     `json:"drops"`
	Series     []UsagePoint    `json:"series"`
}

// ProjectUsage counts what a project's SDKs sent over a range: the items
// stored, per category, and the ones dropped, per source and reason.
// Categories outside the five stored ones (sessions, attachments, …) appear
// only among the drops.
func ProjectUsage(ctx context.Context, projectID int64, r Range) (Usage, error) {
	acc, accArgs := accepted(projectID, r)
	within := []any{projectID, r.Start, r.End}
	u := Usage{}
	var err error
	u.Categories, err = db.Select[UsageCategory](ctx, `
		with a as (select category, sum(n)::bigint as n from (`+acc+`) x group by 1),
		d as (select category, sum(quantity)::bigint as n from client_outcomes
			where project_id = ? and bucket >= ? and bucket < ? group by 1)
		select c.category, coalesce(a.n, 0) as accepted, coalesce(d.n, 0) as dropped
		from unnest(array['error', 'transaction', 'span', 'log_item', 'monitor']) with ordinality as c(category, i)
		left join a using (category) left join d using (category)
		order by c.i`, append(accArgs, within...)...)
	if err != nil {
		return u, err
	}
	u.Drops, err = db.Select[UsageDrop](ctx, `
		select source, category, reason, sum(quantity)::bigint as quantity from client_outcomes
		where project_id = ? and bucket >= ? and bucket < ?
		group by 1, 2, 3 order by 4 desc, 1, 2, 3 limit 100`, within...)
	if err != nil {
		return u, err
	}
	bucket, bargs := r.bucketOf("bucket")
	rows, err := db.Select[UsagePoint](ctx, `
		select t, sum(a)::bigint as accepted, sum(d)::bigint as dropped from (
			select `+bucket+` as t, n as a, 0 as d from (`+acc+`) x
			union all
			select `+bucket+`, 0, quantity from client_outcomes
				where project_id = ? and bucket >= ? and bucket < ?
		) s group by 1`, append(append(append(bargs, accArgs...), bargs...), within...)...)
	if err != nil {
		return u, err
	}
	u.Series = fillBuckets(r, rows, func(p *UsagePoint) *time.Time { return &p.T })
	return u, nil
}

// RecentServerDrops are ingest's drops that need the user, rate_limited and
// too_old, of a project in the 24 hours before now.
func RecentServerDrops(ctx context.Context, projectID int64, now time.Time) ([]UsageDrop, error) {
	return db.Select[UsageDrop](ctx, `
		select source, category, reason, sum(quantity)::bigint as quantity from client_outcomes
		where project_id = ? and bucket >= ? and source = 'server' and reason in ('rate_limited', 'too_old')
		group by 1, 2, 3 order by 3, 4 desc`, projectID, now.Add(-24*time.Hour))
}
