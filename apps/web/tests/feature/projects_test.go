package feature_test

import (
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"

	"app/actions"
	"app/jobs"
	"app/models"
	"app/tests"
)

func TestAdminsCreateProjectsWithAKeyAndSeeTheDSN(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	user := member(t, client, &org, models.Member)

	client.ActingAs(&user).Get("/orgs/acme/projects/create").AssertForbidden()
	client.ActingAs(&user).Post("/orgs/acme/projects", form("name", "Shop", "platform", "laravel")).AssertForbidden()
	client.ActingAs(&admin).Post("/orgs/acme/projects", form("name", "Shop", "platform", "cobol")).AssertInvalid("platform")

	client.ActingAs(&admin).Post("/orgs/acme/projects", form("name", "Shop", "platform", "laravel")).
		AssertRedirect("/orgs/acme/projects/shop")
	page := client.ActingAs(&user).Get("/orgs/acme/projects/shop").AssertOK().AssertProp("started", false)
	dsn := page.Prop[string]("dsn")
	if !strings.HasPrefix(dsn, "http://") || !strings.Contains(dsn, "@127.0.0.1:8090/") {
		t.Errorf("dsn = %q, want it on RONDA_INGEST_URL", dsn)
	}
	client.AssertDatabaseCount("project_keys", 1)
}

func TestProjectSettingsValidateOrigins(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	user := member(t, client, &org, models.Member)
	project(t, client, &org, "Web")
	settings := func(origins ...string) map[string][]string {
		f := form("name", "Web", "errors_per_minute", "500", "transactions_per_minute", "90000", "logs_per_minute", "70000", "n_plus_one_threshold", "8")
		f["allowed_origins[]"] = origins
		return f
	}

	client.ActingAs(&user).Put("/orgs/acme/projects/web", settings()).AssertForbidden()
	for _, bad := range []string{"https://app.example.com/path", "app.example.com", "ftp://x.example.com", "https://"} {
		client.ActingAs(&admin).Put("/orgs/acme/projects/web", settings(bad)).AssertInvalid("allowed_origins")
	}
	client.ActingAs(&admin).Put("/orgs/acme/projects/web", settings("https://App.example.com", "http://127.0.0.1:4173", "")).
		AssertRedirect("/orgs/acme/projects/web/settings")

	origins, err := db.SelectOne[string](client.Context(), `select array_to_string(allowed_origins, ',') from projects where slug = 'web'`)
	if err != nil {
		t.Fatal(err)
	}
	if origins != "http://127.0.0.1:4173,https://app.example.com" {
		t.Errorf("allowed_origins = %q", origins)
	}
	client.AssertDatabaseHas("projects", db.Values{"slug": "web", "errors_per_minute": 500, "transactions_per_minute": 90000,
		"logs_per_minute": 70000, "n_plus_one_threshold": 8})

	bad := settings()
	bad["n_plus_one_threshold"] = []string{"1"}
	client.ActingAs(&admin).Put("/orgs/acme/projects/web", bad).AssertInvalid("n_plus_one_threshold")
}

func TestKeysAreAddedAndRevokedByAdmins(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	key, err := actions.CreateKey(client.Context(), &p, "Default")
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/orgs/acme/projects/shop/keys/%d", key.ID)

	client.ActingAs(&user).Post("/orgs/acme/projects/shop/keys", form("label", "Mine")).AssertForbidden()
	client.ActingAs(&admin).Post("/orgs/acme/projects/shop/keys", form("label", "Frontend")).
		AssertRedirect("/orgs/acme/projects/shop/settings")
	client.AssertDatabaseCount("project_keys", 2)

	confirmed(client.NewBrowser(), &user).Delete(path).AssertForbidden()
	confirmed(client, &admin).Delete(path).AssertRedirect("/orgs/acme/projects/shop/settings")
	client.AssertDatabaseMissing("project_keys", db.Values{"id": key.ID, "revoked_at": nil})
}

func TestDeletingAProjectRevokesItsKeysAndQueuesTheDeletion(t *testing.T) {
	client := tests.New(t)
	queued := queuetest.New(client)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	p := project(t, client, &org, "Shop")
	if _, err := actions.CreateKey(client.Context(), &p, "Default"); err != nil {
		t.Fatal(err)
	}

	client.ActingAs(&admin).WithHeader("Referer", "http://example.com/orgs/acme/projects/shop/settings").
		Delete("/orgs/acme/projects/shop").AssertFlash("confirmPassword", true)
	queued.AssertNothingPushed()

	confirmed(client, &admin).Delete("/orgs/acme/projects/shop").AssertRedirect("/orgs/acme/projects")
	queued.AssertPushed(func(job queuetest.Job[jobs.DeleteProject]) bool { return job.Job.ProjectID == p.ID })
	client.AssertDatabaseHas("project_keys", db.Values{"project_id": p.ID})
	client.AssertDatabaseMissing("project_keys", db.Values{"project_id": p.ID, "revoked_at": nil})
	client.ActingAs(&admin).Get("/orgs/acme/projects/shop").AssertNotFound()
	client.ActingAs(&admin).Get("/orgs/acme/projects").AssertOK().AssertProp("projectList", []any{})
}

