package feature_test

import (
	"slices"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/pagination"

	"app/telemetry"
	"app/tests"
)

func titles(rows []telemetry.IssueRow) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Title)
	}
	return out
}

const (
	unhandledTitle = "RuntimeException: Sandbox unhandled exception"
	capturedTitle  = "LogicException: Sandbox captured exception"
	messageTitle   = "Sandbox message"
	vueTitle       = "Error: Sandbox error in component setup"
)

func TestIssueListQueries(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	other := project(t, client, &org, "Other")
	now := client.Now()

	storeEvent(t, client, p.ID, "php/unhandled", now.Add(-time.Hour), "production")
	storeEvent(t, client, p.ID, "php/unhandled", now.Add(-90*time.Minute), "production")
	captured := storeEvent(t, client, p.ID, "php/captured", now.Add(-72*time.Hour), "staging")
	storeEvent(t, client, p.ID, "php/message", now.Add(-2*time.Hour), "production")
	storeEvent(t, client, p.ID, "vue/component", now.Add(-20*24*time.Hour), "")
	storeEvent(t, client, other.ID, "php/fingerprint", now, "production")
	if _, err := db.Exec(ctx, `update issues set status = 'resolved' where id = ?`, captured.IssueID); err != nil {
		t.Fatal(err)
	}

	list := func(f telemetry.IssueFilter, page pagination.Page) *pagination.CursorPaginator[telemetry.IssueRow] {
		t.Helper()
		if page.Size == 0 {
			page.Size = 25
		}
		rows, err := telemetry.Issues(ctx, p.ID, f, now, page)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	expect := func(name string, f telemetry.IssueFilter, want ...string) {
		t.Helper()
		if got := titles(list(f, pagination.Page{}).Items()); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}

	expect("default", telemetry.IssueFilter{}, unhandledTitle, messageTitle, vueTitle)
	expect("outside the whitelists", telemetry.IssueFilter{Status: "deleted", Sort: "title; drop table issues", Period: "1y"}, unhandledTitle, messageTitle, vueTitle)
	expect("resolved", telemetry.IssueFilter{Status: "resolved"}, capturedTitle)
	expect("all", telemetry.IssueFilter{Status: "all"}, unhandledTitle, messageTitle, capturedTitle, vueTitle)
	expect("24h", telemetry.IssueFilter{Period: "24h"}, unhandledTitle, messageTitle)
	expect("production", telemetry.IssueFilter{Environment: "production"}, unhandledTitle, messageTitle)
	expect("no environment", telemetry.IssueFilter{Environment: telemetry.NoEnvironment}, vueTitle)
	// Ties go to the newest id.
	expect("by times seen", telemetry.IssueFilter{Sort: "times_seen", Status: "all"}, unhandledTitle, vueTitle, messageTitle, capturedTitle)
	expect("by first seen", telemetry.IssueFilter{Sort: "first_seen"}, unhandledTitle, messageTitle, vueTitle)
	expect("search", telemetry.IssueFilter{Query: "  sandbox ERROR "}, vueTitle)

	// % and _ match only themselves.
	if _, err := db.Exec(ctx, `update issues set title = 'Disk 100%_full' where title = ?`, messageTitle); err != nil {
		t.Fatal(err)
	}
	expect("percent and underscore", telemetry.IssueFilter{Query: "%_"}, "Disk 100%_full")
	expect("underscore", telemetry.IssueFilter{Query: "0_f"})
	expect("backslash", telemetry.IssueFilter{Query: `\%`})
	expect("backslash in PHP culprits", telemetry.IssueFilter{Query: `Illuminate\Routing`, Status: "all"}, unhandledTitle, capturedTitle)

	// Keyset pages, forward and back.
	first := list(telemetry.IssueFilter{Status: "all"}, pagination.Page{Size: 3})
	if got := titles(first.Items()); !slices.Equal(got, []string{unhandledTitle, "Disk 100%_full", capturedTitle}) || first.NextCursor().IsZero() || !first.PreviousCursor().IsZero() {
		t.Fatalf("first page: %q", got)
	}
	second := list(telemetry.IssueFilter{Status: "all"}, pagination.Page{Size: 3, Cursor: first.NextCursor()})
	if got := titles(second.Items()); !slices.Equal(got, []string{vueTitle}) || !second.NextCursor().IsZero() || second.PreviousCursor().IsZero() {
		t.Fatalf("second page: %q", got)
	}
	back := list(telemetry.IssueFilter{Status: "all"}, pagination.Page{Size: 3, Cursor: second.PreviousCursor()})
	if got := titles(back.Items()); !slices.Equal(got, titles(first.Items())) || !back.PreviousCursor().IsZero() {
		t.Fatalf("back to the first page: %q", got)
	}
	// A cursor of another sort, or with values of the wrong type, starts over.
	wrong := pagination.Cursor{Values: map[string]any{"last_seen": "yesterday", "id": int64(1)}}
	if got := titles(list(telemetry.IssueFilter{Status: "all"}, pagination.Page{Size: 3, Cursor: wrong}).Items()); !slices.Equal(got, titles(first.Items())) {
		t.Errorf("bad cursor: %q", got)
	}
}

func TestIssueSeriesAndEvents(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	other := project(t, client, &org, "Other")
	now := client.Now()

	a := storeEvent(t, client, p.ID, "php/user", now.Add(-26*time.Hour), "production")
	b := storeEvent(t, client, p.ID, "php/user", now.Add(-2*time.Hour), "production")
	c := storeEvent(t, client, p.ID, "php/user", now.Add(-2*time.Hour), "staging")
	// At the start of the hour, so it is in the sparkline's last bucket whatever the time.
	d := storeEvent(t, client, p.ID, "php/unhandled", now.Truncate(time.Hour), "")
	storeEvent(t, client, other.ID, "php/user", now.Add(-time.Hour), "")

	sparks, err := telemetry.Sparklines(ctx, p.ID, []string{a.Fingerprint, d.Fingerprint}, now)
	if err != nil {
		t.Fatal(err)
	}
	sum := func(points []telemetry.Point) (n int64) {
		for _, p := range points {
			n += p.N
		}
		return n
	}
	if s := sparks[a.Fingerprint]; len(s) != 24 || sum(s) != 2 || s[23].N+s[22].N+s[21].N != 2 {
		t.Errorf("sparkline: %+v", s)
	}
	if s := sparks[d.Fingerprint]; sum(s) != 1 || s[23].N != 1 {
		t.Errorf("sparkline of the newest issue: %+v", s)
	}

	month, err := telemetry.IssueSeries(ctx, p.ID, []string{a.Fingerprint}, telemetry.IssueRange("30d", now))
	if err != nil {
		t.Fatal(err)
	}
	if len(month) != 30 || sum(month) != 3 {
		t.Errorf("30 days: %d buckets, %d events", len(month), sum(month))
	}
	users, err := telemetry.AffectedUsers(ctx, p.ID, []string{a.Fingerprint}, telemetry.IssueRange("30d", now))
	if err != nil || users != 1 {
		t.Errorf("affected users: %d, %v", users, err)
	}

	latest, err := telemetry.LatestEvent(ctx, p.ID, []string{a.Fingerprint}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// b and c share a timestamp: the event id breaks the tie.
	newer, older := b.EventID, c.EventID
	if newer < older {
		newer, older = older, newer
	}
	if latest.EventID != newer {
		t.Errorf("latest: %s, want %s", latest.EventID, newer)
	}
	n, err := telemetry.EventNeighbors(ctx, p.ID, []string{a.Fingerprint}, latest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n != (telemetry.Neighbors{First: a.EventID, Previous: older, Next: "", Latest: newer}) {
		t.Errorf("neighbors: %+v", n)
	}
	if _, err := telemetry.FindEvent(ctx, p.ID, []string{a.Fingerprint}, d.EventID); !db.IsNotFound(err) {
		t.Errorf("another issue's event: %v, want not found", err)
	}
	envs, err := telemetry.IssueEnvironments(ctx, p.ID, a.IssueID)
	if err != nil || len(envs) != 2 || envs[0].Environment != "production" || envs[0].TimesSeen != 2 {
		t.Errorf("environments: %+v, %v", envs, err)
	}
	if envs, _ := telemetry.IssueEnvironments(ctx, other.ID, a.IssueID); len(envs) != 0 {
		t.Errorf("environments through another project: %+v", envs)
	}
	stats, err := telemetry.ProjectsStats(ctx, []int64{p.ID, other.ID}, now)
	if err != nil || len(stats) != 2 || stats[0].Unresolved != 2 || stats[0].Events24h != 3 || stats[1].Events24h != 1 {
		t.Errorf("stats: %+v, %v", stats, err)
	}
}
