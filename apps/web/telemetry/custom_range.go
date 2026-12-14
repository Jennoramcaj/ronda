package telemetry

import (
	"time"
)

// RangeLimits bound a custom range by the data a view shows: Oldest is the
// retention of that data, Minutes the retention of the per-minute aggregates
// it can read (0 when it never reads them: the hourly ones, at least).
type RangeLimits struct {
	Oldest  time.Duration
	Minutes time.Duration
}

const (
	// MinCustomRange is the shortest range a selection may ask for.
	MinCustomRange = 5 * time.Minute
	// maxAhead is how far past now a range may end, for a selection that
	// reaches the right edge of a chart: its last bucket ends after now.
	maxAhead = time.Hour
)

// customBuckets are the chart buckets of a custom range, by its length: the
// presets' buckets, and days beyond 30 days.
var customBuckets = []struct{ upTo, bucket time.Duration }{
	{time.Hour, time.Minute},
	{6 * time.Hour, 5 * time.Minute},
	{24 * time.Hour, 15 * time.Minute},
	{7 * 24 * time.Hour, time.Hour},
	{30 * 24 * time.Hour, 6 * time.Hour},
}

// CustomRange is the range from from to to (RFC 3339), for the views that
// let a selection choose one (docs/architecture.md, "Interfaccia"). It is
// false, and the view keeps its preset, when either is missing or not a
// time, when the range is shorter than MinCustomRange, ends more than an
// hour after now, or starts before lim.Oldest. A range ending after now
// ends now. Its edges round outwards like the presets' do, so its totals
// read whole buckets: to the minute up to 6 hours, to the hour up to a day,
// to the day beyond; a range starting before the per-minute aggregates'
// retention rounds to the hour at least and reads the hourly ones. period is
// the preset "Reset" goes back to.
func CustomRange(period, from, to string, now time.Time, lim RangeLimits) (Range, bool) {
	start, err1 := time.Parse(time.RFC3339, from)
	end, err2 := time.Parse(time.RFC3339, to)
	now = now.UTC()
	if err1 != nil || err2 != nil || end.Sub(start) < MinCustomRange || end.After(now.Add(maxAhead)) ||
		start.Before(now.Add(-lim.Oldest)) || !start.Before(now) {
		return Range{}, false
	}
	start, end = start.UTC(), earliest(end.UTC(), now)
	noMinutes := start.Before(now.Add(-lim.Minutes))
	span := end.Sub(start)
	unit := time.Minute
	switch {
	case span > hourLimit:
		unit = 24 * time.Hour
	case span > minuteLimit || noMinutes:
		unit = time.Hour
	}
	start = start.Truncate(unit)
	if e := end.Truncate(unit); e.Before(end) {
		end = e.Add(unit)
	}
	end = earliest(end, now)
	span = end.Sub(start)
	bucket := 24 * time.Hour
	for _, b := range customBuckets {
		if span <= b.upTo {
			bucket = b.bucket
			break
		}
	}
	if noMinutes {
		bucket = max(bucket, time.Hour)
	}
	r := SeriesRange(period, start, end, bucket)
	r.Custom, r.noMinutes = true, noMinutes
	return r, true
}

// MaxRawRange is the longest stretch the reads of raw rows cover (a route's
// transactions and issues, a user's requests, an issue's users): the 30 days
// of the longest preset. A longer range reads its last 30 days there, its
// totals still from the aggregates (docs/security-review.md, 4D).
const MaxRawRange = 30 * 24 * time.Hour

// raw is the range the reads of raw rows cover: at most its last MaxRawRange.
func (r Range) raw() Range {
	if r.End.Sub(r.Start) > MaxRawRange {
		r.Start = r.End.Add(-MaxRawRange)
	}
	return r
}

func earliest(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
