package telemetry

import (
	"testing"
	"time"
)

func TestRangeSources(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 37, 30, 0, time.UTC)
	for _, c := range []struct {
		period, totals, series string
		start                  time.Time
		buckets                int
	}{
		{"1h", "_1m", "_1m", time.Date(2026, 12, 9, 9, 38, 0, 0, time.UTC), 60},
		{"6h", "_1m", "_1m", time.Date(2026, 12, 9, 4, 40, 0, 0, time.UTC), 72},
		{"24h", "_1h", "_1m", time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC), 95},
		{"7d", "_1h", "_1h", time.Date(2026, 12, 2, 11, 0, 0, 0, time.UTC), 168},
		{"30d", "_1h", "_1h", time.Date(2026, 11, 9, 11, 0, 0, 0, time.UTC), 120},
		{"nonsense", "_1h", "_1m", time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC), 95},
	} {
		r := NewRange(c.period, now)
		if got := r.totals("span_stats"); got != "aggregates.span_stats"+c.totals {
			t.Errorf("%s totals from %s", c.period, got)
		}
		if got := r.series("span_stats"); got != "aggregates.span_stats"+c.series {
			t.Errorf("%s charts from %s", c.period, got)
		}
		if !r.Start.Equal(c.start) || r.Buckets() != c.buckets || !r.End.Equal(now) {
			t.Errorf("%s: %v to %v in %d buckets, want from %v in %d", c.period, r.Start, r.End, r.Buckets(), c.start, c.buckets)
		}
		if r.index(now) != r.Buckets()-1 || r.index(r.Start) != 0 || r.index(r.Start.Add(-time.Second)) != -1 {
			t.Errorf("%s: now in bucket %d of %d", c.period, r.index(now), r.Buckets())
		}
	}
}
