package feature_test

import (
	"context"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
	"app/telemetry"
	"app/tests"
)

func TestUsagePage(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	other := project(t, client, &org, "Other")
	now := client.Now()
	ctx := client.Context()

	storeEvent(t, client, p.ID, "php/unhandled", now.Add(-2*time.Hour), "production")
	storeTrace(t, client, p.ID, "n-plus-one", now.Add(-3*time.Hour), "production", "1")
	storeFixtureLogs(t, client, p.ID, "unhandled-exception-log", now.Add(-time.Hour))
	monitor := newMonitor(t, client, p.ID, monitorSpec{slug: "nightly", created: now})
	storeCheckIns(t, client, p.ID, monitor, now.Add(-time.Hour), "scheduler-check_in-in_progress", "scheduler-check_in-ok")
	outcome := func(project int64, ago time.Duration, source, category, reason string, n int) {
		t.Helper()
		if _, err := db.Exec(ctx, `insert into client_outcomes (bucket, project_id, source, category, reason, quantity) values (?, ?, ?, ?, ?, ?)`,
			now.Add(-ago).Truncate(time.Minute), project, source, category, reason, n); err != nil {
			t.Fatal(err)
		}
	}
	outcome(p.ID, time.Hour, "server", "transaction", "rate_limited", 40)
	outcome(p.ID, 2*time.Hour, "server", "log_item", "too_old", 7)
	outcome(p.ID, 3*time.Hour, "sdk", "transaction", "rate_limited", 5) // the SDK's own words: no warning
	outcome(p.ID, 30*time.Hour, "server", "error", "too_old", 3)        // in the 7 days, not the last 24 hours
	outcome(p.ID, time.Hour, "server", "error", "unsupported_item", 2)
	outcome(other.ID, time.Hour, "server", "error", "rate_limited", 1000)

	page := client.ActingAs(&user).Get("/orgs/acme/projects/shop/settings/usage?period=7d").AssertOK()
	usage := page.Prop[telemetry.Usage]("usage")
	got := map[string][2]int64{}
	for _, c := range usage.Categories {
		got[c.Category] = [2]int64{c.Accepted, c.Dropped}
	}
	spans := int64(len(storeTraceSpans(t, client, p.ID)))
	want := map[string][2]int64{
		"error": {1, 5}, "transaction": {1, 45}, "span": {spans, 0}, "log_item": {int64(countRows(t, client, "logs")), 7}, "monitor": {2, 0},
	}
	for c, w := range want {
		if got[c] != w {
			t.Errorf("%s: stored, dropped %v, want %v", c, got[c], w)
		}
	}
	var sdk, server int64
	for _, d := range usage.Drops {
		if d.Source == "sdk" {
			sdk += d.Quantity
		} else {
			server += d.Quantity
		}
	}
	if sdk != 5 || server != 52 {
		t.Errorf("dropped by the SDKs %d, by ingest %d; want 5 and 52", sdk, server)
	}
	var stored, dropped int64
	for _, s := range usage.Series {
		stored, dropped = stored+s.Accepted, dropped+s.Dropped
	}
	if dropped != 57 || stored == 0 {
		t.Errorf("chart: %d stored, %d dropped", stored, dropped)
	}

	warnings := page.Prop[[]telemetry.UsageDrop]("warnings")
	if len(warnings) != 2 || warnings[0].Reason != "rate_limited" || warnings[1].Reason != "too_old" || warnings[1].Quantity != 7 {
		t.Errorf("warnings: %+v, want ingest's rate_limited and too_old of the last 24 hours", warnings)
	}
	if got := client.ActingAs(&user).Get("/orgs/acme/projects/other/settings/usage").AssertOK().Prop[[]telemetry.UsageDrop]("warnings"); len(got) != 1 || got[0].Quantity != 1000 {
		t.Errorf("the other project's warnings: %+v", got)
	}
}

func storeTraceSpans(t *testing.T, client interface{ Context() context.Context }, projectID int64) []int64 {
	t.Helper()
	ids, err := db.Select[int64](client.Context(), `select span_id from spans where project_id = ?`, projectID)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func countRows(t *testing.T, client interface{ Context() context.Context }, table string) int {
	t.Helper()
	n, err := db.SelectOne[int](client.Context(), `select count(*) from `+table)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
