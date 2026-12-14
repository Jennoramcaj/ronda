package telemetry

import (
	"testing"
	"time"
)

func TestCustomRange(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 42, 30, 0, time.UTC)
	days := func(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }
	lim := RangeLimits{Oldest: days(395), Minutes: days(30)}
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	for _, tt := range []struct {
		name           string
		from, to       string
		lim            RangeLimits
		ok             bool
		start, end     time.Time
		step           time.Duration
		totals, series string
	}{
		{name: "two hours on per-minute data", from: "2026-12-14T10:10:20Z", to: "2026-12-14T12:09:10Z", lim: lim, ok: true,
			start: time.Date(2026, 12, 14, 10, 10, 0, 0, time.UTC), end: time.Date(2026, 12, 14, 12, 10, 0, 0, time.UTC),
			step: 5 * time.Minute, totals: "aggregates.span_stats_1m", series: "aggregates.span_stats_1m"},
		{name: "twenty days on daily and hourly", from: "2026-11-20T09:30:00Z", to: "2026-12-10T18:00:00Z", lim: lim, ok: true,
			start: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), end: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC),
			step: 6 * time.Hour, totals: "aggregates.span_stats_1d", series: "aggregates.span_stats_1h"},
		{name: "ten hours by the hour", from: "2026-12-13T08:20:00+01:00", to: "2026-12-13T17:50:00+01:00", lim: lim, ok: true,
			start: time.Date(2026, 12, 13, 7, 0, 0, 0, time.UTC), end: time.Date(2026, 12, 13, 17, 0, 0, 0, time.UTC),
			step: 15 * time.Minute, totals: "aggregates.span_stats_1h", series: "aggregates.span_stats_1m"},
		{name: "two hours older than the per-minute aggregates", from: at(-days(40)), to: at(-days(40) + 2*time.Hour), lim: lim, ok: true,
			start: now.Add(-days(40)).Truncate(time.Hour), end: now.Add(-days(40) + 2*time.Hour).Truncate(time.Hour).Add(time.Hour),
			step: time.Hour, totals: "aggregates.span_stats_1h", series: "aggregates.span_stats_1h"},
		{name: "up to the right edge of a chart: ends now", from: at(-30 * time.Minute), to: at(10 * time.Minute), lim: lim, ok: true,
			start: now.Add(-30 * time.Minute).Truncate(time.Minute), end: now,
			step: time.Minute, totals: "aggregates.span_stats_1m", series: "aggregates.span_stats_1m"},
		{name: "shorter than five minutes", from: at(-time.Hour), to: at(-time.Hour + 4*time.Minute), lim: lim},
		{name: "backwards", from: at(-time.Hour), to: at(-2 * time.Hour), lim: lim},
		{name: "in the future", from: at(2 * time.Hour), to: at(3 * time.Hour), lim: lim},
		{name: "ends hours from now", from: at(-time.Hour), to: at(2 * time.Hour), lim: lim},
		{name: "older than the data", from: at(-days(31)), to: at(-days(30)), lim: RangeLimits{Oldest: days(30), Minutes: days(30)}},
		{name: "not a time", from: "yesterday", to: at(0), lim: lim},
		{name: "SQL", from: "2026-12-14T10:00:00Z' or 1=1 --", to: at(0), lim: lim},
		{name: "missing", from: "", to: "", lim: lim},
	} {
		r, ok := CustomRange("24h", tt.from, tt.to, now, tt.lim)
		if ok != tt.ok {
			t.Errorf("%s: ok = %v", tt.name, ok)
			continue
		}
		if !ok {
			continue
		}
		if !r.Start.Equal(tt.start) || !r.End.Equal(tt.end) || r.Bucket() != tt.step || !r.Custom || r.Period != "24h" {
			t.Errorf("%s: %v – %v step %v, want %v – %v step %v", tt.name, r.Start, r.End, r.Bucket(), tt.start, tt.end, tt.step)
		}
		if got := r.totals("span_stats"); got != tt.totals {
			t.Errorf("%s: totals from %s, want %s", tt.name, got, tt.totals)
		}
		if got := r.series("span_stats"); got != tt.series {
			t.Errorf("%s: series from %s, want %s", tt.name, got, tt.series)
		}
		// The bounds reach the SQL as parameters.
		_, args := r.within("bucket", 1, "")
		if len(args) != 3 || args[1] != r.Start || args[2] != r.End {
			t.Errorf("%s: within args = %v", tt.name, args)
		}
	}
}

func TestRawReadsCoverAtMostThirtyDays(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	long, ok := CustomRange("24h", now.Add(-80*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339), now,
		RangeLimits{Oldest: 395 * 24 * time.Hour, Minutes: 30 * 24 * time.Hour})
	if !ok {
		t.Fatal("80 days refused")
	}
	if raw := long.raw(); !raw.End.Equal(long.End) || raw.End.Sub(raw.Start) != MaxRawRange {
		t.Errorf("raw = %v – %v", raw.Start, raw.End)
	}
	short := NewRange("24h", now)
	if short.raw() != short {
		t.Error("a short range changed")
	}
	if src := long.requests(1, "42"); src.args[1] != long.raw().Start {
		t.Errorf("a user's requests start at %v", src.args[1])
	}
}
