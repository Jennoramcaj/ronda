package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ronda/ingest/internal/projects"
	"ronda/ingest/internal/store"
)

// Integration tests run when RONDA_TEST_DATABASE_URL points at a Postgres
// with TimescaleDB as a role that may create databases, such as the
// development database:
//
//	RONDA_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5433/ronda go test ./apps/ingest/...
//
// They recreate the database ronda_ingest_test, apply the apps/web
// migrations with `go run . migrate --force` (the simplest way to run the
// real migrations without importing Laravel Go here), and connect with
// role=ronda_ingest, so every query runs with the ingest role's grants.

const testDatabase = "ronda_ingest_test"

var (
	setupOnce           sync.Once
	setupErr            error
	adminURL, ingestURL string
)

func integration(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	base := os.Getenv("RONDA_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("RONDA_TEST_DATABASE_URL not set")
	}
	setupOnce.Do(func() { setupErr = setup(base) })
	if setupErr != nil {
		t.Fatal(setupErr)
	}
	admin, err := pgxpool.New(context.Background(), adminURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	// Each test starts from empty tables.
	_, err = admin.Exec(context.Background(), `truncate organizations, projects, project_keys, issues, issue_activity, events, client_outcomes,
		transactions, spans, span_groups, query_repeats, monitors, monitor_activity, check_ins, logs, session_updates restart identity cascade`)
	if err != nil {
		t.Fatal(err)
	}
	return admin, ingestURL
}

func setup(base string) error {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "drop database if exists "+testDatabase+" with (force)"); err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, "create database "+testDatabase); err != nil {
		return err
	}

	u, err := url.Parse(base)
	if err != nil {
		return err
	}
	u.Path = "/" + testDatabase
	adminURL = u.String()
	q := u.Query()
	q.Set("role", "ronda_ingest")
	u.RawQuery = q.Encode()
	ingestURL = u.String()

	// migrate, then migrate:fresh: the second run checks that dropping and
	// recreating the schema rebuilds hypertables and their policies.
	// The continuous aggregates live in their own schema, out of the search
	// path, so migrate:fresh doesn't try DROP VIEW on them: they go with the
	// hypertables they read.
	// The aggregate migrations meet no job (their first runs are an interval
	// later), but a job racing a test's truncate fails it with "tuple
	// concurrently updated": jobs are unscheduled, and tests refresh the
	// aggregates themselves.
	for _, command := range []string{"migrate", "migrate:fresh"} {
		cmd := exec.Command("go", "run", ".", command, "--force")
		cmd.Dir = filepath.Join("..", "..", "..", "web")
		cmd.Env = append(os.Environ(), "DATABASE_URL="+adminURL)
		if out, err := cmd.CombinedOutput(); err != nil {
			return &migrateError{err, string(out)}
		}
	}
	return whileJobsRun(ctx, adminURL, `select alter_job(job_id, scheduled => false) from timescaledb_information.jobs where job_id >= 1000`)
}

