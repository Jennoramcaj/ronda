package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func vueFixture(t *testing.T, name string) []byte {
	t.Helper()
	return readFile(t, "../../../../fixtures/envelopes/sentry.javascript.vue/11.23.0/"+name+".envelope")
}

func send(t *testing.T, h *harness, project int64, key string, bodies ...[]byte) {
	t.Helper()
	for i, b := range bodies {
		if got := h.do(t, request{project: project, key: key, body: b}).StatusCode; got != 200 {
			t.Fatalf("envelope %d: status %d", i, got)
		}
	}
	h.buf.Flush(context.Background())
}

// checkIn builds a check-in envelope sent at sentAt, with a config when cfg isn't "".
func checkIn(id, slug, status string, sentAt time.Time, cfg string) []byte {
	payload := fmt.Sprintf(`{"check_in_id":%q,"monitor_slug":%q,"status":%q,"environment":"production"`, id, slug, status)
	if cfg != "" {
		payload += `,"monitor_config":` + cfg
	}
	return []byte(fmt.Sprintf("{\"sent_at\":%q}\n{\"type\":\"check_in\"}\n%s}\n", sentAt.UTC().Format(time.RFC3339), payload))
}

func monitorRow(t *testing.T, admin *pgxpool.Pool, slug string) string {
	t.Helper()
	return query[string](t, admin, `select concat_ws(' ', environment, coalesce(schedule_type, '-'), coalesce(schedule_value, '-'),
		coalesce(schedule_unit, '-'), timezone, checkin_margin, max_runtime, state, coalesce(last_status, '-'))
		from monitors where slug = '`+slug+`'`)
}

func TestIntegrationPhase3FixturesWriteTheirRows(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	send(t, h, 1, keyA,
		laravelFixture(t, "scheduler-check_in-in_progress.envelope"), laravelFixture(t, "scheduler-check_in-ok.envelope"),
		laravelFixture(t, "scheduler-failed-check_in-in_progress.envelope"), laravelFixture(t, "scheduler-failed-check_in-error.envelope"),
		laravelFixture(t, "log-structured-log.envelope"),
		laravelFixture(t, "queue-job-released-transaction-queue.process-retry0.envelope"), laravelFixture(t, "queue-job-released-transaction-queue.process-retry1.envelope"))
	send(t, h, 2, keyB, vueFixture(t, "logs-log"))

	// Monitors: created with their configuration; ingest leaves the state to the worker.
	if got := monitorRow(t, admin, "sandbox-heartbeat"); got != "sandbox crontab * * * * * - UTC 1 30 unknown ok" {
		t.Errorf("heartbeat monitor: %s", got)
	}
	if got := monitorRow(t, admin, "sandbox-failing"); got != "sandbox crontab * * * * * - Europe/Rome 2 10 unknown error" {
		t.Errorf("failing monitor: %s", got)
	}
	if got := query[string](t, admin, `select string_agg(m.slug || ' ' || c.status || ' ' || (c.trace_id is not null), ', ' order by m.slug, c.status)
		from check_ins c join monitors m on m.id = c.monitor_id`); got !=
		"sandbox-failing error true, sandbox-failing in_progress true, sandbox-heartbeat in_progress true, sandbox-heartbeat ok true" {
		t.Errorf("check-ins: %s", got)
	}
	if n := query[int64](t, admin, `select count(*) from check_ins where duration_ms is not null`); n != 0 {
		t.Errorf("%d check-ins with a duration: sentry-laravel sends none", n)
	}

	// Logs: three from Laravel, two from Vue; the password attribute filtered, the template kept.
	if got := query[string](t, admin, `select string_agg(project_id || ' ' || level, ', ' order by project_id, ts) from logs`); got !=
		"1 info, 1 error, 1 info, 2 info, 2 warn" {
		t.Errorf("logs: %s", got)
	}
	if got := query[string](t, admin, `select attributes->>'password' from logs where body = 'Order 1042 shipped to Torino'`); got != "[Filtered]" {
		t.Errorf("password attribute: %q", got)
	}
	if got := query[string](t, admin, `select attributes->>'password' from logs where project_id = 2 and level = 'warn'`); got != "[Filtered]" {
		t.Errorf("Vue password attribute: %q", got)
	}
	if got := query[string](t, admin, `select template || ' ' || (span_id is not null) || ' ' || (trace_id is not null) || ' ' || environment
		from logs where body = 'Digest sent to 12 authors in sandbox'`); got != "Digest sent to %d authors in %s true true sandbox" {
		t.Errorf("template log: %s", got)
	}
	if n := query[int64](t, admin, `select count(*) from logs where attributes ? 'sentry.environment' or attributes ? 'sentry.message.template'`); n != 0 {
		t.Errorf("%d logs keep attributes mapped to columns", n)
	}

	// The two attempts of a released job.
	if got := query[string](t, admin, `select string_agg(retry_count || ' ' || status || ' ' || queue || ' ' || (queue_latency_ms > 0), ', ' order by retry_count)
		from transactions where op = 'queue.process'`); got != "0 ok default true, 1 ok default true" {
		t.Errorf("job attempts: %s", got)
	}
	if n := query[int64](t, admin, `select count(distinct message_id) from transactions where op = 'queue.process'`); n != 1 {
		t.Errorf("%d message ids for one job", n)
	}
	if n := query[int64](t, admin, `select coalesce(sum(quantity), 0) from client_outcomes where reason = 'unsupported_item' and category in ('monitor', 'log_item')`); n != 0 {
		t.Errorf("%d check-ins or logs counted as unsupported", n)
	}
}

