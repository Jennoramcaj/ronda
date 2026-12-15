package feature_test

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"ronda/telemetry/envelope"
	"ronda/telemetry/event"
)

// Event fixtures by short name: sdk directory and file prefix.
var eventFixtures = map[string][2]string{
	"php/unhandled":   {"sentry.php.laravel/4.31.0", "unhandled-exception"},
	"php/captured":    {"sentry.php.laravel/4.31.0", "capture-exception"},
	"php/fingerprint": {"sentry.php.laravel/4.31.0", "custom-fingerprint"},
	"php/user":        {"sentry.php.laravel/4.31.0", "user-context"},
	"php/message":     {"sentry.php.laravel/4.31.0", "capture-message"},
	"php/job":         {"sentry.php.laravel/4.31.0", "queue-job-failed"},
	"php/scheduler":   {"sentry.php.laravel/4.31.0", "scheduler-failed"},
	"vue/component":   {"sentry.javascript.vue/11.23.0", "error-component"},
	"vue/handler":     {"sentry.javascript.vue/11.23.0", "error-handler"},
}

type storedEvent struct {
	IssueID     int64
	EventID     string
	Fingerprint string
}

// storeEvent writes a fixture event the way ingest does: parsed and scrubbed
// by ronda/telemetry/event, inserted into events, and counted in its issue
// and environment. ts and env replace the fixture's; env "" is none.
func storeEvent(t *testing.T, client *laraveltest.Client, projectID int64, fixture string, ts time.Time, env string) storedEvent {
	t.Helper()
	f, ok := eventFixtures[fixture]
	if !ok {
		t.Fatalf("no fixture %q", fixture)
	}
	e := parseFixture(t, f[0], f[1])
	id := make([]byte, 16)
	rand.Read(id)
	eventID := hex.EncodeToString(id)
	ctx := client.Context()

	if _, err := db.Exec(ctx, `
		insert into events (ts, received_at, project_id, event_id, fingerprint, level, platform, environment, release,
		                    title, culprit, trace_id, transaction, "user", tags, payload)
		values (?, ?, ?, ?::uuid, ?, ?, ?, nullif(?, ''), nullif(?, ''), ?, ?, nullif(?, '')::uuid, nullif(?, ''), ?::jsonb, '{}', ?::jsonb)`,
		ts, ts, projectID, eventID, e.Fingerprint, e.Level, e.Platform, env, e.Release, e.Title, e.Culprit,
		traceText(e.TraceID), e.Transaction, nullableJSON(e.User), string(e.Payload)); err != nil {
		t.Fatal(err)
	}
	parts, _ := json.Marshal(e.FingerprintParts)
	issueID, err := db.SelectOne[int64](ctx, `
		insert into issues (project_id, fingerprint, fingerprint_parts, title, culprit, level, platform,
		                    first_seen, last_seen, times_seen, first_release, last_release, created_at, updated_at)
		values (?, ?, ?::jsonb, ?, ?, ?, ?, ?, ?, 1, nullif(?, ''), nullif(?, ''), now(), now())
		on conflict (project_id, fingerprint) do update set
			times_seen = issues.times_seen + 1,
			first_seen = least(issues.first_seen, excluded.first_seen),
			last_seen = greatest(issues.last_seen, excluded.last_seen)
		returning id`,
		projectID, e.Fingerprint, string(parts), e.Title, e.Culprit, e.Level, e.Platform, ts, ts, e.Release, e.Release)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `
		insert into issue_environments (issue_id, environment, first_seen, last_seen, times_seen)
		values (?, ?, ?, ?, 1)
		on conflict (issue_id, environment) do update set
			times_seen = issue_environments.times_seen + 1,
			first_seen = least(issue_environments.first_seen, excluded.first_seen),
			last_seen = greatest(issue_environments.last_seen, excluded.last_seen)`,
		issueID, env, ts, ts); err != nil {
		t.Fatal(err)
	}
	return storedEvent{IssueID: issueID, EventID: uuidText(eventID), Fingerprint: e.Fingerprint}
}

