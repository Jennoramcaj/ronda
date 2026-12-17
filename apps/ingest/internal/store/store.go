// Package store is the ingest service's access to Postgres: the schema check
// at startup, the DSN keys and the batch write. Every query is
// parameterized; the role is ronda_ingest (docs/architecture.md, "Sicurezza").
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"ronda/telemetry/event"
)

type Store struct{ pool *pgxpool.Pool }

// Open connects lazily: an unreachable database surfaces in CheckSchema.
func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = "ronda-ingest"
	cfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	return &Store{pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// columns are what this package reads and writes, by table.
var columns = map[string][]string{
	"projects":           {"id", "errors_per_minute", "transactions_per_minute", "logs_per_minute", "allowed_origins"},
	"project_keys":       {"project_id", "public_key", "revoked_at"},
	"events":             {"ts", "received_at", "project_id", "event_id", "fingerprint", "level", "platform", "environment", "release", "title", "culprit", "trace_id", "transaction", "user", "tags", "payload"},
	"transactions":       transactionColumns,
	"spans":              spanColumns,
	"span_groups":        {"project_id", "group_hash", "op", "description", "connection", "first_seen"},
	"query_repeats":      repeatColumns,
	"issues":             {"id", "project_id", "fingerprint", "fingerprint_parts", "title", "culprit", "level", "platform", "status", "first_seen", "last_seen", "times_seen", "first_release", "last_release", "resolved_at", "regressed_at", "created_at", "updated_at"},
	"issue_environments": {"issue_id", "environment", "first_seen", "last_seen", "times_seen"},
	"issue_last_events":  {"issue_id", "project_id", "event_id", "ts", "received_at", "level", "platform", "environment", "release", "trace_id", "payload"},
	"issue_activity":     {"issue_id", "kind", "environments"},
	"client_outcomes":    {"bucket", "project_id", "category", "reason", "quantity"},
	"monitors":           {"id", "project_id", "environment", "slug", "schedule_type", "schedule_value", "schedule_unit", "timezone", "checkin_margin", "max_runtime", "last_checkin_at", "last_status", "updated_at"},
	"check_ins":          checkInColumns,
	"logs":               logColumns,
	"session_updates":    sessionColumns,
	"issue_aliases":      {"project_id", "fingerprint", "issue_id"},
	"instance_settings":  {"events_days"},
}

// CheckSchema verifies that every table and column this service uses exists
// and is visible to the role: information_schema lists only the columns the
// current role has some privilege on, so a missing grant fails here too.
func (s *Store) CheckSchema(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `
		select table_name::text, column_name::text from information_schema.columns
		where table_schema = current_schema() and table_name = any($1)`,
		slices.Collect(maps.Keys(columns)))
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			return err
		}
		seen[table+"."+column] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var missing []string
	for table, cols := range columns {
		for _, c := range cols {
			if !seen[table+"."+c] {
				missing = append(missing, table+"."+c)
			}
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Errorf("schema not ready, missing or not granted: %s", strings.Join(missing, ", "))
	}
	return nil
}

type Project struct {
	ID                    int64
	ErrorsPerMinute       int
	TransactionsPerMinute int
	LogsPerMinute         int
	AllowedOrigins        []string
	SpanGroups            int64 // when the keys were loaded
	KeptEvents            int64 // issue_last_events rows, when the keys were loaded
}

// EventsRetention is the instance's events retention (instance_settings,
// set in the admin area), read at each key reload.
func (s *Store) EventsRetention(ctx context.Context) (time.Duration, error) {
	var days int
	err := s.pool.QueryRow(ctx, `select events_days from instance_settings`).Scan(&days)
	return time.Duration(days) * 24 * time.Hour, err
}

