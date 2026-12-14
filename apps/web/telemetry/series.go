package telemetry

import (
	"context"
	"time"

	"go.laravel.com/db"
)

// Point is the number of events in the bucket starting at T.
type Point struct {
	T time.Time `json:"t"`
	N int64     `json:"n"`
}

// Sparklines counts each issue's events per hour over the last 24 hours, in
// one query, keyed by fingerprint, from the issue_counts aggregates. Hours
// without events are zero.
func Sparklines(ctx context.Context, projectID int64, fingerprints []string, now time.Time) (map[string][]Point, error) {
	out := make(map[string][]Point, len(fingerprints))
	if len(fingerprints) == 0 {
		return out, nil
	}
	start := now.UTC().Truncate(time.Hour).Add(-23 * time.Hour)
	r := SeriesRange("24h", start, now, time.Hour)
	filter, args := r.within("bucket", projectID, "")
	bucket, bargs := r.bucketOf("bucket")
	rows, err := db.Select[struct {
		Fingerprint string
		Bucket      time.Time
		N           int64
	}](ctx, `
		select fingerprint, `+bucket+` as bucket, sum(count)::bigint as n
		from `+r.series("issue_counts")+`
		where`+filter+` and fingerprint in (?)
		group by 1, 2`, append(append(bargs, args...), db.In(fingerprints))...)
	if err != nil {
		return nil, err
	}
	for _, f := range fingerprints {
		out[f] = buckets(start, time.Hour, 24)
	}
	for _, r := range rows {
		if series, ok := out[r.Fingerprint]; ok {
			add(series, start, time.Hour, r.Bucket, r.N)
		}
	}
	return out, nil
}

// ChartPeriods are the periods of an issue's chart: 24 hourly or 30 daily buckets.
var ChartPeriods = map[string]struct {
	Step  time.Duration
	Count int
}{
	"24h": {time.Hour, 24},
	"30d": {24 * time.Hour, 30},
}

// IssueRange is the range of an issue's chart period ending now: 24 hourly
// or 30 daily buckets, the last one partial. An unknown period is 24h.
func IssueRange(period string, now time.Time) Range {
	p, ok := ChartPeriods[period]
	if !ok {
		period, p = "24h", ChartPeriods["24h"]
	}
	start := now.UTC().Truncate(p.Step).Add(-time.Duration(p.Count-1) * p.Step)
	return SeriesRange(period, start, now, p.Step)
}

// IssueSeries counts an issue's events per bucket over a range, from the
// issue_counts aggregates.
func IssueSeries(ctx context.Context, projectID int64, fingerprints []string, r Range) ([]Point, error) {
	filter, args := r.within("bucket", projectID, "")
	bucket, bargs := r.bucketOf("bucket")
	rows, err := db.Select[Point](ctx, `
		select `+bucket+` as t, sum(count)::bigint as n
		from `+r.series("issue_counts")+`
		where`+filter+` and fingerprint in (?)
		group by 1`, append(append(bargs, args...), db.In(fingerprints))...)
	if err != nil {
		return nil, err
	}
	series := buckets(r.Start, r.Bucket(), r.Buckets())
	for _, p := range rows {
		add(series, r.Start, r.Bucket(), p.T, p.N)
	}
	return series, nil
}

// AffectedUsers counts the distinct users of an issue's events in a range, at
// most its last MaxRawRange: a user is its id, or its email, or its IP address.
func AffectedUsers(ctx context.Context, projectID int64, fingerprints []string, r Range) (int64, error) {
	r = r.raw()
	return db.SelectOne[int64](ctx, `
		select count(distinct coalesce("user"->>'id', "user"->>'email', "user"->>'ip_address'))
		from events where project_id = ? and fingerprint in (?) and ts >= ? and ts < ?`,
		projectID, db.In(fingerprints), r.Start, r.End)
}

// IssueUser is how many distinct users an issue's events had since a time.
type IssueUser struct {
	IssueID int64 `db:"issue_id"`
	Users   int64 `db:"users"`
}

// IssuesUsers counts the distinct users of the events of a page of issues
// since a time, in one query: fingerprints are the issues' own and merged
// ones, and each event counts for the issue it belongs to now.
func IssuesUsers(ctx context.Context, projectID int64, fingerprints []string, since time.Time) (map[int64]int64, error) {
	rows, err := db.Select[IssueUser](ctx, `
		select `+issueOfEvent+` as issue_id,
			count(distinct coalesce(e."user"->>'id', e."user"->>'email', e."user"->>'ip_address')) as users
		from events e`+eventIssue+`
		where e.project_id = ? and e.fingerprint in (?) and e.ts >= ?
		group by 1`, projectID, db.In(fingerprints), since)
	out := map[int64]int64{}
	for _, r := range rows {
		out[r.IssueID] = r.Users
	}
	return out, err
}

func buckets(start time.Time, step time.Duration, n int) []Point {
	out := make([]Point, n)
	for i := range out {
		out[i].T = start.Add(time.Duration(i) * step)
	}
	return out
}

func add(series []Point, start time.Time, step time.Duration, at time.Time, n int64) {
	if i := int(at.Sub(start) / step); i >= 0 && i < len(series) {
		series[i].N += n
	}
}