func TestTheDeletionJobEmptiesEventsAndIssues(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client)
	ctx := client.Context()
	org := organization(t, client, "Acme")
	doomed := project(t, client, &org, "Doomed")
	kept := project(t, client, &org, "Kept")
	for _, p := range []models.Project{doomed, kept} {
		if _, err := db.Exec(ctx, `
			insert into events (ts, received_at, project_id, event_id, fingerprint, level, platform, title, culprit, payload)
			values (now(), now(), ?, gen_random_uuid(), 'f', 'error', 'php', 't', 'c', '{}')`, p.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `insert into client_outcomes (bucket, project_id, source, category, reason, quantity)
			values (now(), ?, 'sdk', 'error', 'x', 1)`, p.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `
			insert into issues (project_id, fingerprint, fingerprint_parts, title, culprit, level, platform, first_seen, last_seen, times_seen)
			values (?, 'f', '[]', 't', 'c', 'error', 'php', now(), now(), 1)`, p.ID); err != nil {
			t.Fatal(err)
		}
		for _, sql := range []string{
			`insert into issue_environments (issue_id, environment, first_seen, last_seen, times_seen)
			 select id, '', now(), now(), 1 from issues where project_id = ?`,
			`insert into issue_history (issue_id, action) select id, 'resolved' from issues where project_id = ?`,
			`insert into transactions (ts, received_at, project_id, trace_id, segment_id, name, op, duration_ms, sample_rate, payload)
			 values (now(), now(), ?, gen_random_uuid(), 1, '/', 'http.server', 10, 1, '{}')`,
			`insert into spans (ts, project_id, trace_id, segment_id, span_id, op, group_hash, duration_ms, sample_rate)
			 values (now(), ?, gen_random_uuid(), 1, 2, 'db', 3, 5, 1)`,
			`insert into span_groups (project_id, group_hash, op, description, first_seen) values (?, 3, 'db', 'select ?', now())`,
			`insert into query_repeats (ts, project_id, segment_op, segment_name, trace_id, segment_id, group_hash, repeats, total_duration_ms, sample_rate)
			 values (now(), ?, 'http.server', '/', gen_random_uuid(), 1, 3, 6, 30, 1)`,
			`insert into monitors (project_id, slug) values (?, 'nightly')`,
			`insert into monitor_activity (monitor_id, kind, state, previous_state) select id, 'monitor_missed', 'missed', 'ok' from monitors where project_id = ?`,
			`insert into check_ins (ts, project_id, monitor_id, check_in_id, status) select now(), project_id, id, gen_random_uuid(), 'ok' from monitors where project_id = ?`,
			`insert into logs (id, ts, project_id, level, body) values (gen_random_uuid(), now(), ?, 'info', 'hello')`,
		} {
			if _, err := db.Exec(ctx, sql, p.ID); err != nil {
				t.Fatal(err)
			}
		}
	}

	// A bucket materialized long ago, outside any refresh window.
	for _, p := range []models.Project{doomed, kept} {
		if _, err := db.Exec(ctx, `
			insert into `+materialization(t, client, "transaction_stats_1h")+` (bucket, project_id, op, name, weighted_count, count, errors,
				status_2xx, status_3xx, status_4xx, status_5xx, duration_sum, durations)
			select now() - interval '200 days', ?, 'http.server', '/secret-route', 1, 1, 0, 1, 0, 0, 0, 10, uddsketch(200, 0.001, 10.0)`, p.ID); err != nil {
			t.Fatal(err)
		}
	}

	// Not requested: nothing happens.
	client.Attempt(jobs.DeleteProject{ProjectID: doomed.ID}).AssertSucceeded()
	client.AssertDatabaseHas("projects", db.Values{"id": doomed.ID})

	if err := actions.RequestProjectDeletion(ctx, &doomed); err != nil {
		t.Fatal(err)
	}
	client.Attempt(jobs.DeleteProject{ProjectID: doomed.ID}).AssertSucceeded()

	for _, table := range []string{"events", "client_outcomes", "issues", "transactions", "spans", "span_groups", "query_repeats",
		"monitors", "check_ins", "logs",
		"aggregates.transaction_stats_1m", "aggregates.span_stats_1m", "aggregates.issue_counts_1m", materialization(t, client, "transaction_stats_1h")} {
		client.AssertDatabaseMissing(table, db.Values{"project_id": doomed.ID})
		client.AssertDatabaseHas(table, db.Values{"project_id": kept.ID})
	}
	// Children of issues go with them, through their foreign keys.
	client.AssertDatabaseCount("issue_environments", 1)
	client.AssertDatabaseCount("issue_history", 1)
	client.AssertDatabaseCount("monitor_activity", 1)
	client.AssertDatabaseMissing("projects", db.Values{"id": doomed.ID})
	client.Attempt(jobs.DeleteProject{ProjectID: doomed.ID}).AssertSucceeded()
}

// materialization is the hypertable where a continuous aggregate keeps its
// materialized buckets.
func materialization(t *testing.T, client *laraveltest.Client, view string) string {
	t.Helper()
	table, err := db.SelectOne[string](client.Context(), `
		select format('%I.%I', materialization_hypertable_schema, materialization_hypertable_name)
		from timescaledb_information.continuous_aggregates where view_name = ?`, view)
	if err != nil {
		t.Fatal(err)
	}
	return table
}
