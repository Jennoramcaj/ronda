package server

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// sessionEnvelope is an envelope of session updates, sent now.
func sessionEnvelope(items ...string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "{\"sent_at\":%q}\n", time.Now().UTC().Format(time.RFC3339))
	for _, it := range items {
		typ := "session"
		if strings.Contains(it, `"aggregates"`) {
			typ = "sessions"
		}
		fmt.Fprintf(&b, "{\"type\":%q}\n%s\n", typ, it)
	}
	return []byte(b.String())
}

// update is a session update of release app@1, now minus ago.
func update(sid, did, fields string, ago time.Duration) string {
	ts := time.Now().Add(-ago).UTC().Format(time.RFC3339Nano)
	return fmt.Sprintf(`{"sid":%q,"did":%q,"started":%q,"timestamp":%q,"attrs":{"release":"app@1","environment":"production"},%s}`,
		sid, did, ts, ts, fields)
}

func TestIntegrationSessionCounts(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	const (
		a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		b = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		c = "cccccccccccccccccccccccccccccccc"
	)
	aInit := update(a, "user-1", `"init":true,"status":"ok","errors":0`, 30*time.Minute)
	send(t, h, 1, keyA, sessionEnvelope(
		// a: launched and exited normally.
		aInit,
		update(a, "user-1", `"status":"exited","errors":0`, 29*time.Minute),
		// b: the same user, a handled error, then a crash; every update carries the whole state.
		update(b, "user-1", `"init":true,"status":"ok","errors":0`, 20*time.Minute),
		update(b, "user-1", `"status":"ok","errors":1`, 19*time.Minute),
		update(b, "user-1", `"status":"ok","errors":2`, 18*time.Minute),
		update(b, "user-1", `"status":"crashed","errors":3`, 17*time.Minute),
		// c: another user, a handled error, still running.
		update(c, "user-2", `"init":true,"status":"ok","errors":0`, 10*time.Minute),
		update(c, "user-2", `"status":"ok","errors":1`, 9*time.Minute),
	))
	// An SDK retry of a's first update: nothing new.
	send(t, h, 1, keyA, sessionEnvelope(aInit))
	// An aggregate item: 5 exited, 2 of them with errors, 1 crashed, 1 abnormal, by a third user.
	send(t, h, 1, keyA, sessionEnvelope(fmt.Sprintf(`{"aggregates":[{"started":%q,"did":"user-3","exited":3,"errored":2,"crashed":1,"abnormal":1}],"attrs":{"release":"app@1","environment":"production"}}`,
		time.Now().Add(-5*time.Minute).Truncate(time.Minute).UTC().Format(time.RFC3339))))

	got := query[string](t, admin, `
		select concat_ws(' ', sum(started), sum(exited), sum(crashed), sum(abnormal), sum(unhandled),
			distinct_count(rollup(errored_sessions)) - sum(terminal_updates) + sum(errored_groups),
			distinct_count(rollup(users)), distinct_count(rollup(crashed_users)))
		from aggregates.session_stats_1m where project_id = 1 and release = 'app@1'`)
	// started: a, b, c and the group's 7 (3 + 2 exited, 1 crashed, 1 abnormal); exited: a and 5; crashed: b and 1; errored: c (b crashed, so not errored) and 2;
	// users: user-1, user-2, user-3; crashed users: user-1 (twice: one session crashed), user-3.
	if want := "10 6 2 1 0 3 3 2"; got != want {
		t.Errorf("started exited crashed abnormal unhandled errored users crashed-users: %s, want %s", got, want)
	}
	if n := query[int64](t, admin, `select count(*) from session_updates where did_hash like 'user%' or did_hash is not null and length(did_hash) <> 64`); n != 0 {
		t.Errorf("%d rows with the did in clear", n)
	}
	if n := query[int64](t, admin, `select count(*) from session_updates`); n != 9 {
		t.Errorf("%d session rows, want 9 (8 updates and a group, the retry dropped)", n)
	}
}
