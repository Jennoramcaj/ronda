package feature_test

import (
	"fmt"
	"net/url"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
	"app/telemetry"
	"app/tests"
)

func rangeQuery(from, to time.Time) string {
	return url.Values{"from": {from.UTC().Format(time.RFC3339)}, "to": {to.UTC().Format(time.RFC3339)}}.Encode()
}

func TestViewsShowTheRangeOfASelection(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	client.TravelTo(client.Now().AddDate(1, 0, 0).Truncate(time.Hour).Add(37*time.Minute + 30*time.Second))
	now := client.Now()
	for _, ago := range []time.Duration{3 * time.Hour, 150 * time.Minute, 10 * 24 * time.Hour, 20 * 24 * time.Hour} {
		storeTrace(t, client, p.ID, "queries", now.Add(-ago), "", "1")
	}
	as := client.ActingAs(&user)
	requests := func(query string) (telemetry.Stats, telemetry.Range, telemetry.PerformanceFilter) {
		t.Helper()
		page := as.Get("/orgs/acme/projects/shop/requests?" + query).AssertOK()
		return page.Prop[telemetry.Stats]("overview"), page.Prop[telemetry.Range]("range"), page.Prop[telemetry.PerformanceFilter]("filters")
	}

	// Two hours, on the per-minute aggregates.
	stats, rng, filters := requests("period=7d&" + rangeQuery(now.Add(-190*time.Minute), now.Add(-70*time.Minute)))
	if stats.Count != 2 || !rng.Custom || rng.Period != "7d" || rng.Step != 300 ||
		!rng.Start.Equal(now.Add(-190*time.Minute).Truncate(time.Minute)) || filters.From == "" {
		t.Errorf("two hours: %v requests, range %+v, filters %+v", stats.Count, rng, filters)
	}
	// Twenty days, on the daily and hourly aggregates.
	stats, rng, _ = requests(rangeQuery(now.Add(-25*24*time.Hour), now.Add(-5*24*time.Hour)))
	if stats.Count != 2 || !rng.Custom || rng.Step != 6*3600 || rng.Start.Hour() != 0 || rng.End.Hour() != 0 {
		t.Errorf("twenty days: %v requests, range %+v", stats.Count, rng)
	}
	// Not valid, or past the hourly aggregates' retention: the preset, without an error.
	if _, err := db.Exec(client.Context(), `update instance_settings set hour_days = 30`); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		"from=yesterday&to=today",
		"from=" + url.QueryEscape("2026-12-14T10:00:00Z' or 1=1 --") + "&to=" + now.Format(time.RFC3339),
		rangeQuery(now.Add(-time.Hour), now.Add(-time.Hour+time.Minute)),
		rangeQuery(now.Add(-40*24*time.Hour), now.Add(-35*24*time.Hour)),
		rangeQuery(now.Add(time.Hour), now.Add(3*time.Hour)),
	} {
		stats, rng, filters := requests(query)
		if rng.Custom || rng.Period != "24h" || filters.From != "" || filters.To != "" || stats.Count != 2 {
			t.Errorf("%s: %v requests, range %+v, filters %+v", query, stats.Count, rng, filters)
		}
	}
}

func TestTheIssuePageStaysInTheSelectedRange(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	now := client.Now()
	old := storeEvent(t, client, p.ID, "php/unhandled", now.Add(-3*24*time.Hour), "")
	recent := storeEvent(t, client, p.ID, "php/unhandled", now.Add(-time.Hour), "")
	if old.IssueID != recent.IssueID {
		t.Fatal("two issues")
	}
	url := fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", old.IssueID)
	as := client.ActingAs(&user)

	page := as.Get(url + "?chart=30d&" + rangeQuery(now.Add(-4*24*time.Hour), now.Add(-2*24*time.Hour))).AssertOK().
		AssertProp("event.event_id", old.EventID).
		AssertProp("neighbors.latest", old.EventID).AssertProp("neighbors.first", old.EventID).
		AssertProp("chartPeriod", "30d")
	if rng := page.Prop[telemetry.Range]("range"); !rng.Custom || rng.Period != "30d" {
		t.Errorf("range = %+v", rng)
	}
	deferred := page.LoadDeferredProps().AssertProp("affectedUsers", float64(0))
	var n int64
	for _, point := range deferred.Prop[[]telemetry.Point]("chart") {
		n += point.N
	}
	if n != 1 {
		t.Errorf("%d events in the chart, want the old one only", n)
	}

	as.Get(url).AssertOK().AssertProp("event.event_id", recent.EventID).AssertProp("range.custom", false)
}

func TestLogsAndUsageTakeASelection(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	now := client.Now()
	storeFixtureLogs(t, client, p.ID, "unhandled-exception-log", now.Add(-3*time.Hour))
	as := client.ActingAs(&user)

	logs := as.Get("/orgs/acme/projects/shop/logs?" + rangeQuery(now.Add(-4*time.Hour), now.Add(-2*time.Hour))).AssertOK()
	if rng := logs.Prop[telemetry.Range]("range"); !rng.Custom || rng.Period != "1h" {
		t.Errorf("logs range = %+v", rng)
	}
	if n := len(logs.Prop[[]any]("logs")); n == 0 {
		t.Error("no logs in the selected range")
	}
	if n := len(as.Get("/orgs/acme/projects/shop/logs").AssertOK().Prop[[]any]("logs")); n != 0 {
		t.Errorf("%d logs in the last hour, want none", n)
	}

	usage := as.Get("/orgs/acme/projects/shop/settings/usage?" + rangeQuery(now.Add(-10*time.Hour), now.Add(-2*time.Hour))).AssertOK()
	if rng := usage.Prop[telemetry.Range]("range"); !rng.Custom || rng.Step < 3600 {
		t.Errorf("usage range = %+v", rng)
	}
	if rng := as.Get("/orgs/acme/projects/shop/settings/usage?" + rangeQuery(now.Add(-40*24*time.Hour), now.Add(-31*24*time.Hour))).
		AssertOK().Prop[telemetry.Range]("range"); rng.Custom {
		t.Errorf("usage past client_outcomes' 30 days: %+v", rng)
	}
}
