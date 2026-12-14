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
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ronda/ingest/internal/store"
	"ronda/telemetry/envelope"
	"ronda/telemetry/event"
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

// fixtureTime is the earliest moment of an envelope's rows: transaction and
// span starts, log timestamps, or its sent_at for a check-in.
func fixtureTime(t *testing.T, body []byte) time.Time {
	t.Helper()
	env, err := envelope.Parse(body, envelope.Limits{MaxItems: 100, MaxItemSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	var first time.Time
	take := func(ts time.Time) {
		if !ts.IsZero() && (first.IsZero() || ts.Before(first)) {
			first = ts
		}
	}
	for _, it := range env.Items {
		switch it.Type {
		case "transaction":
			tx, err := event.ParseTransaction(it.Payload, "", event.DefaultLimits)
			if err != nil {
				t.Fatal(err)
			}
			take(earliest([]*event.Transaction{tx}, tx.Spans))
		case "span":
			txs, spans, _, err := event.ParseSpans(it.Payload, "", event.DefaultLimits)
			if err != nil {
				t.Fatal(err)
			}
			take(earliest(txs, spans))
		case "log":
			logs, _, err := event.ParseLogs(it.Payload, event.DefaultLimits)
			if err != nil {
				t.Fatal(err)
			}
			for _, l := range logs {
				take(l.Timestamp)
			}
		case "check_in":
			take(env.Header.SentTime())
		}
	}
	if first.IsZero() {
		t.Fatal("no timestamp in the fixture")
	}
	return first
}

// Outside events, rows older than LateAfter are dropped and counted as too_old,
// a transaction with its spans and query repeats. The arrival is moved with
// the server's clock: the fixture is an hour old, two days old, or two days in
// the future (a clock ahead: the 2A correction moves it to the arrival first,
// then the rule finds it recent).
func TestIntegrationOldRowsAreDropped(t *testing.T) {
	const laravel, vue = "sentry.php.laravel/4.31.0/", "sentry.javascript.vue/11.23.0/"
	for _, tt := range []struct {
		name, file string
		project    int64
		key        string
	}{
		{"transaction with spans and repeats", laravel + "n-plus-one-transaction", 1, keyA},
		{"span v2 segments", vue + "pageload-stream-span", 2, keyB},
		{"logs", laravel + "unhandled-exception-log", 1, keyA},
		{"check-in", laravel + "scheduler-check_in-ok", 1, keyA},
	} {
		body := readFile(t, "../../../../fixtures/envelopes/"+tt.file+".envelope")
		at := fixtureTime(t, body)
		var kept string // rows written by the hour-old copy
		for _, age := range []time.Duration{time.Hour, 48 * time.Hour, -48 * time.Hour} {
			t.Run(fmt.Sprintf("%s %s old", tt.name, age), func(t *testing.T) {
				h, admin, _ := lateHarness(t)
				arrival := at.Add(age)
				h.srv.now = func() time.Time { return arrival }
				send(t, h, tt.project, tt.key, body)

				rows := query[string](t, admin, `select concat_ws(' ', (select count(*) from transactions), (select count(*) from spans),
					(select count(*) from query_repeats), (select count(*) from logs), (select count(*) from check_ins), (select count(*) from monitors))`)
				dropped := query[string](t, admin, `select coalesce(string_agg(category || '=' || quantity, ',' order by category), '')
					from client_outcomes where reason = 'too_old'`)
				switch age {
				case time.Hour:
					if dropped != "" || rows == "0 0 0 0 0 0" {
						t.Fatalf("an hour old: rows %s, dropped %q", rows, dropped)
					}
					kept = rows
				case 48 * time.Hour:
					if rows != "0 0 0 0 0 0" {
						t.Errorf("two days old: rows %s, want none", rows)
					}
					if want := tooOld(kept); dropped != want {
						t.Errorf("two days old: dropped %q, want %q", dropped, want)
					}
				default:
					if rows != kept || dropped != "" {
						t.Errorf("two days ahead: rows %s, dropped %q, want %s and none", rows, dropped, kept)
					}
					if n := query[int64](t, admin, `select count(*) from (select ts from transactions union all select ts from spans
						union all select ts from logs union all select ts from check_ins) r where ts < '`+arrival.Format(time.RFC3339Nano)+`'::timestamptz - interval '1 minute'`); n != 0 {
						t.Errorf("two days ahead: %d rows before the arrival, want the trace moved to it", n)
					}
				}
			})
		}
	}
}

// tooOld turns the rows an hour-old copy wrote ("transactions spans repeats
// logs check_ins monitors") into the too_old outcomes of a two-day-old one.
func tooOld(rows string) string {
	f := strings.Fields(rows)
	var out []string
	for _, c := range []struct {
		name string
		i    int
	}{{"log_item", 3}, {"monitor", 4}, {"span", 1}, {"transaction", 0}} {
		if f[c.i] != "0" {
			out = append(out, c.name+"="+f[c.i])
		}
	}
	return strings.Join(out, ",")
}

// Rows two days old, sent where compressed chunks of that day exist, cost no
// more than recent ones. Before LateAfter they went into the compressed
// chunks, and timestamps spread over their range, as an attacker would send
// them, decompressed a batch of 1,000 rows for every row. Each late row here
// falls in its own batch: once decompressed, a batch stays so and stops
// costing. Events land in today's chunk; transactions and logs are dropped.
func TestIntegrationLateEventsKeepTheThroughput(t *testing.T) {
	if testing.Short() {
		t.Skip("benchmark")
	}
	const envelopes, perEnvelope = 10, 100 // 1,000 rows
	for _, k := range []struct {
		table, history string
		// item is the envelope line pair of row i, at ts.
		item func(i int, ts time.Time) string
		// lines: one item of perEnvelope logs instead of perEnvelope items.
		logs bool
	}{
		{"events", `insert into events (ts, received_at, project_id, event_id, fingerprint, level, platform, title, culprit, payload)
			select $1::timestamptz - i * interval '60 milliseconds', $1, 1, gen_random_uuid(), md5('bench'), 'error', 'php', 'bench', '', '{}'
			from generate_series(1, 1200000) i`,
			func(i int, ts time.Time) string {
				return fmt.Sprintf("{\"type\":\"event\"}\n{\"event_id\":%q,\"timestamp\":%d,\"platform\":\"php\",\"level\":\"error\",\"message\":\"bench\"}\n",
					randomHex(16), ts.Unix())
			}, false},
		{"transactions", `insert into transactions (ts, received_at, project_id, trace_id, segment_id, name, op, duration_ms, sample_rate, spans_dropped, payload)
			select $1::timestamptz - i * interval '60 milliseconds', $1, 1, gen_random_uuid(), i, '/bench', 'http.server', 10, 1, 0, '{}'
			from generate_series(1, 1200000) i`,
			func(i int, ts time.Time) string {
				start := float64(ts.UnixMicro()) / 1e6
				return fmt.Sprintf("{\"type\":\"transaction\"}\n{\"event_id\":%q,\"type\":\"transaction\",\"transaction\":\"/bench\",\"start_timestamp\":%f,\"timestamp\":%f,\"contexts\":{\"trace\":{\"trace_id\":%q,\"span_id\":%q,\"op\":\"http.server\"}}}\n",
					randomHex(16), start, start+0.01, randomHex(16), randomHex(8))
			}, false},
		{"logs", `insert into logs (id, ts, project_id, level, body, attributes)
			select gen_random_uuid(), $1::timestamptz - i * interval '60 milliseconds', 1, 'info', 'bench', '{}'
			from generate_series(1, 1200000) i`,
			func(i int, ts time.Time) string {
				return fmt.Sprintf(`{"timestamp":%f,"level":"info","body":"bench %d","trace_id":%q,"attributes":{}}`,
					float64(ts.UnixMicro())/1e6, i, randomHex(16))
			}, true},
	} {
		t.Run(k.table, func(t *testing.T) {
			h, admin, db := lateHarness(t)
			ctx := context.Background()
			old := time.Now().Add(-48 * time.Hour)
			// 20 hours of history for project 1, a row every 60 ms, compressed like
			// the policy would: 1,200 batches.
			if _, err := admin.Exec(ctx, k.history, old); err != nil {
				t.Fatal(err)
			}
			if _, err := admin.Exec(ctx, `select compress_chunk(c) from show_chunks('`+k.table+`', older_than => now() - interval '1 day') c`); err != nil {
				t.Fatal(err)
			}
			if _, err := admin.Exec(ctx, `update projects set errors_per_minute = 1000000, transactions_per_minute = 1000000, logs_per_minute = 1000000 where id = 1`); err != nil {
				t.Fatal(err)
			}
			if err := h.srv.keys.Load(ctx, db); err != nil {
				t.Fatal(err)
			}

			// 1,000 rows from at backwards, step apart.
			send := func(at time.Time, step time.Duration) float64 {
				start := time.Now()
				for e := range envelopes {
					var b strings.Builder
					b.WriteString("{}\n")
					var logs []string
					for i := range perEnvelope {
						item := k.item(e*perEnvelope+i, at.Add(-time.Duration(e*perEnvelope+i)*step))
						if k.logs {
							logs = append(logs, item)
						} else {
							b.WriteString(item)
						}
					}
					if k.logs {
						fmt.Fprintf(&b, "{\"type\":\"log\",\"item_count\":%d,\"content_type\":\"application/vnd.sentry.items.log+json\"}\n{\"items\":[%s]}\n",
							len(logs), strings.Join(logs, ","))
					}
					if got := h.do(t, request{key: keyA, body: []byte(b.String())}).StatusCode; got != 200 {
						t.Fatal(got)
					}
				}
				h.buf.Flush(ctx)
				return envelopes * perEnvelope / time.Since(start).Seconds()
			}
			send(time.Now(), time.Millisecond) // warm up
			// Late rows 72 seconds, or 1,200 compressed rows, apart.
			recent, late := send(time.Now(), 10*time.Millisecond), send(old, 72*time.Second)
			t.Logf("%s per second: recent %.0f, two days old %.0f", k.table, recent, late)

			want := 2 * envelopes * perEnvelope // warm up and recent; late rows dropped
			if k.table == "events" {
				want += envelopes * perEnvelope // or stored at their arrival
			}
			if n := query[int64](t, admin, `select count(*) from `+k.table+` where ts > now() - interval '1 hour'`); n != int64(want) {
				t.Errorf("%d rows stored in the last hour, want %d", n, want)
			}
			if late < recent/2 {
				t.Errorf("late rows at %.0f/s, recent at %.0f/s: late rows are hitting a compressed chunk", late, recent)
			}
		})
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
