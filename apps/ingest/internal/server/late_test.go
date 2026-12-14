package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ronda/ingest/internal/store"
)

// Rows older than LateAfter are stored at their arrival, so that none lands in
// a compressed chunk (docs/architecture.md, "Sicurezza").

// lateEvent is the unhandled exception fixture with its event id ending in
// last and its own timestamp moved to at.
func lateEvent(t *testing.T, last string, at time.Time) []byte {
	t.Helper()
	body := laravelEvent(t, last, "")
	old := eventTimestamp.Find(body)
	if old == nil {
		t.Fatal("event timestamp not found in the fixture")
	}
	return bytes.Replace(body, old, []byte(fmt.Sprintf(`"timestamp":%d.5`, at.Unix())), 1)
}

var eventTimestamp = regexp.MustCompile(`"timestamp":[0-9.]+`)

// lateHarness is the integration harness with the production rules for old
// timestamps.
func lateHarness(t *testing.T) (*harness, *pgxpool.Pool, *store.Store) {
	t.Helper()
	h, admin, db, _ := integrationHarness(t)
	h.srv.cfg.EventsRetention = testConfig().EventsRetention
	h.srv.lateAfter = store.LateAfter
	return h, admin, db
}

// LateAfter holds only while every compressed hypertable ingest writes keeps
// its chunks uncompressed for at least that long. A change to the chunk
// interval or compress_after of events fails here: review LateAfter, then
// update the values below.
func TestIntegrationLateAfterFitsCompression(t *testing.T) {
	admin, _ := integration(t)
	rows, err := admin.Query(context.Background(), `
		select j.hypertable_name::text, (j.config->>'compress_after')::interval, d.time_interval
		from timescaledb_information.jobs j
		join timescaledb_information.dimensions d using (hypertable_schema, hypertable_name)
		where j.proc_name = 'policy_compression' and d.dimension_number = 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	// compress_after, chunk interval
	day := [2]time.Duration{24 * time.Hour, 24 * time.Hour}
	reviewed := map[string][2]time.Duration{"events": day, "transactions": day, "spans": day, "query_repeats": day,
		"check_ins": day, "logs": day}
	seen := 0
	for rows.Next() {
		var table string
		var after, interval time.Duration
		if err := rows.Scan(&table, &after, &interval); err != nil {
			t.Fatal(err)
		}
		seen++
		if after < store.LateAfter {
			t.Errorf("%s: compress_after %s is shorter than LateAfter %s: late rows would land in compressed chunks", table, after, store.LateAfter)
		}
		if want, ok := reviewed[table]; !ok || want != [2]time.Duration{after, interval} {
			t.Errorf("%s: compress_after %s, chunk interval %s: not the values LateAfter was reviewed against (%v)", table, after, interval, want)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if seen != len(reviewed) {
		t.Errorf("%d compression policies, %d reviewed", seen, len(reviewed))
	}
}

func TestIntegrationLateEventIsStoredAtArrival(t *testing.T) {
	h, admin, _ := lateHarness(t)
	occurred := time.Now().Add(-72 * time.Hour)
	sendBody(t, h, lateEvent(t, "c8", occurred))

	got := query[string](t, admin, `select (abs(extract(epoch from ts - received_at)) < 1)::text || ' ' || (payload->>'timestamp') from events`)
	if want := fmt.Sprintf("true %d.5", occurred.Unix()); got != want {
		t.Errorf("late event: %s, want ts at the arrival and the payload timestamp intact (%s)", got, want)
	}
	if n := query[int64](t, admin, `select count(*) from events where ts > now() - interval '1 minute'`); n != 1 {
		t.Errorf("late event not stored at its arrival")
	}
	// Its retry arrives with a new ts: still one event, seen once.
	sendBody(t, h, lateEvent(t, "c8", occurred))
	if got := query[string](t, admin, `select (select count(*) from events) || ' ' || (select times_seen from issues)`); got != "1 1" {
		t.Errorf("events and times_seen after a retry of a late event: %s, want 1 1", got)
	}

	// Within LateAfter the SDK's own timestamp is kept.
	recent := time.Now().Add(-time.Hour)
	sendBody(t, h, lateEvent(t, "c9", recent))
	if n := query[int64](t, admin, `select count(*) from events where ts = to_timestamp(`+strconv.FormatInt(recent.Unix(), 10)+`.5)`); n != 1 {
		t.Errorf("an event from an hour ago did not keep its timestamp")
	}

	// A client report bucket is the minute it arrived, whatever the report says.
	file := filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", "ignored-transaction-client_report.envelope")
	if got := h.do(t, request{key: keyA, body: readFile(t, file)}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(context.Background())
	if n := query[int64](t, admin, `select count(*) from client_outcomes where bucket < date_trunc('minute', now()) - interval '1 minute'`); n != 0 {
		t.Errorf("%d client outcomes outside the minute they arrived", n)
	}
}

func TestIntegrationLateEventRegressesByItsOwnTimestamp(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name     string
		occurred time.Duration
		want     string
	}{
		{"a crash from before the resolution leaves it resolved", -72 * time.Hour, "resolved 2"},
		{"a crash from after the resolution reopens it", -time.Hour, "unresolved 2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, admin, _ := lateHarness(t)
			sendBody(t, h, lateEvent(t, "c8", time.Now().Add(-2*time.Hour)))
			if _, err := admin.Exec(ctx, `update issues set status = 'resolved', resolved_at = now() - interval '1 day'`); err != nil {
				t.Fatal(err)
			}
			sendBody(t, h, lateEvent(t, "c9", time.Now().Add(tt.occurred)))
			if got := query[string](t, admin, `select status || ' ' || times_seen from issues`); got != tt.want {
				t.Errorf("issue: %s, want %s", got, tt.want)
			}
		})
	}
}

// Events two days old, sent where a compressed chunk of that day exists,
// write as fast as recent ones: they land in today's chunk. Before LateAfter
// they went into the compressed chunk, and timestamps spread over its range,
// as an attacker would send them, decompressed a batch of 1,000 rows for every
// row. Each late event here falls in its own batch: once decompressed, a batch
// stays so and stops costing.
func TestIntegrationLateEventsKeepTheThroughput(t *testing.T) {
	if testing.Short() {
		t.Skip("benchmark")
	}
	h, admin, db := lateHarness(t)
	ctx := context.Background()
	old := time.Now().Add(-48 * time.Hour)
	// 20 hours of history for project 1, a row every 60 ms, compressed like the
	// policy would: 1,200 batches.
	_, err := admin.Exec(ctx, `
		insert into events (ts, received_at, project_id, event_id, fingerprint, level, platform, title, culprit, payload)
		select $1::timestamptz - i * interval '60 milliseconds', $1, 1, gen_random_uuid(), md5('bench'), 'error', 'php', 'bench', '', '{}'
		from generate_series(1, 1200000) i`, old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `select compress_chunk(c) from show_chunks('events', older_than => now() - interval '1 day') c`); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `update projects set errors_per_minute = 1000000 where id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := h.srv.keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}

	// 1,000 events from at backwards, step apart.
	const envelopes, perEnvelope = 10, 100
	send := func(at time.Time, step time.Duration) float64 {
		start := time.Now()
		for e := range envelopes {
			var b bytes.Buffer
			b.WriteString("{}\n")
			for i := range perEnvelope {
				id := make([]byte, 16)
				rand.Read(id)
				fmt.Fprintf(&b, "{\"type\":\"event\"}\n{\"event_id\":%q,\"timestamp\":%d,\"platform\":\"php\",\"level\":\"error\",\"message\":\"bench\"}\n",
					hex.EncodeToString(id), at.Add(-time.Duration(e*perEnvelope+i)*step).Unix())
			}
			if got := h.do(t, request{key: keyA, body: b.Bytes()}).StatusCode; got != 200 {
				t.Fatal(got)
			}
		}
		h.buf.Flush(ctx)
		return envelopes * perEnvelope / time.Since(start).Seconds()
	}
	send(time.Now(), time.Millisecond) // warm up
	// Late events 72 seconds, or 1,200 compressed rows, apart.
	recent, late := send(time.Now(), 10*time.Millisecond), send(old, 72*time.Second)
	t.Logf("events per second: recent %.0f, two days old %.0f", recent, late)
	if n := query[int64](t, admin, `select count(*) from events where ts > now() - interval '1 hour'`); n != 3*envelopes*perEnvelope {
		t.Errorf("%d events stored in the last hour, want %d", n, 3*envelopes*perEnvelope)
	}
	if late < recent/2 {
		t.Errorf("late events at %.0f/s, recent at %.0f/s: late rows are hitting a compressed chunk", late, recent)
	}
}
