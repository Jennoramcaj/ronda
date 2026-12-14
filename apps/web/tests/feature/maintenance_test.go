package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/db"

	"app/actions"
	"app/tests"
)

func TestPruneSpanGroups(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	ctx := client.Context()
	now := client.Now()
	used := storeTrace(t, client, p.ID, "n-plus-one", now.Add(-2*time.Hour), "production", "1")
	group := func(hash int64, firstSeen time.Time) {
		t.Helper()
		if _, err := db.Exec(ctx, `insert into span_groups (project_id, group_hash, op, description, first_seen) values (?, ?, 'db', 'select ?', ?)`,
			p.ID, hash, firstSeen); err != nil {
			t.Fatal(err)
		}
	}
	group(111, now.AddDate(0, -14, 0)) // no span in the retention of any aggregate
	group(222, now.Add(-time.Hour))    // no span yet: just created
	count := func() int {
		n, err := db.SelectOne[int](ctx, `select count(*) from span_groups where project_id = ?`, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()

	n, err := actions.PruneSpanGroups(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || count() != before-1 {
		t.Errorf("pruned %d, %d groups left of %d; want the old unused one only", n, count(), before)
	}
	client.AssertDatabaseMissing("span_groups", map[string]any{"group_hash": 111})
	client.AssertDatabaseHas("span_groups", map[string]any{"group_hash": 222})
	client.AssertDatabaseHas("span_groups", map[string]any{"group_hash": used.Tx.Spans[0].GroupHash})

	// Weekly: the first call prunes, the next within a week doesn't.
	group(333, now.AddDate(0, -14, 0))
	if err := actions.PruneSpanGroupsWeekly(ctx); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseMissing("span_groups", map[string]any{"group_hash": 333})
	group(444, now.AddDate(0, -14, 0))
	client.TravelTo(now.Add(6 * 24 * time.Hour))
	if err := actions.PruneSpanGroupsWeekly(client.Context()); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseHas("span_groups", map[string]any{"group_hash": 444})
	client.TravelTo(now.Add(8 * 24 * time.Hour))
	if err := actions.PruneSpanGroupsWeekly(client.Context()); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseMissing("span_groups", map[string]any{"group_hash": 444})
}