// Keys returns the active DSN keys with their project.
func (s *Store) Keys(ctx context.Context) (map[string]Project, error) {
	projects := map[int64]Project{}
	rows, err := s.pool.Query(ctx, `select id, errors_per_minute, transactions_per_minute, logs_per_minute, allowed_origins from projects`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.ErrorsPerMinute, &p.TransactionsPerMinute, &p.LogsPerMinute, &p.AllowedOrigins); err != nil {
			return nil, err
		}
		projects[p.ID] = p
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `select project_id, count(*) from span_groups group by project_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, groups int64
		if err := rows.Scan(&id, &groups); err != nil {
			return nil, err
		}
		if p, ok := projects[id]; ok {
			p.SpanGroups = groups
			projects[id] = p
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	keys := map[string]Project{}
	rows, err = s.pool.Query(ctx, `select project_id, count(*) from issue_last_events group by project_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, kept int64
		if err := rows.Scan(&id, &kept); err != nil {
			return nil, err
		}
		if p, ok := projects[id]; ok {
			p.KeptEvents = kept
			projects[id] = p
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `select public_key, project_id from project_keys where revoked_at is null`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var key string
		var projectID int64
		if err := rows.Scan(&key, &projectID); err != nil {
			return nil, err
		}
		if p, ok := projects[projectID]; ok {
			keys[key] = p
		}
	}
	return keys, rows.Err()
}

// LateAfter is how old a row's timestamp may be, against the time it arrived,
// before ingest stores it at the time it arrived. It must not exceed the
// compress_after of any hypertable ingest writes: a chunk is compressed only
// when all of it is older than compress_after, so rows within LateAfter always
// land in an uncompressed chunk. In a compressed one every insert decompresses
// batches to check the unique index (~1,000 rows/s instead of ~45,000), and a
// public DSN key could stall the shared writer for every project
// (docs/architecture.md, "Sicurezza"). TestIntegrationLateAfterFitsCompression
// fails when the chunk interval or compress_after of events change.
const LateAfter = 24 * time.Hour

// Row is one event ready to be written. OccurredAt is the event's own
// timestamp when TS was moved to the arrival (LateAfter): regressions
// compare it, not TS, with resolved_at. It is not a column of events.
type Row struct {
	TS, ReceivedAt   time.Time
	OccurredAt       time.Time
	ProjectID        int64
	EventID          [16]byte
	Fingerprint      string
	FingerprintParts []string
	Level, Platform  string
	Environment      string // empty is NULL
	Release          string // empty is NULL
	Title, Culprit   string
	TraceID          [16]byte        // zero is NULL
	Transaction      string          // empty is NULL
	User             json.RawMessage // nil is NULL
	Tags             map[string]string
	Payload          []byte
	// Keep: the payload is small enough to keep as the issue's latest event
	// (MaxKeptBytes). KeepNew: and the project may add one for an issue that
	// has none (MaxKeptEvents, counted when the keys were loaded).
	Keep, KeepNew bool
}

// The bounds of issue_last_events, which outlives the events retention: a
// DSN key, public in a browser, could otherwise fill it for good with a new
// issue a request. Real Laravel payloads are about 35 KB.
const (
	MaxKeptEvents = 10_000
	MaxKeptBytes  = 256 << 10
)

type OutcomeKey struct {
	Bucket           time.Time // truncated to the minute
	ProjectID        int64
	Source           string // SourceSDK or SourceServer
	Category, Reason string
}

// Sources of an outcome: a client report of the SDK, or a drop of ingest.
const (
	SourceSDK    = "sdk"
	SourceServer = "server"
)

// Items is what one envelope carried for the telemetry tables, already
// parsed: transactions (from transaction items or span v2 segments), spans,
// check-ins and logs. Events go apart, as Rows.
type Items struct {
	ProjectID    int64
	ReceivedAt   time.Time
	Transactions []*event.Transaction // their Spans are moved to Spans
	Spans        []event.Span
	GroupLimited bool // the project was at its span group limit when the keys were loaded
	CheckIns     []CheckIn
	Logs         []event.Log // their Timestamp already corrected like an event's
	Sessions     []SessionRow
}

// CheckIn is a check-in with the time it is stored at.
type CheckIn struct {
	TS time.Time
	*event.CheckIn
}

// Rows counts the rows the items add: buffer limits are in rows.
func (t Items) Rows() int {
	return len(t.Transactions) + len(t.Spans) + len(t.CheckIns) + len(t.Logs) + len(t.Sessions)
}

