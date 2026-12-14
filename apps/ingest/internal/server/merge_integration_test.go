package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Two merges that cross, A+B and B+C, run by two processes at once: the
// second waits for the first's locks, and either finds B gone and stops, or
// (B+C first) merges on as a chain; either way no alias points to a deleted
// issue and no fingerprint is left without one. Then an event with a merged fingerprint goes to the issue
// that absorbed it (docs/architecture.md, "Unione delle issue").
func TestIntegrationCrossingMergesAndAliasedEvents(t *testing.T) {
	h, admin, db, keys := integrationHarness(t)
	ctx := context.Background()
	email := fmt.Sprintf("merge-%d@example.com", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `insert into users (name, email, password, created_at, updated_at) values ('M', $1, 'x', now(), now())`, email); err != nil {
		t.Fatal(err)
	}
	out := runWeb(t, nil, "ronda:project:create", "--org=Merges", "--owner="+email, "--project=Shop", "--platform=laravel")
	dsn := regexp.MustCompile(`http://([0-9a-f]{32})@[^/]+/(\d+)`).FindStringSubmatch(out)
	project, _ := strconv.ParseInt(dsn[2], 10, 64)
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	const laravel = "../../../../fixtures/envelopes/sentry.php.laravel/4.31.0/"
	send(t, h, project, dsn[1], readFile(t, laravel+"capture-exception-event.envelope"))
	time.Sleep(10 * time.Millisecond)
	send(t, h, project, dsn[1], laravelEvent(t, "b1", ""))
	time.Sleep(10 * time.Millisecond)
	send(t, h, project, dsn[1], readFile(t, laravel+"capture-message-event.envelope"))
	ids := query[string](t, admin, `select string_agg(id::text, ',' order by first_seen) from issues where project_id = `+dsn[2])
	parts := strings.Split(ids, ",")
	if len(parts) != 3 {
		t.Fatalf("issues: %q, want 3", ids)
	}
	a, b, c := parts[0], parts[1], parts[2]

	bin := webBinary(t)
	// Both merges start while the issues are locked here, so they really wait on each other.
	hold, err := admin.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, `select id from issues where project_id = `+dsn[2]+` order by id for update`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make([]string, 2)
	for i, pair := range []string{a + "," + b, b + "," + c} {
		wg.Go(func() {
			cmd := exec.Command(bin, "ronda:issues:merge", "--project="+dsn[2], "--issues="+pair)
			cmd.Dir = filepath.Join("..", "..", "..", "web")
			cmd.Env = append(os.Environ(), "DATABASE_URL="+adminURL)
			o, err := cmd.CombinedOutput()
			results[i] = string(o)
			if err != nil {
				results[i] = "failed: " + results[i]
			}
		})
	}
	time.Sleep(2 * time.Second) // both processes started and waiting
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	failed := 0
	for _, r := range results {
		if strings.HasPrefix(r, "failed: ") {
			failed++
			if !strings.Contains(r, "not in the project") {
				t.Errorf("a merge failed otherwise: %s", r)
			}
		}
	}
	// B+C first leaves B, and A+B then merges it into A: a chain, both succeed.
	// A+B first deletes B, and B+C finds it gone and stops.
	if left := query[int64](t, admin, `select count(*) from issues where project_id = `+dsn[2]); failed > 1 || left != int64(1+failed) {
		t.Fatalf("failed merges %d, issues left %d: %q", failed, left, results)
	}
	if n := query[int64](t, admin, `select count(*) from issue_aliases a where not exists (select 1 from issues i where i.id = a.issue_id)`); n != 0 {
		t.Errorf("%d aliases to deleted issues", n)
	}
	if n := query[int64](t, admin, `select count(*) from events e where e.project_id = `+dsn[2]+` and not exists (
		select 1 from issues i where i.project_id = e.project_id and i.fingerprint = e.fingerprint) and not exists (
		select 1 from issue_aliases a where a.project_id = e.project_id and a.fingerprint = e.fingerprint)`); n != 0 {
		t.Errorf("%d events whose fingerprint has no issue", n)
	}

	// B's fingerprint is now an alias: a new event with it counts in the issue that absorbed B.
	before := query[string](t, admin, `select count(*) || ' ' || sum(times_seen) from issues where project_id = `+dsn[2])
	send(t, h, project, dsn[1], laravelEvent(t, "b2", ""))
	after := query[string](t, admin, `select count(*) || ' ' || sum(times_seen) from issues where project_id = `+dsn[2])
	var issuesBefore, seenBefore, issuesAfter, seenAfter int
	fmt.Sscan(before, &issuesBefore, &seenBefore)
	fmt.Sscan(after, &issuesAfter, &seenAfter)
	if issuesAfter != issuesBefore || seenAfter != seenBefore+1 {
		t.Errorf("issues and times seen %s -> %s: want the same issues, one more event", before, after)
	}
	target := query[int64](t, admin, `select issue_id from issue_aliases where project_id = `+dsn[2]+` and fingerprint = (select fingerprint from events where event_id::text like '%b2')`)
	if got := query[int64](t, admin, fmt.Sprintf(`select times_seen from issues where id = %d`, target)); got < 2 {
		t.Errorf("the issue that absorbed B saw %d events, want B's two at least", got)
	}
}
