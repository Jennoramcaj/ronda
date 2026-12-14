package server

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// A batch holds the rows of every project. A row the database refuses must
// cost only its own envelope: the other projects' rows of the same batch are
// written, and ingest keeps accepting (docs/security-review.md, ingest 1).
func TestIntegrationARefusedRowCostsOnlyItsEnvelope(t *testing.T) {
	for _, c := range []struct {
		name    string
		breakIt func(t *testing.T, ctx context.Context, admin *pgxpool.Pool) []byte
	}{
		{"a number jsonb refuses", func(t *testing.T, ctx context.Context, admin *pgxpool.Pool) []byte {
			return laravelEvent(t, "a1", `"sandbox","extra":{"n":1e200000}`)
		}},
		{"a project deleted while its key is cached", func(t *testing.T, ctx context.Context, admin *pgxpool.Pool) []byte {
			// The job deletes the project's issues, then the project; ingest still
			// has the key until its next reload, and a new issue fails its foreign key.
			if _, err := admin.Exec(ctx, `delete from projects where id = 1`); err != nil {
				t.Fatal(err)
			}
			return laravelEvent(t, "a2", "")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, admin, _, _ := integrationHarness(t)
			ctx := context.Background()
			bad := c.breakIt(t, ctx, admin)
			if got := h.do(t, request{key: keyA, body: bad}).StatusCode; got != 200 {
				t.Fatal(got)
			}
			if got := h.do(t, request{project: 2, key: keyB, body: laravelEvent(t, "b1", "")}).StatusCode; got != 200 {
				t.Fatal(got)
			}
			h.buf.Flush(ctx) // one batch with both events

			if n := query[int64](t, admin, `select count(*) from events where project_id = 2`); n != 1 {
				t.Errorf("project 2 events: %d, want 1: another project's row cost them", n)
			}
			if n := query[int64](t, admin, `select count(*) from issues where project_id = 2`); n != 1 {
				t.Errorf("project 2 issues: %d, want 1", n)
			}
			if h.buf.Down() {
				t.Error("ingest refuses new events: a bad row is not a database outage")
			}
			if d := h.buf.Dropped.Load(); d != 1 {
				t.Errorf("dropped %d events, want only the refused one", d)
			}
		})
	}
}

// The child spans of a transaction follow the rules of every row: one older
// than a day would go into a compressed chunk, one in the future into a chunk
// no retention drops (docs/security-review.md, ingest 4). The other spans
// of the transaction are kept.
func TestIntegrationChildSpansOutsideTheWindowAreDropped(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	ctx := context.Background()
	now := float64(time.Now().UnixMicro()) / 1e6
	span := func(id string, start float64) string {
		return fmt.Sprintf(`{"span_id":%q,"parent_span_id":"b742618269424ef0","op":"db.sql.query","description":"select 1","start_timestamp":%f,"timestamp":%f}`,
			id, start, start+0.001)
	}
	body := fmt.Sprintf("{}\n{\"type\":\"transaction\"}\n"+`{"event_id":"551a2d277976493292612be7aaaef7a2","type":"transaction","transaction":"/a","start_timestamp":%f,"timestamp":%f,`+
		`"contexts":{"trace":{"trace_id":"651a2d277976493292612be7aaaef7a2","span_id":"b742618269424ef0","op":"http.server"}},"spans":[%s,%s,%s]}`+"\n",
		now-1, now, span("c000000000000001", now-0.5), span("c000000000000002", now-3*86400), span("c000000000000003", now+10*365*86400))
	if got := h.do(t, request{key: keyA, body: []byte(body)}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(ctx)

	if n := query[int64](t, admin, `select count(*) from spans`); n != 1 {
		t.Errorf("%d spans stored, want only the one inside the transaction's window", n)
	}
	if n := query[int64](t, admin, `select count(*) from timescaledb_information.chunks where hypertable_name = 'spans'
		and (range_end < now() - interval '2 days' or range_start > now() + interval '1 day')`); n != 0 {
		t.Errorf("%d span chunks outside the last day", n)
	}
	if n := query[int64](t, admin, `select coalesce(sum(quantity), 0) from client_outcomes where category = 'span' and source = 'server'`); n != 2 {
		t.Errorf("%d spans counted as dropped, want 2", n)
	}
}

// Every check-in of an envelope gets the same clock correction: the
// correction of sent_at must not pile up item after item
// (docs/security-review.md, ingest 9).
func TestIntegrationEveryCheckInOfAnEnvelopeGetsOneCorrection(t *testing.T) {
	h, admin, _, _ := integrationHarness(t)
	ahead := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	checkIn := func(id string) string {
		return `{"type":"check_in"}` + "\n" + `{"check_in_id":"` + id + `","monitor_slug":"nightly","status":"ok"}` + "\n"
	}
	body := `{"sent_at":"` + ahead + `"}` + "\n" + checkIn("11111111111111111111111111111111") + checkIn("22222222222222222222222222222222")
	if got := h.do(t, request{key: keyA, body: []byte(body)}).StatusCode; got != 200 {
		t.Fatal(got)
	}
	h.buf.Flush(context.Background())
	if n := query[int64](t, admin, `select count(*) from check_ins where ts > now() - interval '1 minute'`); n != 2 {
		t.Errorf("%d check-ins at the arrival, want both", n)
	}
}