// whileJobsRun runs sql, again while it fails because a background job is
// updating the same catalog rows.
func whileJobsRun(ctx context.Context, url, sql string) error {
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	for range 50 {
		if _, err = conn.Exec(ctx, sql); err == nil || !strings.Contains(err.Error(), "tuple concurrently") {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

type migrateError struct {
	err error
	out string
}

func (e *migrateError) Error() string {
	return "migrating the test database: " + e.err.Error() + "\n" + e.out
}

// integrationHarness creates a Laravel and a Vue project, each with a key,
// and an API server on the real store.
func integrationHarness(t *testing.T) (*harness, *pgxpool.Pool, *store.Store, *projects.Cache) {
	_, url := integration(t)
	return integrationHarnessWith(t, url)
}

func integrationHarnessWith(t *testing.T, url string) (*harness, *pgxpool.Pool, *store.Store, *projects.Cache) {
	admin, _ := integration(t)
	ctx := context.Background()
	_, err := admin.Exec(ctx, `
		insert into organizations (id, name, slug) values (1, 'Sandbox', 'sandbox');
		insert into projects (id, organization_id, name, slug, platform, allowed_origins) values
			(1, 1, 'Laravel', 'laravel', 'laravel', '{}'),
			(2, 1, 'Vue', 'vue', 'javascript', '{http://127.0.0.1:4173}');
		insert into project_keys (project_id, public_key, label) values
			(1, '`+keyA+`', 'test'), (2, '`+keyB+`', 'test');
		-- Explicit ids leave the sequences behind: rows created later by apps/web need them ahead.
		select setval('organizations_id_seq', 100), setval('projects_id_seq', 100);`)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}

	// The production rules on old rows hold here too: fixtures come moved to
	// now (readFile).
	cfg := testConfig()
	h := newHarness(t, cfg, db, keySource{})
	keys := h.srv.keys
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	return h, admin, db, keys
}

func query[T any](t *testing.T, admin *pgxpool.Pool, sql string) T {
	t.Helper()
	var v T
	if err := admin.QueryRow(context.Background(), sql).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// sendFixtures posts every promoted envelope of an SDK to a project.
func sendFixtures(t *testing.T, h *harness, sdk string, project int64, key string) {
	t.Helper()
	for _, f := range fixtureFiles(t, sdk) {
		if got := h.do(t, request{project: project, key: key, body: readFile(t, f)}).StatusCode; got != 200 {
			t.Fatalf("%s: status %d", filepath.Base(f), got)
		}
	}
	h.buf.Flush(context.Background())
}

func TestIntegrationFixturesBecomeIssues(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	sendFixtures(t, h, "sentry.php.laravel", 1, keyA)
	sendFixtures(t, h, "sentry.javascript.vue", 2, keyB)
	if d := h.buf.Dropped.Load(); d != 0 {
		t.Fatalf("%d events dropped", d)
	}

	// 7 Laravel events (the failing queue job and the failing scheduled command add one each) and 2 Vue events.
	if n := query[int64](t, admin, `select count(*) from events where project_id = 1`); n != 7 {
		t.Errorf("Laravel events: %d, want 7", n)
	}
	if n := query[int64](t, admin, `select count(*) from events where project_id = 2`); n != 2 {
		t.Errorf("Vue events: %d, want 2", n)
	}
	if n := query[int64](t, admin, `select count(*) from issues where project_id = 1`); n != 7 {
		t.Errorf("Laravel issues: %d, want 7", n)
	}
	if n := query[int64](t, admin, `select count(*) from issues where project_id = 2`); n != 2 {
		t.Errorf("Vue issues: %d, want 2", n)
	}
	if n := query[int64](t, admin, `select count(*) from issue_activity where kind = 'new'`); n != 9 {
		t.Errorf("new issues in the outbox: %d, want 9", n)
	}
	if parts := query[string](t, admin, `select fingerprint_parts::text from issues where title like 'UnexpectedValueException%'`); parts != `["sandbox", "custom-fingerprint"]` {
		t.Errorf("custom fingerprint parts: %s", parts)
	}
	if n := query[int64](t, admin, `select count(*) from events e join issues i using (project_id, fingerprint)`); n != 9 {
		t.Errorf("events joined to their issue: %d, want 9", n)
	}

	// Client reports: before_send from Laravel, sample_rate from Vue.
	if q := query[int64](t, admin, `select coalesce(sum(quantity), 0) from client_outcomes where project_id = 1 and reason = 'before_send' and category = 'error'`); q != 1 {
		t.Errorf("Laravel before_send/error: %d, want 1", q)
	}
	if q := query[int64](t, admin, `select coalesce(sum(quantity), 0) from client_outcomes where project_id = 2 and reason = 'sample_rate' and category = 'transaction'`); q < 1 {
		t.Errorf("Vue sample_rate/transaction: %d", q)
	}

	// SDK retries: the same envelopes again change nothing.
	sendFixtures(t, h, "sentry.php.laravel", 1, keyA)
	sendFixtures(t, h, "sentry.javascript.vue", 2, keyB)
	if n := query[int64](t, admin, `select count(*) from events`); n != 9 {
		t.Errorf("events after resending: %d, want 9", n)
	}
	if n := query[int64](t, admin, `select sum(times_seen) from issues`); n != 9 {
		t.Errorf("times_seen after resending: %d, want 9", n)
	}
	if n := query[int64](t, admin, `select count(*) from issue_activity`); n != 9 {
		t.Errorf("outbox after resending: %d, want 9", n)
	}
}

func TestIntegrationResolvedIssueRegresses(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	file := filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", "unhandled-exception-event.envelope")
	body := readFile(t, file)
	if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(context.Background())
	if _, err := admin.Exec(context.Background(), `update issues set status = 'resolved'`); err != nil {
		t.Fatal(err)
	}

	// The same error again, as a new event.
	again := bytes.Replace(body, []byte(fixtureEventID(t)), []byte(fixtureEventID(t)[:31]+"9"), 1)
	if bytes.Equal(again, body) {
		t.Fatal("event id not found in the fixture")
	}
	if got := h.do(t, request{key: keyA, body: again}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(context.Background())

	if s := query[string](t, admin, `select status || ' ' || times_seen from issues`); s != "unresolved 2" {
		t.Errorf("issue after the new event: %s, want unresolved 2", s)
	}
	if kinds := query[string](t, admin, `select string_agg(kind, ',' order by id) from issue_activity`); kinds != "new,regressed" {
		t.Errorf("outbox: %s, want new,regressed", kinds)
	}
}

func TestIntegrationKeys(t *testing.T) {
	h, admin, db, keys := integrationHarness(t)
	body := eventEnvelope(simpleEvent)
	if got := h.do(t, request{project: 1, key: keyB, body: body}).StatusCode; got != 403 {
		t.Errorf("key of another project: %d, want 403", got)
	}

	if _, err := admin.Exec(context.Background(), `update project_keys set revoked_at = now() where public_key = $1`, keyA); err != nil {
		t.Fatal(err)
	}
	if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 200 {
		t.Errorf("revoked key before the refresh: %d, want 200", got)
	}
	if err := keys.Load(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 403 {
		t.Errorf("revoked key after the refresh: %d, want 403", got)
	}
}

func TestIntegrationCORS(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	body := eventEnvelope(simpleEvent)
	resp := h.do(t, request{project: 2, key: keyB, body: body, header: map[string]string{"Origin": "http://127.0.0.1:4173"}})
	if got := resp.Header.Get("Access-Control-Allow-Origin"); resp.StatusCode != 200 || got != "http://127.0.0.1:4173" {
		t.Errorf("allowed origin: %d, %q", resp.StatusCode, got)
	}
	h.buf.Flush(context.Background())
	if _, err := admin.Exec(context.Background(), `truncate events`); err != nil {
		t.Fatal(err)
	}

	// A simple request (POST text/plain, no preflight) from a page on another site.
	other := eventEnvelope(`{"event_id":"33333333333333333333333333333333","message":"from evil"}`)
	resp = h.do(t, request{project: 2, key: keyB, body: other,
		header: map[string]string{"Origin": "https://evil.example.com", "Content-Type": "text/plain;charset=UTF-8"}})
	if resp.StatusCode != 403 || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("other origin: %d, %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}
	pre := h.do(t, request{project: 2, method: http.MethodOptions, header: map[string]string{"Origin": "https://evil.example.com"}})
	if pre.StatusCode != 403 {
		t.Errorf("preflight from another origin: %d, want 403", pre.StatusCode)
	}
	h.buf.Flush(context.Background())
	if n := query[int64](t, admin, `select count(*) from events`); n != 0 {
		t.Errorf("%d events stored from a refused origin", n)
	}
}

// TestIntegrationIngestGrants checks that ronda_ingest has exactly the
// privileges of docs/architecture.md, "Infrastructure".
func TestIntegrationIngestGrants(t *testing.T) {
	admin, _ := integration(t)
	rows, err := admin.Query(context.Background(), `
		select privilege_type || ' ' || table_name || coalesce('.' || column_name, '')
		from (
			select privilege_type, table_name, column_name from information_schema.column_privileges
			where grantee = 'ronda_ingest' and table_schema = 'public'
			  and (table_schema, table_name, privilege_type) not in (
				select table_schema, table_name, privilege_type from information_schema.table_privileges
				where grantee = 'ronda_ingest')
			union all
			select privilege_type, table_name, null from information_schema.table_privileges
			where grantee = 'ronda_ingest' and table_schema = 'public'
			union all
			select 'USAGE', object_name, null from information_schema.usage_privileges
			where grantee = 'ronda_ingest' and object_type = 'SEQUENCE'
		) p order by 1`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := readmeGrants(t)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("ronda_ingest grants differ from apps/ingest/README.md.\n got: %s\nwant: %s", strings.Join(got, "\n      "), strings.Join(want, "\n      "))
	}

	// Database and schema privileges, as the README describes them.
	if !query[bool](t, admin, `select has_database_privilege('ronda_ingest', current_database(), 'CONNECT, TEMPORARY')
		and not has_database_privilege('ronda_ingest', current_database(), 'CREATE')
		and has_schema_privilege('ronda_ingest', 'public', 'USAGE')
		and not has_schema_privilege('ronda_ingest', 'public', 'CREATE')`) {
		t.Error("ronda_ingest database or schema privileges differ from the README")
	}
}

// readmeGrants reads the permission table of apps/ingest/README.md, where
// "SELECT issues.(id, status)" stands for one grant per column.
func readmeGrants(t *testing.T) []string {
	t.Helper()
	data := readFile(t, filepath.Join("..", "..", "README.md"))
	row := regexp.MustCompile("(?m)^\\| `([A-Z]+) ([a-z_]+)(?:\\.\\(([a-z_, ]+)\\)|\\.([a-z_]+))?` \\|")
	var grants []string
	for _, m := range row.FindAllStringSubmatch(string(data), -1) {
		priv, table, cols := m[1], m[2], m[3]+m[4]
		if cols == "" {
			grants = append(grants, priv+" "+table)
			continue
		}
		for c := range strings.SplitSeq(cols, ",") {
			grants = append(grants, priv+" "+table+"."+strings.TrimSpace(c))
		}
	}
	if len(grants) < 10 {
		t.Fatalf("found only %d grants in the README table", len(grants))
	}
	return grants
}

func TestIntegrationFreshSchemaHasHypertablesAndPolicies(t *testing.T) {
	admin, _ := integration(t)
	got := query[string](t, admin, `
		select string_agg(x, ', ' order by x) from (
			select hypertable_name || ' ' || d.time_interval::text || coalesce(' compressed', '') as x
			from timescaledb_information.dimensions d
			join timescaledb_information.hypertables h using (hypertable_schema, hypertable_name)
			where h.compression_enabled
			union all
			select hypertable_name || ' ' || d.time_interval::text
			from timescaledb_information.dimensions d
			join timescaledb_information.hypertables h using (hypertable_schema, hypertable_name)
			where not h.compression_enabled
			union all
			select proc_name || ' ' || hypertable_name || ' ' || coalesce(config->>'compress_after', config->>'drop_after', config->>'start_offset')
			from timescaledb_information.jobs where hypertable_name is not null
		) s`)
	want := "check_ins 1 day compressed, client_outcomes 7 days, events 1 day compressed, logs 1 day compressed, " +
		"policy_compression check_ins 1 day, policy_compression events 1 day, policy_compression issue_counts_1h 7 days, policy_compression issue_counts_1m 2 days, " +
		"policy_compression job_stats_1d 7 days, policy_compression job_stats_1h 7 days, policy_compression job_stats_1m 2 days, policy_compression log_counts_1m 2 days, " +
		"policy_compression logs 1 day, policy_compression query_repeats 1 day, policy_compression session_stats_1d 7 days, policy_compression session_stats_1h 7 days, " +
		"policy_compression session_stats_1m 2 days, policy_compression session_updates 1 day, policy_compression span_stats_1d 7 days, policy_compression span_stats_1h 7 days, " +
		"policy_compression span_stats_1m 2 days, policy_compression spans 1 day, policy_compression transaction_stats_1d 7 days, policy_compression transaction_stats_1h 7 days, " +
		"policy_compression transaction_stats_1m 2 days, policy_compression transactions 1 day, policy_refresh_continuous_aggregate issue_counts_1h 3 days, policy_refresh_continuous_aggregate issue_counts_1m 25:00:00, " +
		"policy_refresh_continuous_aggregate job_stats_1d 3 days, policy_refresh_continuous_aggregate job_stats_1h 3 days, policy_refresh_continuous_aggregate job_stats_1m 25:00:00, policy_refresh_continuous_aggregate log_counts_1m 25:00:00, " +
		"policy_refresh_continuous_aggregate session_stats_1d 3 days, policy_refresh_continuous_aggregate session_stats_1h 3 days, policy_refresh_continuous_aggregate session_stats_1m 25:00:00, policy_refresh_continuous_aggregate span_stats_1d 3 days, " +
		"policy_refresh_continuous_aggregate span_stats_1h 3 days, policy_refresh_continuous_aggregate span_stats_1m 25:00:00, policy_refresh_continuous_aggregate transaction_stats_1d 3 days, policy_refresh_continuous_aggregate transaction_stats_1h 3 days, " +
		"policy_refresh_continuous_aggregate transaction_stats_1m 25:00:00, policy_retention check_ins 30 days, policy_retention client_outcomes 30 days, policy_retention events 30 days, " +
		"policy_retention issue_counts_1h 395 days, policy_retention issue_counts_1m 30 days, policy_retention job_stats_1d 395 days, policy_retention job_stats_1h 395 days, " +
		"policy_retention job_stats_1m 30 days, policy_retention log_counts_1m 30 days, policy_retention logs 30 days, policy_retention query_repeats 30 days, " +
		"policy_retention session_stats_1d 395 days, policy_retention session_stats_1h 395 days, policy_retention session_stats_1m 30 days, policy_retention session_updates 30 days, " +
		"policy_retention span_stats_1d 395 days, policy_retention span_stats_1h 395 days, policy_retention span_stats_1m 30 days, policy_retention spans 7 days, " +
		"policy_retention transaction_stats_1d 395 days, policy_retention transaction_stats_1h 395 days, policy_retention transaction_stats_1m 30 days, policy_retention transactions 30 days, " +
		"query_repeats 1 day compressed, session_updates 1 day compressed, spans 1 day compressed, transactions 1 day compressed"
	if got != want {
		t.Errorf("after migrate:fresh:\n got %s\nwant %s", got, want)
	}
	if n := query[int64](t, admin, `
		select count(*) from information_schema.columns
		where table_schema = 'public' and data_type = 'timestamp without time zone'
		  and table_name in ('users', 'organizations', 'organization_user', 'projects', 'project_keys',
		                     'issues', 'issue_activity', 'events', 'client_outcomes', 'monitors', 'monitor_activity', 'check_ins', 'logs')`); n != 0 {
		t.Errorf("%d application columns are timestamp without time zone", n)
	}
}

// The ingest connection no longer pins a session time zone: the stored
// moments must not depend on it.
func TestIntegrationTimestampsIgnoreTheSessionTimeZone(t *testing.T) {
	_, ingest := integration(t)
	u, _ := url.Parse(ingest)
	q := u.Query()
	q.Set("timezone", "Pacific/Auckland")
	u.RawQuery = q.Encode()

	h, admin, _, _ := integrationHarnessWith(t, u.String())
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	sendBody(t, h, lateEvent(t, "c8", at))

	// The event's own timestamp, at.5.
	want := at.UTC().Format("2006-01-02 15:04:05") + ".500000"
	if ts := query[string](t, admin, `select to_char(ts at time zone 'UTC', 'YYYY-MM-DD HH24:MI:SS.US') from events`); ts != want {
		t.Errorf("events.ts = %s UTC, want %s", ts, want)
	}
	if !query[bool](t, admin, `select i.first_seen = e.ts and i.last_seen = e.ts from issues i join events e using (project_id, fingerprint)`) {
		t.Error("issue first_seen/last_seen differ from the event time")
	}
}

func TestIntegrationDuplicatesChangeNothing(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	file := filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", "unhandled-exception-event.envelope")
	body := readFile(t, file)
	send := func() {
		t.Helper()
		if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 200 {
			t.Fatal(got)
		}
		h.buf.Flush(context.Background())
	}
	issue := func() string {
		return query[string](t, admin, `select status || ' ' || times_seen || ' ' || last_seen || ' ' || updated_at from issues`)
	}

	send()
	before := issue()
	if _, err := admin.Exec(context.Background(), `update issues set status = 'resolved'`); err != nil {
		t.Fatal(err)
	}
	resolved := issue()

	send() // the same envelope: an SDK retry
	if n := query[int64](t, admin, `select count(*) from events`); n != 1 {
		t.Errorf("events after the retry: %d, want 1", n)
	}
	if got := issue(); got != resolved {
		t.Errorf("issue changed on a duplicate:\n before %s\n after  %s", resolved, got)
	}
	if kinds := query[string](t, admin, `select string_agg(kind, ',') from issue_activity`); kinds != "new" {
		t.Errorf("outbox after the retry: %s, want new", kinds)
	}
	if !strings.HasPrefix(before, "unresolved 1 ") {
		t.Errorf("issue after the first event: %s", before)
	}
}

// If any step of the batch fails, the events insert, the regression and the
// issue upsert roll back together.
func TestIntegrationBatchIsOneTransaction(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	ctx := context.Background()
	file := filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", "unhandled-exception-event.envelope")
	body := readFile(t, file)
	if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(ctx)
	if _, err := admin.Exec(ctx, `update issues set status = 'resolved'`); err != nil {
		t.Fatal(err)
	}

	// The upsert, the last statement touching issues, now fails for lack of a grant.
	if _, err := admin.Exec(ctx, `revoke update (times_seen) on issues from ronda_ingest`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(context.Background(), `grant update (times_seen) on issues to ronda_ingest`) })

	again := bytes.Replace(body, []byte(fixtureEventID(t)), []byte(fixtureEventID(t)[:31]+"a"), 1)
	if got := h.do(t, request{key: keyA, body: again}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(ctx)

	if d := h.buf.Dropped.Load(); d != 1 {
		t.Fatalf("dropped %d events, want the failed batch's 1", d)
	}
	if n := query[int64](t, admin, `select count(*) from events`); n != 1 {
		t.Errorf("events: %d, want 1: the insert must roll back with the upsert", n)
	}
	if s := query[string](t, admin, `select status || ' ' || times_seen from issues`); s != "resolved 1" {
		t.Errorf("issue: %s, want resolved 1: the regression must roll back too", s)
	}
	if kinds := query[string](t, admin, `select string_agg(kind, ',') from issue_activity`); kinds != "new" {
		t.Errorf("outbox: %s, want new", kinds)
	}
}

func TestIntegrationContentEncodings(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	file := filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", "unhandled-exception-event.envelope")
	body := readFile(t, file)
	for i, enc := range []string{"gzip", "deflate", "br", "zstd"} {
		// A distinct event id per encoding, so each one is a new event.
		id := []byte("eed64f439ef8442c94686461f5bff4d" + strconv.Itoa(i))
		event := bytes.Replace(body, []byte(fixtureEventID(t)), id, 1)
		if got := h.do(t, request{key: keyA, body: compress(t, enc, event), header: map[string]string{"Content-Encoding": enc}}).StatusCode; got != 200 {
			t.Errorf("%s: %d", enc, got)
		}
	}
	bomb := compress(t, "zstd", make([]byte, 200<<20))
	if got := h.do(t, request{key: keyA, body: bomb, header: map[string]string{"Content-Encoding": "zstd"}}).StatusCode; got != 413 {
		t.Errorf("zstd bomb: %d, want 413", got)
	}
	if got := h.do(t, request{key: keyA, body: body, header: map[string]string{"Content-Encoding": "lzma"}}).StatusCode; got != 415 {
		t.Errorf("unknown encoding: %d, want 415", got)
	}
	h.buf.Flush(context.Background())
	if n := query[int64](t, admin, `select count(*) from events`); n != 4 {
		t.Errorf("events: %d, want one per encoding", n)
	}
	if n := query[int64](t, admin, `select times_seen from issues`); n != 4 {
		t.Errorf("times_seen: %d, want 4", n)
	}
}

func TestIntegrationBackpressureHeaders(t *testing.T) {
	h, admin, db, keys := integrationHarness(t)
	ctx := context.Background()
	if _, err := admin.Exec(ctx, `update projects set errors_per_minute = 1 where id = 2`); err != nil {
		t.Fatal(err)
	}
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	body := eventEnvelope(simpleEvent)
	h.do(t, request{project: 2, key: keyB, body: body})
	resp := h.do(t, request{project: 2, key: keyB, body: body})
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "60" || resp.Header.Get("X-Sentry-Rate-Limits") != "60:error:project:project_rate_limit" {
		t.Errorf("429: %d, Retry-After %q, X-Sentry-Rate-Limits %q", resp.StatusCode, resp.Header.Get("Retry-After"), resp.Header.Get("X-Sentry-Rate-Limits"))
	}

	// The database refuses the write: the batch fails and ingest answers 503 until it recovers.
	if _, err := admin.Exec(ctx, `revoke insert on events from ronda_ingest`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(context.Background(), `grant insert on events to ronda_ingest`) })
	if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(ctx)
	resp = h.do(t, request{key: keyA, body: body})
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") == "" {
		t.Errorf("database unavailable: %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}

func TestIntegrationUnsupportedItemsAndReportsAreCounted(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	dir := filepath.Join("..", "..", "..", "..", "fixtures", "envelopes")
	sends := []request{
		{project: 1, key: keyA, body: readFile(t, filepath.Join(dir, "sentry.php.laravel", "4.31.0", "cache-transaction.envelope"))},
		{project: 1, key: keyA, body: readFile(t, filepath.Join(dir, "sentry.php.laravel", "4.31.0", "ignored-transaction-client_report.envelope"))},
		{project: 2, key: keyB, body: readFile(t, filepath.Join(dir, "sentry.javascript.vue", "11.23.0", "pageload-stream-span.envelope"))},
		// An item type ingest has never heard of, and a client report with names outside any list.
		{project: 2, key: keyB, body: []byte("{}\n{\"type\":\"hologram\"}\n{}\n{\"type\":\"client_report\"}\n" +
			`{"discarded_events":[{"category":"future_category","reason":"brand new reason","quantity":3}]}` + "\n")},
	}
	for i, r := range sends {
		if got := h.do(t, r).StatusCode; got != 200 {
			t.Fatalf("envelope %d: %d", i, got)
		}
	}
	h.buf.Flush(context.Background())

	got := query[string](t, admin, `
		select string_agg(x, ', ' order by x) from (
			select project_id || ' ' || category || ' ' || reason || ' ' || sum(quantity) as x
			from client_outcomes group by project_id, category, reason) o`)
	// Transactions and spans are stored: only the client reports and the
	// unknown item remain. Names outside the protocol's lists become "other".
	want := "1 span event_processor 5, 1 transaction event_processor 1, " +
		"2 other other 3, 2 other unsupported_item 1"
	if got != want {
		t.Errorf("client_outcomes:\n got %s\nwant %s", got, want)
	}
	if got := query[string](t, admin, `select (select count(*) from transactions) || ' ' || (select count(*) from spans)`); got != "2 28" {
		t.Errorf("transactions and spans: %s, want 2 28 (16 Laravel spans, 12 Vue spans below their segment)", got)
	}
	if n := query[int64](t, admin, `select count(*) from events`); n != 0 {
		t.Errorf("%d events stored from unsupported items", n)
	}
}

func TestIntegrationDroppedBatchesShowInMetrics(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	if _, err := admin.Exec(context.Background(), `revoke insert on events from ronda_ingest`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(context.Background(), `grant insert on events to ronda_ingest`) })

	for _, id := range []string{"44444444444444444444444444444441", "44444444444444444444444444444442"} {
		if got := h.do(t, request{key: keyA, body: eventEnvelope(`{"event_id":"` + id + `","message":"lost"}`)}).StatusCode; got != 200 {
			t.Fatal(got)
		}
	}
	h.buf.Flush(context.Background())

	resp, err := http.Get(h.url + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	for _, line := range []string{"ronda_ingest_events_dropped_total 2", "ronda_ingest_batches_dropped_total 1", "ronda_ingest_events_written_total 0"} {
		if !strings.Contains(string(body), line+"\n") {
			t.Errorf("/metrics lacks %q:\n%s", line, body)
		}
	}
}

// laravelEvent is the unhandled exception fixture with its event id ending
// in last and, when env is not empty, that JSON value as its environment.
func laravelEvent(t *testing.T, last, env string) []byte {
	t.Helper()
	file := filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", "unhandled-exception-event.envelope")
	body := bytes.Replace(readFile(t, file), []byte(fixtureEventID(t)), []byte(fixtureEventID(t)[:30]+last), 1)
	if env != "" {
		body = bytes.ReplaceAll(body, []byte(`"environment":"sandbox"`), []byte(`"environment":`+env))
	}
	return body
}

func sendBody(t *testing.T, h *harness, body []byte) {
	t.Helper()
	if got := h.do(t, request{key: keyA, body: body}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(context.Background())
}

func environments(t *testing.T, admin *pgxpool.Pool) string {
	t.Helper()
	return query[string](t, admin, `select coalesce(string_agg(environment || '=' || times_seen
		|| case when first_seen <= last_seen then '' else ' (first after last)' end, ',' order by environment), '')
		from issue_environments`)
}

func TestIntegrationIssueEnvironments(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	sendBody(t, h, laravelEvent(t, "c8", ""))
	sendBody(t, h, laravelEvent(t, "d1", `"production"`))
	sendBody(t, h, laravelEvent(t, "d2", `"production"`))
	sendBody(t, h, laravelEvent(t, "d3", "null"))

	if n := query[int64](t, admin, `select count(*) from issues`); n != 1 {
		t.Fatalf("issues: %d, want 1", n)
	}
	if got := environments(t, admin); got != "=1,production=2,sandbox=1" {
		t.Errorf("issue_environments: %s, want =1,production=2,sandbox=1", got)
	}
	if n := query[int64](t, admin, `select times_seen from issues`); n != 4 {
		t.Errorf("times_seen: %d, want the sum of the environments, 4", n)
	}

	// SDK retries of the same events change no count.
	sendBody(t, h, laravelEvent(t, "d1", `"production"`))
	sendBody(t, h, laravelEvent(t, "c8", ""))
	if got := environments(t, admin); got != "=1,production=2,sandbox=1" {
		t.Errorf("issue_environments after retries: %s", got)
	}
}

func TestIntegrationRegressionRespectsResolvedAt(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	ctx := context.Background()
	// Explicit timestamps: the fixture's own is more than LateAfter old.
	sendBody(t, h, lateEvent(t, "c8", time.Now().Add(-3*time.Hour)))

	// Resolved after the events now arriving: a late event leaves it resolved.
	if _, err := admin.Exec(ctx, `update issues set status = 'resolved', resolved_at = (select max(ts) from events) + interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	sendBody(t, h, lateEvent(t, "e1", time.Now().Add(-3*time.Hour)))
	if s := query[string](t, admin, `select status || ' ' || times_seen || ' ' || (resolved_at is not null) || ' ' || (regressed_at is null) from issues`); s != "resolved 2 true true" {
		t.Errorf("issue after an event older than its resolution: %s, want resolved 2 true true", s)
	}

	// Resolved before the next event: that one reopens it.
	if _, err := admin.Exec(ctx, `update issues set resolved_at = (select min(ts) from events) - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	sendBody(t, h, lateEvent(t, "e2", time.Now().Add(-time.Hour)))
	if s := query[string](t, admin, `select status || ' ' || times_seen || ' ' || (resolved_at is null) || ' ' || (regressed_at is not null) from issues`); s != "unresolved 3 true true" {
		t.Errorf("issue after a newer event: %s, want unresolved 3 true true", s)
	}
	if kinds := query[string](t, admin, `select string_agg(kind || ' ' || environments::text, ',' order by id) from issue_activity`); kinds != `new {sandbox},regressed {sandbox}` {
		t.Errorf("outbox: %s, want new and regressed in sandbox", kinds)
	}
}

func TestIntegrationOutboxCarriesTheEnvironments(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	for _, b := range [][]byte{laravelEvent(t, "c8", `"production"`), laravelEvent(t, "c9", `"staging"`), laravelEvent(t, "ca", "null")} {
		if got := h.do(t, request{key: keyA, body: b}).StatusCode; got != 200 {
			t.Fatal(got)
		}
	}
	h.buf.Flush(context.Background())
	if got := query[string](t, admin, `select kind || ' ' || environments::text from issue_activity`); got != `new {"",production,staging}` {
		t.Errorf("outbox: %s", got)
	}
}

// A failed batch leaves no per-environment counts behind.
func TestIntegrationFailedBatchLeavesNoEnvironments(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	ctx := context.Background()
	sendBody(t, h, laravelEvent(t, "c8", ""))

	if _, err := admin.Exec(ctx, `revoke update (times_seen) on issue_environments from ronda_ingest`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec(context.Background(), `grant update (times_seen) on issue_environments to ronda_ingest`)
	})

	// A new environment and an existing one in the same batch: the upsert on the existing one fails.
	for _, b := range [][]byte{laravelEvent(t, "f1", `"production"`), laravelEvent(t, "f2", "")} {
		if got := h.do(t, request{key: keyA, body: b}).StatusCode; got != 200 {
			t.Fatal(got)
		}
	}
	h.buf.Flush(ctx)

	if d := h.buf.Dropped.Load(); d != 2 {
		t.Fatalf("dropped %d events, want the failed batch's 2", d)
	}
	if got := environments(t, admin); got != "sandbox=1" {
		t.Errorf("issue_environments: %s, want sandbox=1", got)
	}
	if s := query[string](t, admin, `select count(*) || ' ' || (select times_seen from issues) from events`); s != "1 1" {
		t.Errorf("events and times_seen: %s, want 1 1", s)
	}
}

const mailpit = "http://127.0.0.1:8025"

// runWeb runs a command of apps/web against the integration database.
func runWeb(t *testing.T, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("go", append([]string{"run", "."}, args...)...)
	cmd.Dir = filepath.Join("..", "..", "..", "web")
	cmd.Env = append(append(os.Environ(), "DATABASE_URL="+adminURL), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return string(out)
}

// End to end: a fixture through ingest, its outbox line through the web
// worker's alert run, and the email through SMTP into Mailpit. Skipped when
// Mailpit isn't running (docker compose -f deploy/compose.dev.yml up -d).
func TestIntegrationNewIssueAlertReachesMailpit(t *testing.T) {
	if res, err := http.Get(mailpit + "/api/v1/info"); err != nil {
		t.Skip("Mailpit is not running on " + mailpit)
	} else {
		res.Body.Close()
	}
	h, admin, db, keys := integrationHarness(t)
	ctx := context.Background()
	email := fmt.Sprintf("e2e-%d@example.com", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `insert into users (name, email, password, created_at, updated_at) values ('E2E', $1, 'x', now(), now())`, email); err != nil {
		t.Fatal(err)
	}

	// The organization and project through the dashboard's own code: they get the default channel and rule.
	out := runWeb(t, nil, "ronda:project:create", "--org=E2E", "--owner="+email, "--project=Shop", "--platform=laravel")
	dsn := regexp.MustCompile(`http://([0-9a-f]{32})@[^/]+/(\d+)`).FindStringSubmatch(out)
	if dsn == nil {
		t.Fatalf("no DSN in:\n%s", out)
	}
	project, _ := strconv.ParseInt(dsn[2], 10, 64)
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := h.do(t, request{project: project, key: dsn[1], body: laravelEvent(t, "c8", `"production"`)}).StatusCode; got != 200 {
		t.Fatalf("status %d", got)
	}
	h.buf.Flush(ctx)
	if n := query[int64](t, admin, `select count(*) from issue_activity`); n != 1 {
		t.Fatalf("outbox lines: %d", n)
	}

	runWeb(t, []string{"MAIL_MAILER=smtp", "MAIL_HOST=127.0.0.1", "MAIL_PORT=1025", "MAIL_ENCRYPTION=none", "MAIL_FROM_ADDRESS=ronda@ronda.test", "APP_URL=http://ronda.test"}, "ronda:alerts:run")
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
	if found.Messages[0].Subject != "[Ronda] New issue in Shop" {
		t.Errorf("subject = %q", found.Messages[0].Subject)
	}
	var message struct{ Text string }
	res, err = http.Get(mailpit + "/api/v1/message/" + found.Messages[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	json.NewDecoder(res.Body).Decode(&message)
	for _, want := range []string{"RuntimeException: Sandbox unhandled exception", "http://ronda.test/orgs/e2e/projects/shop/issues/", "production"} {
		if !strings.Contains(message.Text, want) {
			t.Errorf("the email doesn't contain %q:\n%s", want, message.Text)
		}
	}
}

// fixtureEventID is the event_id of the unhandled exception fixture, in its
// envelope header: tests derive other events from it.
func fixtureEventID(t *testing.T) string {
	t.Helper()
	file := filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", "unhandled-exception-event.envelope")
	header, _, _ := bytes.Cut(readFile(t, file), []byte("\n"))
	var h struct {
		EventID string `json:"event_id"`
	}
	if err := json.Unmarshal(header, &h); err != nil || len(h.EventID) != 32 {
		t.Fatalf("no event_id in the fixture header: %v", err)
	}
	return h.EventID
}

// Each issue keeps its latest event past the events retention, rewritten at
// most once an hour; an older event, arriving late, never replaces it.
func TestIntegrationIssueKeepsItsLatestEvent(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	now := time.Now()
	kept := func() string {
		return query[string](t, admin, `select k.event_id::text from issue_last_events k join issues i on i.id = k.issue_id`)
	}
	event := func(at time.Time) string {
		return query[string](t, admin, `select event_id::text from events where ts = to_timestamp(`+strconv.FormatInt(at.Unix(), 10)+`.5)`)
	}

	sendBody(t, h, lateEvent(t, "c8", now.Add(-3*time.Hour)))
	first := kept()
	if first != event(now.Add(-3*time.Hour)) {
		t.Fatalf("kept event %q, want the issue's only one", first)
	}
	sendBody(t, h, lateEvent(t, "c9", now.Add(-150*time.Minute)))
	if got := kept(); got != first {
		t.Errorf("an event 30 minutes newer replaced the kept one: %s", got)
	}
	sendBody(t, h, lateEvent(t, "ca", now.Add(-30*time.Minute)))
	latest := kept()
	if latest != event(now.Add(-30*time.Minute)) {
		t.Errorf("kept event %q, want the one more than an hour newer", latest)
	}
	sendBody(t, h, lateEvent(t, "cb", now.Add(-2*time.Hour)))
	if got := kept(); got != latest {
		t.Errorf("an older event replaced the kept one: %s", got)
	}
	if got := query[string](t, admin, `select count(*) || ' ' || bool_and(k.payload = e.payload)
		from issue_last_events k join events e on e.event_id = k.event_id`); got != "1 true" {
		t.Errorf("kept rows and payloads: %s, want one row with its event's payload", got)
	}
}

// Past MaxKeptEvents, counted at key reload, a new issue keeps no event; an
// issue that has one still updates it. A payload over MaxKeptBytes is never kept.
func TestIntegrationKeptEventsAreCappedPerProject(t *testing.T) {
	h, admin, db, keys := integrationHarness(t)
	ctx := context.Background()
	for _, sql := range []string{
		`insert into issues (id, project_id, fingerprint, fingerprint_parts, title, culprit, level, platform, first_seen, last_seen, times_seen, created_at, updated_at)
		select 100000 + n, 1, md5(n::text), '[]', 'filler', '', 'error', 'php', now(), now(), 1, now(), now() from generate_series(1, $1) n`,
		`insert into issue_last_events (issue_id, project_id, event_id, ts, received_at, level, platform, payload)
		select 100000 + n, 1, gen_random_uuid(), now(), now(), 'error', 'php', '{}' from generate_series(1, $1) n`,
	} {
		if _, err := admin.Exec(ctx, sql, store.MaxKeptEvents); err != nil {
			t.Fatal(err)
		}
	}
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sendBody(t, h, lateEvent(t, "c8", now.Add(-3*time.Hour)))
	issue := query[int64](t, admin, `select id from issues where title <> 'filler'`)
	if n := query[int64](t, admin, `select count(*) from issue_last_events where issue_id = `+strconv.FormatInt(issue, 10)); n != 0 {
		t.Fatalf("a new issue over the cap kept its event")
	}

	// An issue with a kept event still replaces it.
	if _, err := admin.Exec(ctx, `insert into issue_last_events (issue_id, project_id, event_id, ts, received_at, level, platform, payload)
		select id, project_id, gen_random_uuid(), now() - interval '5 hours', now(), 'error', 'php', '{}' from issues where id = $1`, issue); err != nil {
		t.Fatal(err)
	}
	sendBody(t, h, lateEvent(t, "c9", now.Add(-time.Hour)))
	if got := query[string](t, admin, `select (payload <> '{}')::text from issue_last_events where issue_id = `+strconv.FormatInt(issue, 10)); got != "true" {
		t.Error("an issue over the cap did not update its kept event")
	}
}
