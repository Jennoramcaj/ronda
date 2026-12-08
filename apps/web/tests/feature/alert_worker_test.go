package feature_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/config"

	"app/actions"
	"app/tests"
)

// Two workers in parallel, on two real connections outside the test's
// transaction: each claims rows the other doesn't hold, so no outbox line
// becomes two deliveries and no delivery is sent twice.
func TestTwoWorkersNeverClaimTheSameRows(t *testing.T) {
	client := tests.New(t)
	ctx := t.Context()
	url := config.From(client.Context()).Database.URL
	first, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	second, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Committed rows outlive the test's transaction; the organization takes them all with it.
		if _, err := first.Exec(context.Background(), `delete from organizations where slug = 'race-alerts'`); err != nil {
			t.Error(err)
		}
		first.Close(context.Background())
		second.Close(context.Background())
	})

	// Without SKIP LOCKED the second worker would wait: fail instead of hanging.
	if _, err := second.Exec(ctx, `set statement_timeout = 2000`); err != nil {
		t.Fatal(err)
	}

	var projectID, issueID int64
	err = first.QueryRow(ctx, `
		with o as (insert into organizations (name, slug) values ('Race', 'race-alerts') returning id),
		     p as (insert into projects (organization_id, name, slug, platform) select id, 'Race', 'race', 'laravel' from o returning id)
		select id from p`).Scan(&projectID)
	if err != nil {
		t.Fatal(err)
	}
	err = first.QueryRow(ctx, `
		insert into issues (project_id, fingerprint, fingerprint_parts, title, culprit, level, platform, first_seen, last_seen, times_seen)
		values ($1, 'race', '[]', 'Race', '', 'error', 'php', now(), now(), 1) returning id`, projectID).Scan(&issueID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Exec(ctx, `insert into issue_activity (issue_id, kind) select $1, 'new' from generate_series(1, 10)`, issueID); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Exec(ctx, `
		insert into alert_deliveries (project_id, payload, next_attempt_at, created_at, updated_at)
		select $1, '{}', now() - interval '1 minute', now(), now() from generate_series(1, 2)`, projectID); err != nil {
		t.Fatal(err)
	}

	claim := func(tx pgx.Tx, sql string, arg any) []int64 {
		t.Helper()
		rows, err := tx.Query(ctx, strings.Replace(sql, "?", "$1", 1), arg)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for rows.Next() {
			values, err := rows.Values()
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, values[0].(int64))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	begin := func(conn *pgx.Conn) pgx.Tx {
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tx.Rollback(context.Background()) })
		return tx
	}

	// The outbox: the first worker holds 6 lines, the second gets the other 4, at once.
	tx1, tx2 := begin(first), begin(second)
	a := claim(tx1, actions.ClaimOutboxSQL, 6)
	start := time.Now()
	b := claim(tx2, actions.ClaimOutboxSQL, 100)
	if len(a) != 6 || len(b) != 4 || slices.ContainsFunc(a, func(id int64) bool { return slices.Contains(b, id) }) {
		t.Errorf("outbox claims %v and %v overlap or miss lines", a, b)
	}
	if time.Since(start) > time.Second {
		t.Error("the second worker waited for the first instead of skipping its lines")
	}
	tx1.Rollback(ctx)
	tx2.Rollback(ctx)

	// Deliveries: each worker takes a different one.
	now := time.Now()
	tx1, tx2 = begin(first), begin(second)
	d1 := claim(tx1, actions.ClaimDeliverySQL, now)
	d2 := claim(tx2, actions.ClaimDeliverySQL, now)
	if len(d1) != 1 || len(d2) != 1 || d1[0] == d2[0] {
		t.Errorf("delivery claims %v and %v", d1, d2)
	}
}