// Deduplication keys: (check_in_id, status, ts) for check-ins, ts being the
// envelope's sent_at, which a resent envelope repeats; (id, ts) for logs,
// the id made from the log's content. Resending everything changes nothing,
// the monitors included.
func TestIntegrationPhase3DuplicatesChangeNothing(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	bodies := [][]byte{laravelFixture(t, "scheduler-check_in-in_progress.envelope"), laravelFixture(t, "scheduler-check_in-ok.envelope"),
		laravelFixture(t, "log-structured-log.envelope"), laravelFixture(t, "queue-job-failed-transaction-queue.process-retry1.envelope")}
	send(t, h, 1, keyA, bodies...)
	counts := `select (select count(*) from check_ins) || ' ' || (select count(*) from logs) || ' ' || (select count(*) from transactions)
		|| ' ' || (select count(*) from monitors)`
	before, updated := query[string](t, admin, counts), query[time.Time](t, admin, `select updated_at from monitors`)
	send(t, h, 1, keyA, bodies...)
	send(t, h, 1, keyA, bodies[1], bodies[0])
	if after := query[string](t, admin, counts); after != before || before != "2 3 1 1" {
		t.Errorf("rows %s after resending, %s before (want 2 3 1 1)", after, before)
	}
	if got := query[time.Time](t, admin, `select updated_at from monitors`); !got.Equal(updated) {
		t.Errorf("a resent check-in touched the monitor: %v -> %v", updated, got)
	}
	if got := monitorRow(t, admin, "sandbox-heartbeat"); !strings.HasSuffix(got, " ok") {
		t.Errorf("monitor after resending: %s", got)
	}
}

func TestIntegrationCheckInConfigCreatesAndUpdatesTheMonitor(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	// sent_at within a minute of the arrival: no clock drift to correct.
	start := time.Now().Add(-30 * time.Second).Truncate(time.Second)
	hourly := `{"schedule":{"type":"crontab","value":"0 * * * *"},"checkin_margin":5,"max_runtime":20,"timezone":"Europe/Rome"}`
	daily := `{"schedule":{"type":"interval","value":1,"unit":"day"},"timezone":"America/New_York"}`

	send(t, h, 1, keyA, checkIn("11111111111111111111111111111111", "nightly", "in_progress", start, hourly))
	if got := monitorRow(t, admin, "nightly"); got != "production crontab 0 * * * * - Europe/Rome 5 20 unknown in_progress" {
		t.Fatalf("created: %s", got)
	}
	// The final check-in carries no config: the monitor keeps its own.
	send(t, h, 1, keyA, checkIn("11111111111111111111111111111111", "nightly", "ok", start.Add(time.Second), ""))
	if got := monitorRow(t, admin, "nightly"); got != "production crontab 0 * * * * - Europe/Rome 5 20 unknown ok" {
		t.Fatalf("after ok: %s", got)
	}
	// A newer run with another config replaces it; an invalid one is ignored.
	send(t, h, 1, keyA, checkIn("22222222222222222222222222222222", "nightly", "in_progress", start.Add(2*time.Second), daily))
	if got := monitorRow(t, admin, "nightly"); got != "production interval 1 day America/New_York 1 30 unknown in_progress" {
		t.Fatalf("after a new config: %s", got)
	}
	send(t, h, 1, keyA, checkIn("33333333333333333333333333333333", "nightly", "in_progress", start.Add(3*time.Second),
		`{"schedule":{"type":"crontab","value":"* * * * *"},"timezone":"Mars/Olympus"}`))
	if got := monitorRow(t, admin, "nightly"); got != "production interval 1 day America/New_York 1 30 unknown in_progress" {
		t.Fatalf("after an invalid config: %s", got)
	}
	// An older check-in arriving late moves nothing back.
	send(t, h, 1, keyA, checkIn("44444444444444444444444444444444", "nightly", "error", start.Add(-20*time.Second), hourly))
	if got := monitorRow(t, admin, "nightly"); got != "production interval 1 day America/New_York 1 30 unknown in_progress" {
		t.Errorf("after a late check-in: %s", got)
	}
	if n := query[int64](t, admin, `select count(*) from check_ins`); n != 5 {
		t.Errorf("%d check-ins, want 5", n)
	}
}

