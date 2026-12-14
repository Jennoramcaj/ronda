package feature_test

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"

	"app/actions"
	"app/models"
	"app/services"
	"app/telemetry"
	"app/tests"
	"ronda/telemetry/envelope"
	"ronda/telemetry/event"
)

// laravelEnvelope is a fixture of sentry-laravel 4.31, by file name without
// the extension.
func laravelEnvelope(t *testing.T, name string) *envelope.Envelope {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", name+".envelope"))
	if err != nil {
		t.Fatal(err)
	}
	env, err := envelope.Parse(data, envelope.Limits{MaxItems: 100, MaxItemSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

// storeAttempt writes the queue.process transaction of a fixture as ingest
// does, with its job columns, at ts; messageID and retry replace the
// fixture's when set. It returns the attempt's trace id.
func storeAttempt(t *testing.T, client *laraveltest.Client, projectID int64, fixture string, ts time.Time, messageID string, retry *int) (*event.Transaction, string) {
	t.Helper()
	env := laravelEnvelope(t, fixture)
	var tx *event.Transaction
	for _, item := range env.Items {
		if item.Type == "transaction" {
			var err error
			if tx, err = event.ParseTransaction(item.Payload, "1", event.DefaultLimits); err != nil {
				t.Fatal(err)
			}
		}
	}
	if tx == nil || tx.Job == nil {
		t.Fatalf("%s has no job transaction", fixture)
	}
	if messageID != "" {
		tx.Job.MessageID = messageID
	}
	if retry != nil {
		tx.Job.RetryCount = retry
	}
	trace := strings.ReplaceAll(randomUUID(), "-", "")
	if _, err := db.Exec(client.Context(), `
		insert into transactions (ts, received_at, project_id, environment, trace_id, segment_id, name, source, op, status,
			duration_ms, sample_rate, payload, message_id, retry_count, queue, queue_latency_ms)
		values (?, ?, ?, 'production', ?::uuid, 1, ?, nullif(?, ''), ?, nullif(?, ''), ?, ?, '{}', ?, ?, nullif(?, ''), ?)`,
		ts, ts, projectID, trace, tx.Name, tx.Source, tx.Op, tx.Status, tx.DurationMS, tx.SampleRate,
		tx.Job.MessageID, tx.Job.RetryCount, tx.Job.Queue, tx.Job.LatencyMS); err != nil {
		t.Fatal(err)
	}
	return tx, trace
}

func randomUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// storeCheckIns writes the check-ins of fixtures on a monitor as ingest does:
// ts is the envelope's sent_at, moved so that the first fixture's is at.
func storeCheckIns(t *testing.T, client *laraveltest.Client, projectID, monitorID int64, at time.Time, fixtures ...string) {
	t.Helper()
	var shift time.Duration
	ids := map[[16]byte]string{} // a new run each call, as the SDK would send
	for i, f := range fixtures {
		env := laravelEnvelope(t, f)
		if i == 0 {
			shift = at.Sub(env.Header.SentTime())
		}
		for _, item := range env.Items {
			if item.Type != "check_in" {
				continue
			}
			c, err := event.ParseCheckIn(item.Payload, event.DefaultLimits)
			if err != nil {
				t.Fatal(err)
			}
			if ids[c.CheckInID] == "" {
				ids[c.CheckInID] = randomUUID()
			}
			if _, err := db.Exec(client.Context(), `
				insert into check_ins (ts, project_id, environment, monitor_id, check_in_id, status, duration_ms)
				values (?, ?, ?, ?, ?::uuid, ?, ?)`,
				env.Header.SentTime().Add(shift), projectID, c.Environment, monitorID, ids[c.CheckInID], c.Status, c.DurationMS); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// storeLog writes one log as ingest does.
func storeLog(t *testing.T, client *laraveltest.Client, projectID int64, l event.Log) {
	t.Helper()
	attributes, _ := json.Marshal(l.Attributes)
	var trace, span any
	if l.TraceID != [16]byte{} {
		trace = hex.EncodeToString(l.TraceID[:])
	}
	if l.SpanID != 0 {
		span = int64(l.SpanID)
	}
	if _, err := db.Exec(client.Context(), `
		insert into logs (id, ts, project_id, environment, release, level, body, template, trace_id, span_id, attributes)
		values (?::uuid, ?, ?, nullif(?, ''), nullif(?, ''), ?, ?, nullif(?, ''), ?::uuid, ?, ?::jsonb)`,
		hex.EncodeToString(l.ID[:]), l.Timestamp, projectID, l.Environment, l.Release, l.Level, l.Body, l.Template,
		trace, span, string(attributes)); err != nil {
		t.Fatal(err)
	}
}

// storeFixtureLogs writes the logs of a fixture, moved so that the first is at.
func storeFixtureLogs(t *testing.T, client *laraveltest.Client, projectID int64, fixture string, at time.Time) []event.Log {
	t.Helper()
	var out []event.Log
	for _, item := range laravelEnvelope(t, fixture).Items {
		if item.Type != "log" {
			continue
		}
		logs, _, err := event.ParseLogs(item.Payload, event.DefaultLimits)
		if err != nil {
			t.Fatal(err)
		}
		shift := at.Sub(logs[0].Timestamp)
		for _, l := range logs {
			l.Timestamp = l.Timestamp.Add(shift)
			storeLog(t, client, projectID, l)
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s has no logs", fixture)
	}
	return out
}

func outcomes(jobs []telemetry.RecentJob) string {
	var out []string
	for _, j := range jobs {
		var attempts []string
		for _, a := range j.Attempts {
			attempts = append(attempts, a.Outcome)
		}
		out = append(out, j.Outcome+": "+strings.Join(attempts, " "))
	}
	return strings.Join(out, " | ")
}

func TestJobOutcomesFromTheFixtures(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	ctx := client.Context()
	now := client.Now()
	r := telemetry.NewRange("24h", now)

	failed, trace0 := storeAttempt(t, client, p.ID, "queue-job-failed-transaction-queue.process-retry0", now.Add(-10*time.Minute), "", nil)
	storeAttempt(t, client, p.ID, "queue-job-failed-transaction-queue.process-retry1", now.Add(-9*time.Minute), "", nil)
	// The error of the first attempt, in its trace.
	e := storeEvent(t, client, p.ID, "php/unhandled", now.Add(-10*time.Minute), "production")
	if _, err := db.Exec(ctx, `update events set trace_id = ?::uuid where event_id = ?::uuid`, trace0, e.EventID); err != nil {
		t.Fatal(err)
	}
	job := telemetry.Job{Name: failed.Name, Queue: failed.Job.Queue}
	jobs, err := telemetry.RecentJobs(ctx, p.ID, "", r, job)
	if err != nil {
		t.Fatal(err)
	}
	if got := outcomes(jobs); got != "failed: failed failed" {
		t.Errorf("queue-job-failed: %s, want 1 job, 2 attempts, failed", got)
	}
	if len(jobs) == 1 && (len(jobs[0].Attempts[0].Issues) != 1 || jobs[0].Attempts[0].Issues[0].IssueID != e.IssueID) {
		t.Errorf("the first attempt's issues: %+v, want issue %d", jobs[0].Attempts[0].Issues, e.IssueID)
	}

	released, _ := storeAttempt(t, client, p.ID, "queue-job-released-transaction-queue.process-retry0", now.Add(-8*time.Minute), "", nil)
	storeAttempt(t, client, p.ID, "queue-job-released-transaction-queue.process-retry1", now.Add(-7*time.Minute), "", nil)
	jobs, err = telemetry.RecentJobs(ctx, p.ID, "", r, telemetry.Job{Name: released.Name, Queue: released.Job.Queue})
	if err != nil {
		t.Fatal(err)
	}
	if got := outcomes(jobs); got != "ok: released ok" {
		t.Errorf("queue-job-released: %s, want released then ok", got)
	}

	two := 2
	storeAttempt(t, client, p.ID, "queue-job-failed-transaction-queue.process-retry0", now.Add(-6*time.Minute), "gap", nil)
	storeAttempt(t, client, p.ID, "queue-job-failed-transaction-queue.process-retry1", now.Add(-5*time.Minute), "gap", &two)
	jobs, err = telemetry.RecentJobs(ctx, p.ID, "", r, job)
	if err != nil {
		t.Fatal(err)
	}
	if got := outcomes(jobs); got != "failed: failed not_reported failed | failed: failed failed" {
		t.Errorf("retry_count 0 and 2: %s, want attempt 1 not reported", got)
	}

	// Attempt 1 in the window, attempt 0 two days back, compressed or not: found by message_id. A job
	// whose attempt 0 is nowhere counts it as not found, not as not reported.
	one := 1
	storeAttempt(t, client, p.ID, "queue-job-failed-transaction-queue.process-retry0", now.Add(-50*time.Hour), "earlier", nil)
	storeAttempt(t, client, p.ID, "queue-job-failed-transaction-queue.process-retry1", now.Add(-4*time.Minute), "earlier", &one)
	storeAttempt(t, client, p.ID, "queue-job-failed-transaction-queue.process-retry1", now.Add(-3*time.Minute), "orphan", &one)
	jobs, err = telemetry.RecentJobs(ctx, p.ID, "", telemetry.NewRange("7d", now), job)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]telemetry.RecentJob{}
	for _, j := range jobs {
		byID[j.MessageID] = j
	}
	if got := outcomes([]telemetry.RecentJob{byID["earlier"]}); got != "failed: failed failed" || byID["earlier"].EarlierNotFound != 0 {
		t.Errorf("a job with an attempt two days back: %s, %d not found", got, byID["earlier"].EarlierNotFound)
	}
	if got := outcomes([]telemetry.RecentJob{byID["orphan"]}); got != "failed: failed" || byID["orphan"].EarlierNotFound != 1 {
		t.Errorf("a job without attempt 0: %s, %d not found, want 1", got, byID["orphan"].EarlierNotFound)
	}

	// The list and the totals, from job_stats: 2 jobs (first attempts) and 6 attempts of the failing class
	// in the 24 hours, all failed.
	list, err := telemetry.Jobs(ctx, p.ID, "", "", r, "jobs")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("job classes: %+v", list)
	}
	stats, err := telemetry.JobStats(ctx, p.ID, "", r, job)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Jobs != 2 || stats.Attempts != 6 || stats.FailedAttempts != 6 || stats.Latency == nil || stats.P95 == nil {
		t.Errorf("failing class: %+v", stats)
	}
	series, err := telemetry.JobSeries(ctx, p.ID, "", r, job)
	if err != nil {
		t.Fatal(err)
	}
	var attempts float64
	for _, s := range series {
		attempts += s.Attempts
	}
	if attempts != 6 {
		t.Errorf("attempts in the chart: %v, want 6", attempts)
	}

	// Another project's jobs are not there.
	other := project(t, client, &org, "Other")
	if jobs, err := telemetry.RecentJobs(ctx, other.ID, "", r, job); err != nil || len(jobs) != 0 {
		t.Errorf("another project's jobs: %v %v", jobs, err)
	}
}

func TestMonitorRunsFromTheFixtures(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	ctx := client.Context()
	now := client.Now().Truncate(time.Minute)

	heartbeat := newMonitor(t, client, p.ID, monitorSpec{slug: "sandbox:heartbeat", scheduleType: "crontab", value: "* * * * *", created: now.Add(-5 * time.Minute)})
	storeCheckIns(t, client, p.ID, heartbeat, now.Add(-4*time.Minute), "scheduler-check_in-in_progress", "scheduler-check_in-ok")
	storeCheckIns(t, client, p.ID, heartbeat, now.Add(-2*time.Minute), "scheduler-check_in-in_progress", "scheduler-check_in-ok")
	failing := newMonitor(t, client, p.ID, monitorSpec{slug: "sandbox:failing", created: now.Add(-5 * time.Minute)})
	storeCheckIns(t, client, p.ID, failing, now.Add(-3*time.Minute), "scheduler-failed-check_in-in_progress", "scheduler-failed-check_in-error")

	runs := func(id int64) string {
		t.Helper()
		m, err := db.SelectOne[models.Monitor](ctx, `select * from monitors where id = ?`, id)
		if err != nil {
			t.Fatal(err)
		}
		rs, err := actions.MonitorRuns(ctx, m, client.Now())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rs {
			s := r.Start.Sub(now).String() + " " + r.Status
			if r.DurationMS != nil {
				s += " " + time.Duration(*r.DurationMS*float64(time.Millisecond)).String()
			}
			out = append(out, s)
		}
		return strings.Join(out, ", ")
	}
	// Runs at -4m and -2m, the same second in and out (sent_at has seconds);
	// -5m, -3m and -1m were expected with no check-in. The run of the current
	// minute is not missed yet: its margin hasn't passed.
	if got, want := runs(heartbeat), "-1m0s missed, -2m0s ok 0s, -3m0s missed, -4m0s ok 0s, -5m0s missed"; got != want {
		t.Errorf("heartbeat runs:\n %s\nwant\n %s", got, want)
	}
	// One second between in_progress and error; no schedule, so nothing missed.
	if got, want := runs(failing), "-3m0s error 1s"; got != want {
		t.Errorf("failing runs: %s, want %s", got, want)
	}

	durations, err := telemetry.LastRunDurations(ctx, p.ID, client.Now())
	if err != nil {
		t.Fatal(err)
	}
	if durations[heartbeat] != 0 || durations[failing] != 1000 || len(durations) != 2 {
		t.Errorf("last run durations: %v", durations)
	}
}

func TestLogSearch(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	other := project(t, client, &org, "Other")
	ctx := client.Context()
	now := client.Now()
	r := telemetry.NewRange("1h", now)

	fixture := storeFixtureLogs(t, client, p.ID, "unhandled-exception-log", now.Add(-10*time.Minute))
	log := func(ts time.Time, level, body string, attributes map[string]any) {
		id := make([]byte, 16)
		rand.Read(id)
		l := event.Log{Timestamp: ts, Level: level, Body: body, Environment: "production", Attributes: attributes}
		copy(l.ID[:], id)
		storeLog(t, client, p.ID, l)
	}
	log(now.Add(-5*time.Minute), "info", "discount 100% applied", map[string]any{"path": `C:\shop "main"`})
	log(now.Add(-4*time.Minute), "info", "discount 1000 applied", map[string]any{"path": `C:\shop main`})
	log(now.Add(-3*time.Minute), "warn", "user_id missing", map[string]any{"count": 42})
	log(now.Add(-2*time.Minute), "warn", "userXid missing", nil)
	log(now.Add(-90*time.Minute), "error", "too old for the hour", nil)
	storeLog(t, client, other.ID, event.Log{ID: [16]byte{1}, Timestamp: now.Add(-time.Minute), Level: "error", Body: "another project's", Attributes: map[string]any{}})

	search := func(f telemetry.LogFilter) string {
		t.Helper()
		page, err := telemetry.SearchLogs(ctx, p.ID, f.Normalize(), r)
		if err != nil {
			t.Fatal(err)
		}
		var bodies []string
		for _, l := range page.Logs {
			bodies = append(bodies, l.Body)
		}
		return strings.Join(bodies, " | ")
	}
	for _, tt := range []struct {
		name string
		f    telemetry.LogFilter
		want string
	}{
		{"a literal %", telemetry.LogFilter{Query: "100%"}, "discount 100% applied"},
		{"a literal _", telemetry.LogFilter{Query: "user_id"}, "user_id missing"},
		{"levels", telemetry.LogFilter{Level: "warn"}, "userXid missing | user_id missing"},
		{"an attribute with \" and \\", telemetry.LogFilter{Attribute: "path", Value: `C:\shop "main"`}, "discount 100% applied"},
		{"a number attribute", telemetry.LogFilter{Attribute: "count", Value: "42"}, "user_id missing"},
	} {
		if got := search(tt.f); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}

	// Pages of 50, keyset on (ts, id): every log once, newest first.
	for i := range 60 {
		log(now.Add(-30*time.Minute-time.Duration(i)*time.Second), "debug", "page", nil)
	}
	first, err := telemetry.SearchLogs(ctx, p.ID, telemetry.LogFilter{Level: "debug"}.Normalize(), r)
	if err != nil {
		t.Fatal(err)
	}
	last := first.Logs[len(first.Logs)-1]
	second, err := telemetry.SearchLogs(ctx, p.ID, telemetry.LogFilter{Level: "debug", BeforeTS: last.TS.Format(time.RFC3339Nano), BeforeID: last.ID}.Normalize(), r)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Logs) != 50 || !first.Older || len(second.Logs) != 10 || second.Older || !second.Logs[0].TS.Before(last.TS) {
		t.Errorf("pages: %d (older %v), %d (older %v)", len(first.Logs), first.Older, len(second.Logs), second.Older)
	}

	// The histogram counts by level from log_counts_1m.
	buckets, err := telemetry.LogHistogram(ctx, p.ID, "", nil, r)
	if err != nil {
		t.Fatal(err)
	}
	var warn, debug int64
	for _, b := range buckets {
		warn, debug = warn+b.Warn, debug+b.Debug
	}
	if warn != 2 || debug != 60+int64(countLevel(fixture, "debug")) {
		t.Errorf("histogram: %d warn, %d debug", warn, debug)
	}

	// A search that runs out of time is an error of its own.
	defer func(d time.Duration) { telemetry.LogSearchTimeout = d }(telemetry.LogSearchTimeout)
	telemetry.LogSearchTimeout = time.Millisecond
	if _, err := db.Exec(ctx, `insert into logs (id, ts, project_id, level, body, attributes)
		select gen_random_uuid(), ?::timestamptz - i * interval '1 millisecond', ?, 'info', 'filler', '{}' from generate_series(1, 200000) i`,
		now.Add(-20*time.Minute), p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := telemetry.SearchLogs(ctx, p.ID, telemetry.LogFilter{Query: "absent"}.Normalize(), r); !errors.Is(err, telemetry.ErrLogSearchTimeout) {
		t.Errorf("a search past its timeout: %v, want ErrLogSearchTimeout", err)
	}
	// The timeout and read-only mode ended with the search: the test's transaction writes on.
	if _, err := db.Exec(ctx, `insert into logs (id, ts, project_id, level, body, attributes) values (gen_random_uuid(), now(), ?, 'info', 'after', '{}')`, p.ID); err != nil {
		t.Errorf("writing after a search: %v", err)
	}
}

func countLevel(logs []event.Log, level string) int {
	n := 0
	for _, l := range logs {
		if l.Level == level {
			n++
		}
	}
	return n
}

// A log search that runs out of time is the logs page with a message, not
// an error page.
func TestLogSearchTimeoutIsAMessage(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	if _, err := db.Exec(client.Context(), `insert into logs (id, ts, project_id, level, body, attributes)
		select gen_random_uuid(), ?::timestamptz - i * interval '1 millisecond', ?, 'info', 'filler', '{}' from generate_series(1, 200000) i`,
		client.Now(), p.ID); err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { telemetry.LogSearchTimeout = d }(telemetry.LogSearchTimeout)
	telemetry.LogSearchTimeout = time.Millisecond

	page := client.ActingAs(&user).Get("/orgs/acme/projects/shop/logs?query=absent").AssertOK()
	if !page.Prop[bool]("timedOut") || len(page.Prop[[]telemetry.LogRow]("logs")) != 0 {
		t.Errorf("timedOut %v, logs %d", page.Prop[bool]("timedOut"), len(page.Prop[[]telemetry.LogRow]("logs")))
	}
}

func TestMuteAndDeleteAMonitor(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	p := project(t, client, &org, "Shop")
	id := newMonitor(t, client, p.ID, monitorSpec{slug: "sandbox:heartbeat", scheduleType: "crontab", value: "* * * * *", created: client.Now()})
	path := "/orgs/acme/projects/shop/scheduler/" + strconv.FormatInt(id, 10)
	as := confirmed(client, &admin)

	as.Put(path, form("muted", "1"))
	client.AssertDatabaseHas("monitors", map[string]any{"id": id, "muted": true})
	page := as.Get(path).AssertOK()
	if m := page.Prop[map[string]any]("monitor"); m["schedule"] != "every minute" || m["muted"] != true {
		t.Errorf("monitor: %v", m)
	}
	as.Put(path, form("muted", "0"))
	client.AssertDatabaseHas("monitors", map[string]any{"id": id, "muted": false})

	// Deleting it queues the deletion of its check-ins (sync queue in tests); another monitor's stay.
	other := newMonitor(t, client, p.ID, monitorSpec{slug: "sandbox:other", created: client.Now()})
	storeCheckIns(t, client, p.ID, id, client.Now().Add(-time.Minute), "scheduler-check_in-in_progress", "scheduler-check_in-ok")
	storeCheckIns(t, client, p.ID, other, client.Now().Add(-time.Minute), "scheduler-check_in-ok")
	as.Delete(path)
	client.AssertDatabaseCount("monitors", 1)
	client.AssertDatabaseMissing("check_ins", map[string]any{"monitor_id": id})
	client.AssertDatabaseHas("check_ins", map[string]any{"monitor_id": other})
}

// The rule form saves the monitor triggers and refuses unknown ones.
func TestAlertRuleWithMonitorTriggers(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	project(t, client, &org, "Shop")
	as := confirmed(client, &admin)
	mailtest.New(client)
	ch, err := actions.CreateDefaultChannel(client.Context(), &org)
	if err != nil {
		t.Fatal(err)
	}
	channel := strconv.FormatInt(ch.ID, 10)

	as.Post("/orgs/acme/projects/shop/alerts", form("name", "Tasks", "triggers[]", "monitor_missed", "triggers[]", "monitor_recovered", "channel_ids[]", channel))
	rule, err := db.SelectOne[string](client.Context(), `select array_to_string(triggers, ',') from alert_rules where name = 'Tasks'`)
	if err != nil || rule != "monitor_missed,monitor_recovered" {
		t.Errorf("triggers: %q %v", rule, err)
	}
	as.Post("/orgs/acme/projects/shop/alerts", form("name", "Bad", "triggers[]", "monitor_exploded", "channel_ids[]", channel)).AssertInvalid("triggers.0")
	client.AssertDatabaseMissing("alert_rules", map[string]any{"name": "Bad"})
}

// Past the text searches allowed at once, the page says so without searching;
// searches without text aren't limited.
func TestLogSearchesRunningAtOnce(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	alice := member(t, client, &org, models.Member)
	bob := member(t, client, &org, models.Member)
	carol := member(t, client, &org, models.Member)
	project(t, client, &org, "Shop")
	slots := services.From(client.Context()).LogSearches
	busy := func(user *models.User, query string) bool {
		t.Helper()
		page := client.ActingAs(user).Get("/orgs/acme/projects/shop/logs" + query).AssertOK()
		return page.Prop[bool]("busy")
	}
	hold := func(user *models.User) func() {
		t.Helper()
		release, ok := slots.Acquire(user.ID)
		if !ok {
			t.Fatalf("no slot for %s", user.Name)
		}
		return release
	}

	a1, a2 := hold(&alice), hold(&alice) // two of alice's searches running
	if !busy(&alice, "?query=checkout") {
		t.Error("alice's third search ran")
	}
	if busy(&bob, "?query=checkout") || busy(&alice, "?level=error") {
		t.Error("bob's search, or alice's without text, was refused")
	}
	// An attribute without an index reads the whole period too
	// (docs/security-review.md, data 3).
	if !busy(&alice, "?attribute=order&value=nomatch") {
		t.Error("alice's third search, by attribute, ran")
	}
	c1, c2 := hold(&carol), hold(&carol) // four running: the instance's cap
	if !busy(&bob, "?query=checkout") {
		t.Error("a fifth search ran")
	}
	for _, release := range []func(){a1, a2, c1, c2} {
		release()
	}
	if busy(&bob, "?query=checkout") {
		t.Error("slots not given back")
	}
}