func parseFixture(t *testing.T, sdk, name string) *event.Event {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", sdk, name+"-event.envelope"))
	if err != nil {
		t.Fatal(err)
	}
	env, err := envelope.Parse(data, envelope.Limits{MaxItems: 100, MaxItemSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range env.Items {
		if item.Type == "event" {
			e, err := event.Parse(item.Payload, env.Header.EventID, event.DefaultLimits)
			if err != nil {
				t.Fatal(err)
			}
			return e
		}
	}
	t.Fatalf("%s/%s has no event item", sdk, name)
	return nil
}

func nullableJSON(b []byte) any {
	if b == nil {
		return nil
	}
	return string(b)
}

// uuidText writes 32 hex characters as Postgres writes a uuid.
func uuidText(h string) string {
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// storedTrace is a transaction written by storeTrace.
type storedTrace struct {
	TraceID   string
	SegmentID int64
	Tx        *event.Transaction
}

// storeTrace writes the transaction of a Laravel fixture the way ingest does:
// parsed and normalized by ronda/telemetry/event, its spans, their groups and
// its query repeats. It starts at ts, in env ("" is none), with a new trace
// and segment id, sampled at sampleRate.
func storeTrace(t *testing.T, client *laraveltest.Client, projectID int64, fixture string, ts time.Time, env, sampleRate string) storedTrace {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "fixtures", "envelopes", "sentry.php.laravel", "4.31.0", fixture+"-transaction.envelope"))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := envelope.Parse(data, envelope.Limits{MaxItems: 100, MaxItemSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	var tx *event.Transaction
	for _, item := range parsed.Items {
		if item.Type == "transaction" {
			if tx, err = event.ParseTransaction(item.Payload, sampleRate, event.DefaultLimits); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if tx == nil {
		t.Fatalf("%s has no transaction", fixture)
	}
	traceID := make([]byte, 16)
	rand.Read(traceID)
	segment := make([]byte, 8)
	rand.Read(segment)
	segmentID := int64(uint64(segment[0])<<56|uint64(segment[1])<<48|uint64(segment[2])<<40|uint64(segment[3])<<32|
		uint64(segment[4])<<24|uint64(segment[5])<<16|uint64(segment[6])<<8|uint64(segment[7])) & (1<<62 - 1)
	shift := ts.Sub(tx.Start)
	ctx := client.Context()
	trace := hex.EncodeToString(traceID)

	if _, err := db.Exec(ctx, `
		insert into transactions (ts, received_at, project_id, environment, trace_id, segment_id, name, source, op, status,
			http_method, http_status, duration_ms, sample_rate, "user", payload)
		values (?, ?, ?, nullif(?, ''), ?::uuid, ?, ?, nullif(?, ''), ?, nullif(?, ''), nullif(?, ''), nullif(?, 0), ?, ?, ?::jsonb, ?::jsonb)`,
		ts, ts, projectID, env, trace, segmentID, tx.Name, tx.Source, tx.Op, tx.Status, tx.HTTPMethod, tx.HTTPStatus,
		tx.DurationMS, tx.SampleRate, nullableJSON(tx.User), string(tx.Payload)); err != nil {
		t.Fatal(err)
	}
	for i, s := range tx.Spans {
		if _, err := db.Exec(ctx, `
			insert into spans (ts, project_id, environment, trace_id, segment_id, span_id, op, group_hash, segment_name,
				segment_op, status, duration_ms, sample_rate, http_status, cache_hit)
			values (?, ?, nullif(?, ''), ?::uuid, ?, ?, ?, ?, ?, ?, nullif(?, ''), ?, ?, nullif(?, 0), ?)`,
			s.Start.Add(shift), projectID, env, trace, segmentID, segmentID+int64(i)+1, s.Op, s.GroupHash, s.SegmentName, tx.Op, s.Status,
			s.DurationMS, s.SampleRate, s.HTTPStatus, s.CacheHit); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `
			insert into span_groups (project_id, group_hash, op, description, connection, first_seen) values (?, ?, ?, ?, nullif(?, ''), ?)
			on conflict do nothing`, projectID, s.GroupHash, s.Op, s.Description, s.Connection, ts); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range tx.Repeats {
		if _, err := db.Exec(ctx, `
			insert into query_repeats (ts, project_id, environment, segment_op, segment_name, trace_id, segment_id,
				group_hash, repeats, total_duration_ms, sample_rate)
			values (?, ?, nullif(?, ''), ?, ?, ?::uuid, ?, ?, ?, ?, ?)`,
			ts, projectID, env, tx.Op, tx.SegmentName(), trace, segmentID, r.GroupHash, r.Count, r.TotalDurationMS, tx.SampleRate); err != nil {
			t.Fatal(err)
		}
	}
	return storedTrace{TraceID: uuidText(trace), SegmentID: segmentID, Tx: tx}
}

// traceText is a trace id as hex, or "" for none.
func traceText(id [16]byte) string {
	if id == [16]byte{} {
		return ""
	}
	return hex.EncodeToString(id[:])
}