// The column grants keep the monitor state the worker's.
func TestIntegrationIngestCannotWriteMonitorState(t *testing.T) {
	_, url := integration(t)
	h, _, _, _ := integrationHarness(t)
	send(t, h, 1, keyA, laravelFixture(t, "scheduler-check_in-ok.envelope"))
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, column := range []string{"state = 'ok'", "next_expected_at = now()", "evaluated_at = now()", "muted = true"} {
		_, err := pool.Exec(context.Background(), `update monitors set `+column)
		if err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("ronda_ingest set %s: %v", column, err)
		}
	}
}

func TestIntegrationMonitorLimit(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	if _, err := admin.Exec(context.Background(), `insert into monitors (project_id, environment, slug) select 1, 'production', 'm' || i from generate_series(1, 999) i`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	// One slot left: the first of two new slugs (in order) takes it, the other is dropped and counted.
	send(t, h, 1, keyA, checkIn("11111111111111111111111111111111", "zz-second", "ok", now, ""),
		checkIn("22222222222222222222222222222222", "aa-first", "ok", now, ""))
	if got := query[string](t, admin, `select string_agg(slug, ',') from monitors where slug in ('aa-first', 'zz-second')`); got != "aa-first" {
		t.Errorf("new monitors: %s", got)
	}
	if got := query[int64](t, admin, `select sum(quantity) from client_outcomes where category = 'monitor' and reason = 'monitor_limit'`); got != 1 {
		t.Errorf("monitor_limit outcomes: %d", got)
	}
	// A known slug still gets its check-ins.
	send(t, h, 1, keyA, checkIn("33333333333333333333333333333333", "m7", "ok", now, ""))
	if n := query[int64](t, admin, `select count(*) from check_ins`); n != 2 {
		t.Errorf("%d check-ins, want 2", n)
	}
}

// Logs over logs_per_minute are dropped and counted per log; the other items
// of the envelope go through.
func TestIntegrationLogRateLimit(t *testing.T) {
	h, admin, db, keys := integrationHarness(t)
	ctx := context.Background()
	if _, err := admin.Exec(ctx, `update projects set logs_per_minute = 4 where id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	ts := time.Now().Unix()
	logItem := func(n int) string {
		var logs []string
		for i := range n {
			logs = append(logs, fmt.Sprintf(`{"timestamp":%d.%d,"level":"info","body":"log %d of %d"}`, ts, i, i, n))
		}
		return "{\"type\":\"log\",\"item_count\":" + fmt.Sprint(n) + "}\n{\"items\":[" + strings.Join(logs, ",") + "]}\n"
	}
	body := "{}\n" + logItem(3) + logItem(2) + string(laravelFixture(t, "unhandled-exception-event.envelope")[strings.IndexByte(string(laravelFixture(t, "unhandled-exception-event.envelope")), '\n')+1:])
	resp := h.do(t, request{project: 1, key: keyA, body: []byte(body)})
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("X-Sentry-Rate-Limits"), ":log_item:project:") {
		t.Fatalf("status %d, X-Sentry-Rate-Limits %q", resp.StatusCode, resp.Header.Get("X-Sentry-Rate-Limits"))
	}
	h.buf.Flush(ctx)
	if got := query[string](t, admin, `select (select count(*) from logs) || ' ' || (select count(*) from events)`); got != "3 1" {
		t.Errorf("logs and events: %s, want 3 1", got)
	}
	if got := query[int64](t, admin, `select sum(quantity) from client_outcomes where category = 'log_item' and reason = 'rate_limited'`); got != 2 {
		t.Errorf("rate limited logs: %d, want 2", got)
	}
}

// A failed job retried once and a released job: one job, two attempts each;
// the final outcome is the last attempt's.
func TestIntegrationJobAttempts(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	send(t, h, 1, keyA,
		laravelFixture(t, "queue-job-failed-transaction-queue.process-retry0.envelope"), laravelFixture(t, "queue-job-failed-transaction-queue.process-retry1.envelope"),
		laravelFixture(t, "queue-job-released-transaction-queue.process-retry0.envelope"), laravelFixture(t, "queue-job-released-transaction-queue.process-retry1.envelope"))

	for _, view := range []string{"job_stats_1m", "job_stats_1h", "job_stats_1d"} {
		got := query[string](t, admin, `select string_agg(name || ' ' || queue || ' ' || jobs || ' ' || attempts || ' ' || failed_attempts
			|| ' ' || latency_count || ' ' || (approx_percentile(0.5, durations) > 0) || ' ' || (approx_percentile(0.5, latencies) > 0), ', ' order by name)
			from (select name, queue, sum(jobs) as jobs, sum(attempts) as attempts, sum(failed_attempts) as failed_attempts,
				sum(latency_count) as latency_count, rollup(durations) as durations, rollup(latencies) as latencies
				from aggregates.`+view+` group by name, queue) s`)
		if want := `App\Jobs\FlakyDigest default 1 2 2 1 true true, App\Jobs\ReleasedDigest default 1 2 0 1 true true`; got != want {
			t.Errorf("%s:\n got %s\nwant %s", view, got, want)
		}
	}
	// Failed job: the last known attempt per message failed.
	got := query[string](t, admin, `
		select string_agg(name || ' ' || coalesce(status, ''), ', ' order by name) from (
			select distinct on (message_id) name, status from transactions
			where project_id = 1 and op = 'queue.process' order by message_id, retry_count desc, ts desc) last`)
	if got != `App\Jobs\FlakyDigest internal_error, App\Jobs\ReleasedDigest ok` {
		t.Errorf("final outcomes: %s", got)
	}
}

// webBinary builds apps/web once for the tests that run it as processes.
func webBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "web")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = filepath.Join("..", "..", "..", "web")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building apps/web: %v\n%s", err, out)
	}
	return bin
}

// Two worker processes evaluate the same due monitors at once: SKIP LOCKED
// and evaluated_at give each monitor one transition, so one alert.
func TestIntegrationTwoWorkersMakeOneTransitionPerMonitor(t *testing.T) {
	admin, _ := integration(t)
	ctx := context.Background()
	email := fmt.Sprintf("workers-%d@example.com", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `insert into users (name, email, password, created_at, updated_at) values ('W', $1, 'x', now(), now())`, email); err != nil {
		t.Fatal(err)
	}
	out := runWeb(t, nil, "ronda:project:create", "--org=Workers", "--owner="+email, "--project=Shop", "--platform=laravel")
	project, _ := strconv.ParseInt(regexp.MustCompile(`http://[0-9a-f]{32}@[^/]+/(\d+)`).FindStringSubmatch(out)[1], 10, 64)
	if _, err := admin.Exec(ctx, `
		insert into monitors (project_id, slug, schedule_type, schedule_value, last_checkin_at, last_status, created_at, updated_at)
		select $1, 'job-' || i, 'crontab', '* * * * *', now() - interval '1 hour', 'ok', now() - interval '2 hours', now()
		from generate_series(1, 300) i`, project); err != nil {
		t.Fatal(err)
	}

	bin := webBinary(t)
	var wg sync.WaitGroup
	outs := make([]string, 2)
	for i := range outs {
		wg.Go(func() {
			cmd := exec.Command(bin, "ronda:alerts:run")
			cmd.Dir = filepath.Join("..", "..", "..", "web")
			cmd.Env = append(os.Environ(), "DATABASE_URL="+adminURL)
			b, err := cmd.CombinedOutput()
			outs[i] = string(b)
			if err != nil {
				outs[i] += err.Error()
			}
		})
	}
	wg.Wait()
	t.Logf("workers: %q", outs)
	if got := query[string](t, admin, `select count(*) filter (where state = 'missed') || ' ' || count(*) from monitors`); got != "300 300" {
		t.Errorf("missed monitors: %s", got)
	}
	if got := query[int64](t, admin, `select coalesce(sum((payload->>'missed')::int), 0) from alert_deliveries`); got != 300 {
		t.Errorf("alerted misses: %d, want 300", got)
	}
	if n := query[int64](t, admin, `select count(*) from monitor_activity`); n != 0 {
		t.Errorf("%d outbox lines left", n)
	}
}

// End to end: a check-in through ingest, the missed run found by the
// worker's evaluation, its alert through SMTP into Mailpit. Skipped when
// Mailpit isn't running.
func TestIntegrationMissedMonitorAlertReachesMailpit(t *testing.T) {
	if res, err := http.Get(mailpit + "/api/v1/info"); err != nil {
		t.Skip("Mailpit is not running on " + mailpit)
	} else {
		res.Body.Close()
	}
	h, admin, db, keys := integrationHarness(t)
	ctx := context.Background()
	email := fmt.Sprintf("e2e-monitor-%d@example.com", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `insert into users (name, email, password, created_at, updated_at) values ('E2E', $1, 'x', now(), now())`, email); err != nil {
		t.Fatal(err)
	}
	out := runWeb(t, nil, "ronda:project:create", "--org=E2E Monitors", "--owner="+email, "--project=Shop", "--platform=laravel")
	dsn := regexp.MustCompile(`http://([0-9a-f]{32})@[^/]+/(\d+)`).FindStringSubmatch(out)
	project, _ := strconv.ParseInt(dsn[2], 10, 64)
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	// The last run, every minute, ten minutes ago: the next one is long missed.
	// Its sent_at is now, as an SDK sends it (an older one is a clock drift and
	// is corrected); the ten minutes pass in the database.
	send(t, h, project, dsn[1], checkIn("55555555555555555555555555555555", "<b>nightly-report</b>", "ok", time.Now(),
		`{"schedule":{"type":"crontab","value":"* * * * *"},"timezone":"Europe/Rome"}`))
	if _, err := admin.Exec(ctx, `update monitors set last_checkin_at = now() - interval '10 minutes'`); err != nil {
		t.Fatal(err)
	}

	runWeb(t, []string{"MAIL_MAILER=smtp", "MAIL_HOST=127.0.0.1", "MAIL_PORT=1025", "MAIL_ENCRYPTION=none", "MAIL_FROM_ADDRESS=ronda@ronda.test", "APP_URL=http://ronda.test"}, "ronda:alerts:run")
	if s := query[string](t, admin, `select state from monitors`); s != "missed" {
		t.Fatalf("monitor state %s", s)
	}
	if s := query[string](t, admin, `select status || ' ' || attempts from alert_deliveries`); s != "sent 1" {
		t.Fatalf("delivery: %s", s)
	}

	var found struct {
		Messages []struct {
			ID      string `json:"ID"`
			Subject string `json:"Subject"`
		} `json:"messages"`
	}
	res, err := http.Get(mailpit + "/api/v1/search?query=" + url.QueryEscape("to:"+email))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(&found); err != nil || len(found.Messages) != 1 {
		t.Fatalf("Mailpit messages to %s: %+v, %v", email, found, err)
	}
	if found.Messages[0].Subject != "[Ronda] Monitor missed in Shop" {
		t.Errorf("subject = %q", found.Messages[0].Subject)
	}
	var message struct{ Text, HTML string }
	res, err = http.Get(mailpit + "/api/v1/message/" + found.Messages[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	json.NewDecoder(res.Body).Decode(&message)
	for _, want := range []string{"Missed: <b>nightly-report</b>", "Environment: production", "Next run expected:", "http://ronda.test/orgs/e2e-monitors/projects/shop"} {
		if !strings.Contains(message.Text, want) {
			t.Errorf("email text lacks %q:\n%s", want, message.Text)
		}
	}
	if strings.Contains(message.HTML, "<b>nightly-report") {
		t.Error("the slug reached the HTML unescaped")
	}
}
