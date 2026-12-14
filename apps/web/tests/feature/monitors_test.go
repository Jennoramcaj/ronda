package feature_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"

	"app/actions"
	"app/mails"
	"app/models"
	"app/tests"
)

// monitorSpec is a monitor as ingest would have left it.
type monitorSpec struct {
	slug, environment             string
	scheduleType, value, unit, tz string
	margin, maxRuntime            int
	created                       time.Time
}

func newMonitor(t *testing.T, client *laraveltest.Client, projectID int64, s monitorSpec) int64 {
	t.Helper()
	nullable := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	id, err := db.SelectOne[int64](client.Context(), `
		insert into monitors (project_id, environment, slug, schedule_type, schedule_value, schedule_unit, timezone,
			checkin_margin, max_runtime, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, clock_timestamp()) returning id`,
		projectID, s.environment, s.slug, nullable(s.scheduleType), nullable(s.value), nullable(s.unit), cmpOr(s.tz, "UTC"),
		max(s.margin, 1), cmpOr(s.maxRuntime, 30), s.created)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func cmpOr[T comparable](v, fallback T) T {
	var zero T
	if v == zero {
		return fallback
	}
	return v
}

// checkInAt records a check-in on a monitor as ingest does: last check-in,
// and updated_at at the database's clock.
func checkInAt(t *testing.T, client *laraveltest.Client, id int64, status string, at time.Time) {
	t.Helper()
	if _, err := db.Exec(client.Context(), `update monitors set last_checkin_at = ?, last_status = ?, updated_at = clock_timestamp() where id = ?`,
		at, status, id); err != nil {
		t.Fatal(err)
	}
}

func evaluate(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	if _, err := actions.EvaluateMonitors(client.Context(), actions.MonitorBatch); err != nil {
		t.Fatal(err)
	}
}

func monitorState(t *testing.T, client *laraveltest.Client, id int64) string {
	t.Helper()
	state, err := db.SelectOne[string](client.Context(), `select state from monitors where id = ?`, id)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func monitorActivities(t *testing.T, client *laraveltest.Client) string {
	t.Helper()
	kinds, err := db.Select[string](client.Context(), `select kind || ':' || previous_state || '>' || state from monitor_activity order by id`)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(kinds, " ")
}

func at(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

// Every minute, margin 1: no check-in for two minutes is one missed run, one
// alert however long it lasts; a check-in recovers it.
func TestMonitorMissedOnceThenRecovered(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	start := at(t, "2026-12-10T10:00:30Z")
	client.TravelTo(start)
	id := newMonitor(t, client, p.ID, monitorSpec{slug: "heartbeat", scheduleType: "crontab", value: "* * * * *", created: start.Add(-time.Hour)})
	checkInAt(t, client, id, "ok", at(t, "2026-12-10T10:00:05Z"))

	evaluate(t, client)
	if s := monitorState(t, client, id); s != models.MonitorOK {
		t.Fatalf("state %s, want ok", s)
	}
	next, _ := db.SelectOne[time.Time](client.Context(), `select next_expected_at from monitors where id = ?`, id)
	if !next.Equal(at(t, "2026-12-10T10:01:00Z")) {
		t.Errorf("next expected %v", next)
	}

	client.TravelTo(at(t, "2026-12-10T10:01:59Z"))
	evaluate(t, client)
	if s := monitorState(t, client, id); s != models.MonitorOK {
		t.Fatalf("inside the margin: %s", s)
	}
	client.TravelTo(at(t, "2026-12-10T10:02:00Z"))
	evaluate(t, client)
	for range 5 {
		client.Travel(time.Minute)
		evaluate(t, client)
	}
	if got := monitorActivities(t, client); got != "monitor_missed:ok>missed" {
		t.Fatalf("activity %q, want one miss", got)
	}

	checkInAt(t, client, id, "ok", at(t, "2026-12-10T10:07:02Z"))
	client.TravelTo(at(t, "2026-12-10T10:07:10Z"))
	evaluate(t, client)
	evaluate(t, client)
	if got := monitorActivities(t, client); got != "monitor_missed:ok>missed monitor_recovered:missed>ok" {
		t.Errorf("activity %q", got)
	}
}

// An error is a failure; a run past max_runtime is a timeout, the same alert;
// a failure and a timeout of the same run alert once.
func TestMonitorFailedAndTimedOut(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	start := at(t, "2026-12-10T03:00:00Z")
	client.TravelTo(start.Add(30 * time.Second))
	failing := newMonitor(t, client, p.ID, monitorSpec{slug: "failing", scheduleType: "crontab", value: "0 3 * * *", created: start.Add(-time.Hour)})
	slow := newMonitor(t, client, p.ID, monitorSpec{slug: "slow", scheduleType: "crontab", value: "0 3 * * *", maxRuntime: 10, created: start.Add(-time.Hour)})
	checkInAt(t, client, failing, "error", start.Add(20*time.Second))
	checkInAt(t, client, slow, "in_progress", start)
	evaluate(t, client)
	if s := monitorState(t, client, failing) + " " + monitorState(t, client, slow); s != "failed unknown" {
		t.Fatalf("states %s", s)
	}

	client.TravelTo(start.Add(10 * time.Minute))
	evaluate(t, client)
	if s := monitorState(t, client, slow); s != models.MonitorUnknown {
		t.Fatalf("at max_runtime: %s", s)
	}
	client.TravelTo(start.Add(10*time.Minute + time.Second))
	evaluate(t, client)
	if s := monitorState(t, client, slow); s != models.MonitorTimeout {
		t.Fatalf("past max_runtime: %s", s)
	}
	// The slow run ends in error: still one failure.
	checkInAt(t, client, slow, "error", start.Add(12*time.Minute))
	client.TravelTo(start.Add(12*time.Minute + time.Second))
	evaluate(t, client)
	if got := monitorActivities(t, client); got != "monitor_failed:unknown>failed monitor_failed:unknown>timeout" {
		t.Errorf("activity %q", got)
	}
	if s := monitorState(t, client, slow); s != models.MonitorFailed {
		t.Errorf("slow: %s", s)
	}
}

// 09:00 in Rome is 08:00 UTC before the change to summer time and 07:00 after
// (Sunday 28 March 2027): the next run follows the clock of the monitor's zone.
func TestMonitorScheduleAcrossDaylightSaving(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	client.TravelTo(at(t, "2027-03-27T08:00:30Z"))
	cronID := newMonitor(t, client, p.ID, monitorSpec{slug: "digest", scheduleType: "crontab", value: "0 9 * * *", tz: "Europe/Rome",
		created: at(t, "2027-03-20T00:00:00Z")})
	dailyID := newMonitor(t, client, p.ID, monitorSpec{slug: "daily", scheduleType: "interval", value: "1", unit: "day", tz: "Europe/Rome",
		created: at(t, "2027-03-20T00:00:00Z")})
	checkInAt(t, client, cronID, "ok", at(t, "2027-03-27T08:00:02Z"))
	checkInAt(t, client, dailyID, "ok", at(t, "2027-03-27T08:00:00Z"))
	evaluate(t, client)

	nexts, _ := db.Select[time.Time](client.Context(), `select next_expected_at from monitors order by id`)
	for i, n := range nexts {
		if !n.Equal(at(t, "2027-03-28T07:00:00Z")) {
			t.Errorf("monitor %d: next expected %v, want 07:00 UTC (09:00 CEST)", i, n.UTC())
		}
	}
	client.TravelTo(at(t, "2027-03-28T07:00:59Z"))
	evaluate(t, client)
	if s := monitorState(t, client, cronID); s != models.MonitorOK {
		t.Fatalf("inside the margin: %s", s)
	}
	client.TravelTo(at(t, "2027-03-28T07:01:00Z"))
	evaluate(t, client)
	if s := monitorState(t, client, cronID) + " " + monitorState(t, client, dailyID); s != "missed missed" {
		t.Errorf("an hour before the UTC 08:00 a fixed offset would expect: %s", s)
	}

	// Back to winter time (31 October 2027): 09:00 is 08:00 UTC again.
	m := models.Monitor{ScheduleType: new("crontab"), ScheduleValue: new("0 9 * * *"), Timezone: "Europe/Rome", LastCheckinAt: new(at(t, "2027-10-30T07:00:01Z"))}
	if next := actions.NextExpectedRun(m); next == nil || !next.Equal(at(t, "2027-10-31T08:00:00Z")) {
		t.Errorf("after the change back: %v", next)
	}
	// A time that doesn't exist on the change day (02:30) is skipped: robfig/cron runs it the next day.
	m = models.Monitor{ScheduleType: new("crontab"), ScheduleValue: new("30 2 * * *"), Timezone: "Europe/Rome", LastCheckinAt: new(at(t, "2027-03-27T01:30:00Z"))}
	if next := actions.NextExpectedRun(m); next == nil || !next.Equal(at(t, "2027-03-29T00:30:00Z")) {
		t.Errorf("02:30 on the change day: %v", next)
	}
}

func TestMonitorIntervalSchedule(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	client.TravelTo(at(t, "2026-12-10T10:00:10Z"))
	id := newMonitor(t, client, p.ID, monitorSpec{slug: "sync", scheduleType: "interval", value: "15", unit: "minute", margin: 2,
		created: at(t, "2026-12-10T09:00:00Z")})
	checkInAt(t, client, id, "ok", at(t, "2026-12-10T10:00:00Z"))
	evaluate(t, client)
	client.TravelTo(at(t, "2026-12-10T10:16:59Z"))
	evaluate(t, client)
	if s := monitorState(t, client, id); s != models.MonitorOK {
		t.Fatalf("15 minutes and the 2 of margin not passed: %s", s)
	}
	client.TravelTo(at(t, "2026-12-10T10:17:00Z"))
	evaluate(t, client)
	if s := monitorState(t, client, id); s != models.MonitorMissed {
		t.Errorf("past 10:15 + 2 minutes: %s", s)
	}
}

// Without a schedule (no monitor_config, or one robfig/cron can't read) a
// monitor is never missed, and still fails and recovers.
func TestMonitorWithoutScheduleIsNeverMissed(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	client.TravelTo(at(t, "2026-12-10T10:00:00Z"))
	none := newMonitor(t, client, p.ID, monitorSpec{slug: "manual", created: at(t, "2026-12-01T00:00:00Z")})
	unreadable := newMonitor(t, client, p.ID, monitorSpec{slug: "last-day", scheduleType: "crontab", value: "0 0 L * *", created: at(t, "2026-12-01T00:00:00Z")})
	checkInAt(t, client, none, "ok", at(t, "2026-12-01T00:00:00Z"))
	checkInAt(t, client, unreadable, "ok", at(t, "2026-12-01T00:00:00Z"))
	evaluate(t, client)
	client.Travel(30 * 24 * time.Hour)
	evaluate(t, client)
	if s := monitorState(t, client, none) + " " + monitorState(t, client, unreadable); s != "ok ok" {
		t.Fatalf("states %s", s)
	}
	checkInAt(t, client, none, "error", client.Now())
	evaluate(t, client)
	if got := monitorActivities(t, client); got != "monitor_failed:ok>failed" {
		t.Errorf("activity %q", got)
	}
}

// A muted monitor changes state without alerting.
func TestMutedMonitorChangesStateSilently(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	client.TravelTo(at(t, "2026-12-10T10:00:30Z"))
	id := newMonitor(t, client, p.ID, monitorSpec{slug: "quiet", scheduleType: "crontab", value: "* * * * *", created: client.Now().Add(-time.Hour)})
	db.Exec(client.Context(), `update monitors set muted = true where id = ?`, id)
	checkInAt(t, client, id, "error", at(t, "2026-12-10T10:00:01Z"))
	evaluate(t, client)
	client.Travel(5 * time.Minute)
	evaluate(t, client)
	if s := monitorState(t, client, id); s != models.MonitorMissed {
		t.Errorf("state %s", s)
	}
	if got := monitorActivities(t, client); got != "" {
		t.Errorf("a muted monitor alerted: %q", got)
	}
}

// Monitor changes become their own delivery, with the monitor's state, last
// check-in and next run; the slug, from the SDK, is escaped in every format
// and never reaches the subject.
func TestMonitorAlertsReachTheChannels(t *testing.T) {
	client := tests.New(t)
	sent := mailtest.New(client)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	owner := member(t, client, &org, models.Owner)
	mailChannel := channel(t, client, &org, "Team", models.ChannelConfig{Roles: []models.Role{models.Owner}})
	server := newWebhookServer(t, client)
	generic := channel(t, client, &org, "Generic", models.ChannelConfig{URL: server.URL + "/generic", Format: models.GenericFormat, Secret: "s"})
	slack := channel(t, client, &org, "Slack", models.ChannelConfig{URL: server.URL + "/slack", Format: models.SlackFormat})
	rule(t, client, &p, []string{models.TriggerMonitorMissed, models.TriggerMonitorRecovered}, []string{"production"}, mailChannel, generic, slack)

	client.TravelTo(at(t, "2026-12-10T10:00:30Z"))
	slug := "<!channel> @here <b>nightly</b>"
	prod := newMonitor(t, client, p.ID, monitorSpec{slug: slug, environment: "production", scheduleType: "crontab", value: "* * * * *", created: client.Now()})
	staging := newMonitor(t, client, p.ID, monitorSpec{slug: "staging-job", environment: "staging", scheduleType: "crontab", value: "* * * * *", created: client.Now()})
	failing := newMonitor(t, client, p.ID, monitorSpec{slug: "failing", environment: "production", created: client.Now()})
	checkInAt(t, client, prod, "ok", at(t, "2026-12-10T10:00:01Z"))
	checkInAt(t, client, staging, "ok", at(t, "2026-12-10T10:00:01Z"))
	checkInAt(t, client, failing, "error", at(t, "2026-12-10T10:00:01Z"))
	evaluate(t, client)
	client.TravelTo(at(t, "2026-12-10T10:05:00Z"))
	evaluate(t, client)

	// The staging miss is outside the rule's environments, the failure outside its triggers.
	if _, err := actions.ProcessMonitorOutbox(client.Context(), actions.OutboxBatch); err != nil {
		t.Fatal(err)
	}
	got := deliveries(t, client)
	if len(got) != 3 {
		t.Fatalf("%d deliveries, want one per channel", len(got))
	}
	payload := got[0].Payload.V
	if payload.Missed != 1 || len(payload.Monitors) != 1 || len(payload.Issues) != 0 || payload.Monitors[0].Slug != slug ||
		payload.Monitors[0].NextExpectedAt == nil || !payload.Monitors[0].NextExpectedAt.Equal(at(t, "2026-12-10T10:01:00Z")) {
		t.Fatalf("payload %+v", payload)
	}
	if n, _ := db.SelectOne[int64](client.Context(), `select count(*) from monitor_activity`); n != 0 {
		t.Errorf("%d outbox lines left", n)
	}

	if _, err := actions.DeliverDue(client.Context(), 10); err != nil {
		t.Fatal(err)
	}
	emails := sent.Sent[mails.Alert]()
	if len(emails) != 1 || emails[0].To[0].Email != owner.Email {
		t.Fatalf("%d emails", len(emails))
	}
	e := emails[0]
	if e.Subject != "[Ronda] Monitor missed in Shop" || strings.Contains(e.HTML, "<b>nightly") || !strings.Contains(e.HTML, "&lt;b&gt;nightly") ||
		!strings.Contains(e.Text, "Last check-in: 2026-12-10 10:00 UTC (ok)") || !strings.Contains(e.Text, "Next run expected: 2026-12-10 10:01 UTC") ||
		!strings.Contains(e.Text, "Environment: production") {
		t.Errorf("email: %q\n%s", e.Subject, e.Text)
	}

	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.bodies) != 2 {
		t.Fatalf("%d webhook calls", len(server.bodies))
	}
	for i, r := range server.requests {
		body := server.bodies[i]
		switch r.URL.Path {
		case "/generic":
			if !strings.Contains(body, `"event":"monitor_alert"`) || !strings.Contains(body, `"slug":"\u003c!channel\u003e @here \u003cb\u003enightly\u003c/b\u003e"`) ||
				!strings.Contains(body, `"missed":1`) || !strings.Contains(body, `"next_expected_at":"2026-12-10T10:01:00Z"`) {
				t.Errorf("generic body: %s", body)
			}
		case "/slack":
			if strings.Contains(body, "<!channel>") || strings.Contains(body, "@here") || !strings.Contains(body, `\u0026lt;!channel\u0026gt;`) ||
				!strings.Contains(body, "Missed:") {
				t.Errorf("slack body: %s", body)
			}
		}
	}
}

func TestMonitorHeadlines(t *testing.T) {
	for _, tt := range []struct {
		missed, failed, recovered int
		want                      string
	}{
		{1, 0, 0, "Monitor missed"}, {0, 1, 0, "Monitor failed"}, {0, 0, 1, "Monitor recovered"},
		{2, 0, 0, "2 monitors missed"}, {1, 2, 0, "1 monitor missed, 2 failed"}, {0, 3, 1, "3 monitors failed, 1 recovered"},
	} {
		if got := mails.MonitorHeadline(tt.missed, tt.failed, tt.recovered); got != tt.want {
			t.Errorf("%d %d %d: %q, want %q", tt.missed, tt.failed, tt.recovered, got, tt.want)
		}
	}
}

// A run in progress is claimed only once it can time out: thousands of long
// runs must not fill every batch and leave the other monitors, of every
// project, unevaluated (docs/security-review.md, data 2).
func TestRunningMonitorsDontTakeTheBatch(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	now := client.Now()
	for i := range 5 {
		id := newMonitor(t, client, p.ID, monitorSpec{slug: fmt.Sprintf("long-%d", i), scheduleType: "crontab", value: "* * * * *", maxRuntime: 10080, created: now.Add(-time.Hour)})
		checkInAt(t, client, id, "in_progress", now.Add(-time.Minute))
	}
	late := newMonitor(t, client, p.ID, monitorSpec{slug: "late", scheduleType: "crontab", value: "* * * * *", created: now.Add(-time.Hour)})
	checkInAt(t, client, late, "ok", now.Add(-30*time.Second))
	// The check-ins came before the evaluation: in the test's transaction
	// now(), the evaluation's clock, is earlier than clock_timestamp().
	if _, err := db.Exec(client.Context(), `update monitors set updated_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if _, err := actions.EvaluateMonitors(client.Context(), 10); err != nil {
		t.Fatal(err)
	}
	client.Travel(5 * time.Minute)
	if _, err := actions.EvaluateMonitors(client.Context(), 5); err != nil {
		t.Fatal(err)
	}
	if got := monitorState(t, client, late); got != "missed" {
		t.Errorf("late monitor: %s, want missed: the running ones took the batch", got)
	}
}