// Result counts what a batch changed.
type Result struct {
	Inserted, NewIssues, Regressed int64
	Transactions, Spans            int64
	Repeats, GroupLimited          int64 // query_repeats rows written; spans moved to group 0
	CheckIns, MonitorLimited       int64 // check-ins written; dropped over the monitor limit
	Logs, Sessions                 int64
}

var stagingColumns = []string{"ts", "occurred_at", "received_at", "project_id", "event_id", "fingerprint", "fingerprint_parts",
	"level", "platform", "environment", "release", "title", "culprit", "trace_id", "transaction", "user", "tags", "payload", "keep", "keep_new"}

// Write stores a batch in one transaction (docs/architecture.md,
// "Elaborazione nell'ingestion"): events through a staging table without
// duplicates, the issues they belong to, the outbox, and client outcomes.
func (s *Store) Write(ctx context.Context, rows []Row, traces []Items, outcomes map[OutcomeKey]int64) (Result, error) {
	var res Result
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if len(rows) > 0 {
			if err := writeEvents(ctx, tx, rows, &res); err != nil {
				return err
			}
		}
		if len(traces) > 0 {
			if err := writeTraces(ctx, tx, traces, &res); err != nil {
				return err
			}
			if err := writeCheckIns(ctx, tx, traces, &res); err != nil {
				return err
			}
			if err := writeLogs(ctx, tx, traces, &res); err != nil {
				return err
			}
			if err := writeSessions(ctx, tx, traces, &res); err != nil {
				return err
			}
		}
		if len(outcomes) > 0 {
			return writeOutcomes(ctx, tx, outcomes)
		}
		return nil
	})
	return res, err
}

