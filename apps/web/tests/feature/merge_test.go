package feature_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
	"app/telemetry"
	"app/tests"
)

func issueCount(t *testing.T, client interface{ Context() context.Context }, sql string, args ...any) int64 {
	t.Helper()
	n, err := db.SelectOne[int64](client.Context(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMergeIssues(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	now := client.Now()
	a := storeEvent(t, client, p.ID, "php/unhandled", now.Add(-3*time.Hour), "production")
	b := storeEvent(t, client, p.ID, "php/captured", now.Add(-2*time.Hour), "staging")
	storeEvent(t, client, p.ID, "php/captured", now.Add(-90*time.Minute), "production")
	c := storeEvent(t, client, p.ID, "php/message", now.Add(-time.Hour), "production")
	for _, s := range []storedEvent{a, b, c} {
		keepLatestEvent(t, client.Context(), p.ID, s.IssueID)
	}
	as := confirmed(client, &admin)
	issuePath := func(id int64) string { return fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", id) }

	// A member can't merge; an admin merges C into B, then B into A: a chain.
	confirmed(client, &user).Post("/orgs/acme/projects/shop/issues/merge", form("ids[]", fmt.Sprint(b.IssueID), "ids[]", fmt.Sprint(c.IssueID))).AssertForbidden()
	as.Post("/orgs/acme/projects/shop/issues/merge", form("ids[]", fmt.Sprint(c.IssueID), "ids[]", fmt.Sprint(b.IssueID))).AssertRedirect(issuePath(b.IssueID))
	as.Post("/orgs/acme/projects/shop/issues/merge", form("ids[]", fmt.Sprint(a.IssueID), "ids[]", fmt.Sprint(b.IssueID))).AssertRedirect(issuePath(a.IssueID))

	if n := issueCount(t, client, `select count(*) from issues where project_id = ?`, p.ID); n != 1 {
		t.Fatalf("%d issues left, want 1", n)
	}
	got, err := db.SelectOne[string](client.Context(), `select times_seen || ' ' || first_seen::text from issues where id = ?`, a.IssueID)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("4 %s", now.Add(-3*time.Hour).UTC().Format("2006-01-02 15:04:05")); got[:len(want)] != want {
		t.Errorf("A after the merges: %s, want times_seen 4 and A's first_seen", got)
	}
	if envs := issueCount(t, client, `select coalesce(sum(times_seen), 0) from issue_environments where issue_id = ? and environment = 'production'`, a.IssueID); envs != 3 {
		t.Errorf("production events of A: %d, want 3", envs)
	}
	if n := issueCount(t, client, `select count(*) from issue_aliases where project_id = ? and issue_id = ? and fingerprint in (?, ?)`, p.ID, a.IssueID, b.Fingerprint, c.Fingerprint); n != 2 {
		t.Errorf("aliases of A: %d, want B's and C's fingerprints", n)
	}
	if n := issueCount(t, client, `select count(*) from issue_history where issue_id = ? and action = 'merged'`, a.IssueID); n != 1 {
		t.Errorf("merged lines in A's history: %d", n)
	}
	as.Get(issuePath(b.IssueID)).AssertNotFound()
	as.Get(issuePath(c.IssueID)).AssertNotFound()
	// The newest kept event, C's, stays with A; B's and C's rows go with their issues.
	client.AssertDatabaseHas("issue_last_events", map[string]any{"issue_id": a.IssueID, "event_id": c.EventID})
	if n := issueCount(t, client, `select count(*) from issue_last_events where project_id = ?`, p.ID); n != 1 {
		t.Errorf("%d kept events left, want A's", n)
	}

	// A's page reads the events of every fingerprint: a new one with C's is its latest.
	if _, err := db.Exec(client.Context(), `insert into events (ts, received_at, project_id, event_id, fingerprint, level, platform, title, culprit, payload)
		values (?, ?, ?, gen_random_uuid(), ?, 'error', 'php', 'late', '', '{}')`, now.Add(-time.Minute), now, p.ID, c.Fingerprint); err != nil {
		t.Fatal(err)
	}
	page := as.Get(issuePath(a.IssueID)).AssertOK()
	if ev := page.Prop[telemetry.EventView]("event"); !ev.TS.Equal(now.Add(-time.Minute).Truncate(time.Microsecond)) {
		t.Errorf("A's latest event at %s, want the one with C's fingerprint", ev.TS)
	}
	if merged := page.Prop[[]telemetry.MergedFingerprint]("merged"); len(merged) != 2 {
		t.Errorf("merged fingerprints on A's page: %+v", merged)
	}
	// An issue reborn with C's fingerprint (an ingest batch racing the merge) merges into A again.
	reborn, err := db.SelectOne[int64](client.Context(), `insert into issues (project_id, fingerprint, fingerprint_parts, title, culprit, level, platform,
		first_seen, last_seen, times_seen, created_at, updated_at)
		values (?, ?, '[]', 'reborn', '', 'error', 'php', ?, ?, 1, now(), now()) returning id`, p.ID, c.Fingerprint, now, now)
	if err != nil {
		t.Fatal(err)
	}
	as.Post("/orgs/acme/projects/shop/issues/merge", form("ids[]", fmt.Sprint(a.IssueID), "ids[]", fmt.Sprint(reborn))).AssertRedirect(issuePath(a.IssueID))
	client.AssertDatabaseHas("issue_aliases", map[string]any{"project_id": p.ID, "fingerprint": c.Fingerprint, "issue_id": a.IssueID})
	client.AssertDatabaseHas("issues", map[string]any{"id": a.IssueID, "times_seen": 5})

	var first, latest string
	n := page.Prop[telemetry.Neighbors]("neighbors")
	first, latest = n.First, n.Latest
	if first == "" || latest == "" || first == latest {
		t.Errorf("navigation across the fingerprints: %+v", n)
	}
}

func TestMergeIssuesStaysInTheProject(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	p := project(t, client, &org, "Shop")
	other := project(t, client, &org, "Other")
	a := storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "production")
	x := storeEvent(t, client, other.ID, "php/captured", client.Now(), "production")

	confirmed(client, &admin).Post("/orgs/acme/projects/shop/issues/merge",
		form("ids[]", fmt.Sprint(a.IssueID), "ids[]", fmt.Sprint(x.IssueID))).AssertNotFound()
	client.AssertDatabaseHas("issues", map[string]any{"id": x.IssueID, "project_id": other.ID})
	client.AssertDatabaseCount("issue_aliases", 0)
	confirmed(client, &admin).Post("/orgs/acme/projects/shop/issues/merge", form("ids[]", fmt.Sprint(a.IssueID))).AssertInvalid("ids")
}
