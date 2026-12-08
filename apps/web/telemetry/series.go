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
// one query, keyed by fingerprint. Hours without events are zero.
func Sparklines(ctx context.Context, projectID int64, fingerprints []string, now time.Time) (map[string][]Point, error) {
	out := make(map[string][]Point, len(fingerprints))
	if len(fingerprints) == 0 {
		return out, nil
	}
	start := now.UTC().Truncate(time.Hour).Add(-23 * time.Hour)
	rows, err := db.Select[struct {
		Fingerprint string
		Bucket      time.Time
		N           int64
	}](ctx, `
		select fingerprint, time_bucket('1 hour', ts) as bucket, count(*) as n
		from events
		where project_id = ? and fingerprint in (?) and ts >= ?
		group by 1, 2`, projectID, db.In(fingerprints), start)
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
	Step     time.Duration
	Interval string
	Count    int
}{
	"24h": {time.Hour, "1 hour", 24},
	"30d": {24 * time.Hour, "1 day", 30},
}

// IssueSeries counts an issue's events per bucket over a chart period.
func IssueSeries(ctx context.Context, projectID int64, fingerprint, period string, now time.Time) ([]Point, error) {
	p, ok := ChartPeriods[period]
	if !ok {
		p = ChartPeriods["24h"]
	}
	start := now.UTC().Truncate(p.Step).Add(-time.Duration(p.Count-1) * p.Step)
	rows, err := db.Select[Point](ctx, `
		select time_bucket(?::interval, ts) as t, count(*) as n
		from events
		where project_id = ? and fingerprint = ? and ts >= ?
		group by 1`, p.Interval, projectID, fingerprint, start)
	if err != nil {
		return nil, err
	}
	series := buckets(start, p.Step, p.Count)
	for _, r := range rows {
		add(series, start, p.Step, r.T, r.N)
	}
	return series, nil
}

// AffectedUsers counts the distinct users of an issue's events since a time:
// a user is its id, or its email, or its IP address.
func AffectedUsers(ctx context.Context, projectID int64, fingerprint string, since time.Time) (int64, error) {
	return db.SelectOne[int64](ctx, `
		select count(distinct coalesce("user"->>'id', "user"->>'email', "user"->>'ip_address'))
		from events where project_id = ? and fingerprint = ? and ts >= ?`, projectID, fingerprint, since)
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