func writeEvents(ctx context.Context, tx pgx.Tx, rows []Row, res *Result) error {
	_, err := tx.Exec(ctx, `
		create temp table staging (
			ts timestamptz, occurred_at timestamptz, received_at timestamptz, project_id bigint, event_id uuid, fingerprint char(32),
			fingerprint_parts jsonb, level text, platform text, environment text, release text, title text,
			culprit text, trace_id uuid, transaction text, "user" jsonb, tags jsonb, payload jsonb, keep boolean, keep_new boolean,
			inserted boolean not null default false,
			issue_fingerprint char(32)
		) on commit drop`)
	if err != nil {
		return err
	}

	// A retried envelope may repeat an event inside the same batch. OccurredAt,
	// because a late event's TS is the arrival of each copy.
	type key struct {
		project int64
		id      [16]byte
		ts      time.Time
	}
	seen := make(map[key]bool, len(rows))
	src := make([][]any, 0, len(rows))
	oldest := time.Now()
	for _, r := range rows {
		k := key{r.ProjectID, r.EventID, r.OccurredAt}
		if seen[k] {
			continue
		}
		seen[k] = true
		if r.ReceivedAt.Before(oldest) {
			oldest = r.ReceivedAt
		}
		parts, _ := json.Marshal(r.FingerprintParts)
		tags, _ := json.Marshal(r.Tags)
		src = append(src, []any{r.TS, r.OccurredAt, r.ReceivedAt, r.ProjectID, r.EventID, r.Fingerprint, json.RawMessage(parts),
			r.Level, r.Platform, nullable(r.Environment), nullable(r.Release), r.Title, r.Culprit,
			nullableID(r.TraceID), nullable(r.Transaction), nullableJSON(r.User), json.RawMessage(tags), json.RawMessage(r.Payload),
			r.Keep, r.Keep && r.KeepNew})
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"staging"}, stagingColumns, pgx.CopyFromRows(src)); err != nil {
		return err
	}

	// A row stored at its arrival (late, or without a usable timestamp) has a
	// new ts on every retry, so the unique index cannot see a second copy: look
	// for it among the events of the last LateAfter. The bound is a constant,
	// so the probe skips compressed chunks; a retry more than LateAfter after
	// the first copy is stored again.
	if _, err := tx.Exec(ctx, `
		delete from staging s using events e
		where s.ts = s.received_at and e.ts >= $1
		  and e.project_id = s.project_id and e.event_id = s.event_id`, oldest.Add(-LateAfter)); err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `
		with ins as (
			insert into events (ts, received_at, project_id, event_id, fingerprint, level, platform, environment,
			                    release, title, culprit, trace_id, transaction, "user", tags, payload)
			select ts, received_at, project_id, event_id, fingerprint, level, platform, environment,
			       release, title, culprit, trace_id, transaction, "user", tags, payload
			from staging
			on conflict (project_id, event_id, ts) do nothing
			returning project_id, event_id, ts
		)
		update staging s set inserted = true,
			issue_fingerprint = coalesce((select i.fingerprint from issue_aliases a join issues i on i.id = a.issue_id
				where a.project_id = s.project_id and a.fingerprint = s.fingerprint), s.fingerprint)
		from ins where s.project_id = ins.project_id and s.event_id = ins.event_id and s.ts = ins.ts`)
	if err != nil {
		return err
	}
	if res.Inserted = tag.RowsAffected(); res.Inserted == 0 {
		return nil
	}

	// An event goes to the issue of its fingerprint, or to the one it was merged
	// into (issue_aliases): issue_fingerprint, set above in the statement that
	// marks the rows inserted. The event keeps its own fingerprint.
	//
	// Regressions first: the upsert below must not see them as resolved. An
	// event that occurred before the resolution, arriving late, leaves the issue
	// resolved: occurred_at, because ts of an old event is its arrival.
	tag, err = tx.Exec(ctx, `
		with regressed as (
			update issues i set status = 'unresolved', resolved_at = null, regressed_at = now(), updated_at = now()
			from (select project_id, issue_fingerprint as fingerprint, max(occurred_at) as ts from staging where inserted group by 1, 2) g
			where i.project_id = g.project_id and i.fingerprint = g.fingerprint and i.status = 'resolved'
			  and (i.resolved_at is null or g.ts > i.resolved_at)
			returning i.id, i.project_id, i.fingerprint
		)
		insert into issue_activity (issue_id, kind, environments)
		select r.id, 'regressed', `+batchEnvironments+` from regressed r`)
	if err != nil {
		return err
	}
	res.Regressed = tag.RowsAffected()

	// created_at = now() holds only for rows inserted by this transaction:
	// now() is the transaction's start time and the update leaves created_at alone.
	// The upsert returns each issue's id and fingerprint, which the per-environment
	// counts and the outbox take from it.
	err = tx.QueryRow(ctx, `
		with upserted as (
			insert into issues (project_id, fingerprint, fingerprint_parts, title, culprit, level, platform,
			                    first_seen, last_seen, times_seen, first_release, last_release, created_at, updated_at)
			select project_id, issue_fingerprint,
			       (array_agg(fingerprint_parts order by ts))[1],
			       (array_agg(title order by ts))[1],
			       (array_agg(culprit order by ts))[1],
			       (array_agg(level order by ts))[1],
			       (array_agg(platform order by ts))[1],
			       min(ts), max(ts), count(*),
			       (array_agg(release order by ts) filter (where release is not null))[1],
			       (array_agg(release order by ts desc) filter (where release is not null))[1],
			       now(), now()
			from staging where inserted
			group by project_id, issue_fingerprint
			order by project_id, issue_fingerprint
			on conflict (project_id, fingerprint) do update set
				times_seen = issues.times_seen + excluded.times_seen,
				last_seen = greatest(issues.last_seen, excluded.last_seen),
				last_release = coalesce(excluded.last_release, issues.last_release),
				updated_at = now()
			returning id, project_id, fingerprint, created_at = now() as created
		),
		environments as (
			insert into issue_environments (issue_id, environment, first_seen, last_seen, times_seen)
			select u.id, coalesce(s.environment, ''), min(s.ts), max(s.ts), count(*)
			from staging s join upserted u on u.project_id = s.project_id and u.fingerprint = s.issue_fingerprint
			where s.inserted
			group by u.id, coalesce(s.environment, '')
			order by 1, 2
			on conflict (issue_id, environment) do update set
				first_seen = least(issue_environments.first_seen, excluded.first_seen),
				last_seen = greatest(issue_environments.last_seen, excluded.last_seen),
				times_seen = issue_environments.times_seen + excluded.times_seen
		),
		kept as (
			insert into issue_last_events (issue_id, project_id, event_id, ts, received_at, level, platform,
			                               environment, release, trace_id, payload)
			select distinct on (u.id) u.id, s.project_id, s.event_id, s.ts, s.received_at, s.level, s.platform,
			       s.environment, s.release, s.trace_id, s.payload
			from staging s join upserted u on u.project_id = s.project_id and u.fingerprint = s.issue_fingerprint
			where s.inserted and (s.keep_new or s.keep and exists (select 1 from issue_last_events k where k.issue_id = u.id))
			order by u.id, s.ts desc, s.event_id desc
			on conflict (issue_id) do update set
				event_id = excluded.event_id, ts = excluded.ts, received_at = excluded.received_at,
				level = excluded.level, platform = excluded.platform, environment = excluded.environment,
				release = excluded.release, trace_id = excluded.trace_id, payload = excluded.payload
			where issue_last_events.ts < excluded.ts - interval '`+keptEvery+`'
		),
		activity as (
			insert into issue_activity (issue_id, kind, environments)
			select r.id, 'new', `+batchEnvironments+` from upserted r where created
			returning 1
		)
		select count(*) from activity`).Scan(&res.NewIssues)
	return err
}

// keptEvery is how much newer an event must be to replace an issue's kept
// latest event (issue_last_events): a frequent issue rewrites its row, a
// whole payload, at most once in this interval. The row matters only once
// the issue's events are past the retention, which is days.
const keptEvery = "1 hour"

// batchEnvironments are the environments of the batch's inserted events of
// the issue r, for the outbox: alert rules filter on them.
const batchEnvironments = `(select array_agg(distinct coalesce(s.environment, '') order by coalesce(s.environment, ''))
	from staging s where s.inserted and s.project_id = r.project_id and s.issue_fingerprint = r.fingerprint)`

func writeOutcomes(ctx context.Context, tx pgx.Tx, outcomes map[OutcomeKey]int64) error {
	n := len(outcomes)
	buckets, projects := make([]time.Time, 0, n), make([]int64, 0, n)
	sources, categories, reasons, quantities := make([]string, 0, n), make([]string, 0, n), make([]string, 0, n), make([]int64, 0, n)
	for k, q := range outcomes {
		buckets, projects, sources = append(buckets, k.Bucket), append(projects, k.ProjectID), append(sources, k.Source)
		categories, reasons, quantities = append(categories, k.Category), append(reasons, k.Reason), append(quantities, q)
	}
	_, err := tx.Exec(ctx, `
		insert into client_outcomes (bucket, project_id, source, category, reason, quantity)
		select * from unnest($1::timestamptz[], $2::bigint[], $3::text[], $4::text[], $5::text[], $6::bigint[])
		on conflict (project_id, bucket, source, category, reason)
		do update set quantity = least(client_outcomes.quantity + excluded.quantity, `+strconv.FormatInt(MaxQuantity, 10)+`)`,
		buckets, projects, sources, categories, reasons, quantities)
	return err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullableID(id [16]byte) any {
	if id == [16]byte{} {
		return nil
	}
	return id
}

func nullableInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func nullableJSON(b json.RawMessage) any {
	if b == nil {
		return nil
	}
	return b
}

// MaxQuantity is where an outcome's quantity stops counting: SDKs send
// quantities, and a sum past bigint would fail every batch with that key
// (docs/security-review.md, ingest 8).
const MaxQuantity = 1 << 50

// Refused reports whether the database refused a write for the rows it held:
// a value out of range or of the wrong form (SQLSTATE class 22), a broken
// constraint (23), a row past a limit such as an index's width (54). Such a
// failure is the batch's own; the next batch would succeed. Errors that hit
// every write (a missing grant or table, a deadlock, a connection) are not.
func Refused(err error) bool {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code[:2] {
		case "22", "23", "54":
			return true
		}
	}
	return false
}
