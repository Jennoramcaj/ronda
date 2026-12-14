package telemetry

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"go.laravel.com/db"
)

// LogLevels are the levels of a log, in order (docs/architecture.md, "Job,
// monitor e log").
var LogLevels = []string{"trace", "debug", "info", "warn", "error", "fatal"}

// LogPeriods are the periods of the log search: an hour by default, at most
// a week. A search for a missing term reads every row of the period.
var LogPeriods = []string{"1h", "6h", "24h", "7d"}

// LogSearchTimeout bounds a log search (docs/architecture.md, "Viste della
// 3B"): an ILIKE on a body without index reads about a million rows a second.
var LogSearchTimeout = 5 * time.Second

// ErrLogSearchTimeout is a search that ran out of LogSearchTimeout.
var ErrLogSearchTimeout = ErrTimeout

// ErrTimeout is a read that ran past its statement timeout (ReadOnly).
var ErrTimeout = errors.New("the query took too long")

// LogPageSize is how many logs a page of the search holds.
const LogPageSize = 50

// LogFilter is the log search in the query string. Level is a comma-separated
// list; Attribute and Value search one attribute; BeforeTS and BeforeID are
// the last log of the previous page (keyset on ts, id).
type LogFilter struct {
	Environment string `json:"environment"`
	Period      string `json:"period"`
	Level       string `json:"level"`
	Query       string `json:"query"`
	Trace       string `json:"trace"`
	Attribute   string `json:"attribute"`
	Value       string `json:"value"`
	BeforeTS    string `json:"before_ts"`
	BeforeID    string `json:"before_id"`
	From        string `json:"from"` // a custom range, RFC 3339 (CustomRange)
	To          string `json:"to"`
	// Limit is the size of a page, LogPageSize when 0; at most MaxLogPage.
	Limit int `json:"-"`
}

// MaxLogPage is the largest page of the search (the MCP server's).
const MaxLogPage = 100

// Normalize keeps the whitelisted values, and drops what is too long or not
// well formed.
func (f LogFilter) Normalize() LogFilter {
	if !slices.Contains(LogPeriods, f.Period) {
		f.Period = "1h"
	}
	var levels []string
	for _, l := range strings.Split(f.Level, ",") {
		if slices.Contains(LogLevels, l) && !slices.Contains(levels, l) {
			levels = append(levels, l)
		}
	}
	f.Level = strings.Join(levels, ",")
	if len(f.Environment) > 200 {
		f.Environment = ""
	}
	if len(f.Query) > 200 {
		f.Query = ""
	}
	if len(f.From) > 40 || len(f.To) > 40 {
		f.From, f.To = "", ""
	}
	if f.Trace = strings.ReplaceAll(strings.ToLower(f.Trace), "-", ""); !isHex(f.Trace, 32) {
		f.Trace = ""
	}
	if len(f.Attribute) > 200 || len(f.Value) > 2000 || f.Attribute == "" {
		f.Attribute, f.Value = "", ""
	}
	f.Limit = min(max(f.Limit, 0), MaxLogPage)
	if _, err := time.Parse(time.RFC3339Nano, f.BeforeTS); err != nil || !isUUID(f.BeforeID) {
		f.BeforeTS, f.BeforeID = "", ""
	}
	return f
}

// Levels is the levels of the filter; none is every level.
func (f LogFilter) Levels() []string {
	if f.Level == "" {
		return nil
	}
	return strings.Split(f.Level, ",")
}

// LogRow is a log as the views show it: its body and attributes are text and
// simple values, bounded by ingest (8 KB, 100 attributes of 2 KB).
type LogRow struct {
	ID          string          `json:"id"`
	TS          time.Time       `json:"ts"`
	Level       string          `json:"level"`
	Body        string          `json:"body"`
	Template    string          `json:"template"`
	Environment string          `json:"environment"`
	Release     string          `json:"release"`
	TraceID     string          `json:"trace_id" db:"trace_id"`
	SpanID      string          `json:"span_id" db:"span_id"`
	Attributes  json.RawMessage `json:"attributes"`
}

const logColumns = `id::text as id, ts, level, body, coalesce(template, '') as template,
	coalesce(environment, '') as environment, coalesce(release, '') as release,
	coalesce(replace(trace_id::text, '-', ''), '') as trace_id,
	coalesce(lpad(to_hex(span_id), 16, '0'), '') as span_id, attributes`

// LogPage is a page of the search, newest first; Older tells whether the
// search goes on. There is no total: counting would read the whole period.
type LogPage struct {
	Logs  []LogRow `json:"logs"`
	Older bool     `json:"older"`
}

// SearchLogs is a page of a project's logs in the range matching the filter.
// It runs in a read-only transaction whose statement_timeout is
// LogSearchTimeout, and returns ErrLogSearchTimeout when that runs out.
func SearchLogs(ctx context.Context, projectID int64, f LogFilter, r Range) (LogPage, error) {
	filter, args := r.within("ts", projectID, f.Environment)
	var sql strings.Builder
	sql.WriteString(`select ` + logColumns + ` from logs where` + filter)
	if levels := f.Levels(); levels != nil {
		sql.WriteString(` and level in (?)`)
		args = append(args, db.In(levels))
	}
	if f.Query != "" {
		sql.WriteString(` and body ilike ?`)
		args = append(args, "%"+escapeLike(f.Query)+"%")
	}
	if f.Trace != "" {
		sql.WriteString(` and trace_id = ?::uuid`)
		args = append(args, f.Trace)
	}
	if f.Attribute != "" {
		values := attributeValues(f.Attribute, f.Value)
		sql.WriteString(` and (attributes @> ?::jsonb` + strings.Repeat(` or attributes @> ?::jsonb`, len(values)-1) + `)`)
		args = append(args, values...)
	}
	if f.BeforeTS != "" {
		sql.WriteString(` and (ts, id) < (?::timestamptz, ?::uuid)`)
		args = append(args, f.BeforeTS, f.BeforeID)
	}
	size := cmp.Or(f.Limit, LogPageSize)
	sql.WriteString(` order by ts desc, id desc limit ?`)
	args = append(args, size+1)

	var rows []LogRow
	err := ReadOnly(ctx, LogSearchTimeout, func(ctx context.Context) (err error) {
		rows, err = db.Select[LogRow](ctx, sql.String(), args...)
		return err
	})
	if err != nil {
		return LogPage{}, err
	}
	page := LogPage{Logs: rows, Older: len(rows) > size}
	if page.Older {
		page.Logs = rows[:size]
	}
	return page, nil
}

// attributeValues are the JSON documents an attribute filter contains: the
// value as text and, when it reads as one, as a number or a boolean, since
// ingest keeps the attribute's type.
func attributeValues(key, value string) []any {
	doc := func(v any) any {
		b, _ := json.Marshal(map[string]any{key: v})
		return string(b)
	}
	out := []any{doc(value)}
	if n, err := strconv.ParseFloat(value, 64); err == nil {
		out = append(out, doc(json.Number(strconv.FormatFloat(n, 'g', -1, 64))))
	}
	if b, err := strconv.ParseBool(value); err == nil && (value == "true" || value == "false") {
		out = append(out, doc(b))
	}
	return out
}

// errReadOnlyDone ends a read-only transaction by rolling it back: it wrote
// nothing, and a rollback also drops its settings when it is a savepoint (a
// test's transaction), where a release would keep them.
var errReadOnlyDone = errors.New("read-only transaction done")

// ReadOnly runs fn in a read-only transaction with a statement timeout.
func ReadOnly(ctx context.Context, timeout time.Duration, fn func(context.Context) error) error {
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `set transaction read only`); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, fmt.Sprintf(`set local statement_timeout = %d`, max(1, timeout.Milliseconds()))); err != nil {
			return err
		}
		if err := fn(ctx); err != nil {
			return err
		}
		return errReadOnlyDone
	})
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, errReadOnlyDone):
		return nil
	case errors.As(err, &pg) && pg.Code == "57014": // query_canceled: the statement timeout
		return ErrTimeout
	}
	return err
}

// LogBucket is a bar of the log histogram: the logs of each level.
type LogBucket struct {
	T     time.Time `json:"t"`
	Trace int64     `json:"trace"`
	Debug int64     `json:"debug"`
	Info  int64     `json:"info"`
	Warn  int64     `json:"warn"`
	Error int64     `json:"error"`
	Fatal int64     `json:"fatal"`
}

// LogHistogram counts a project's logs per bucket and level from
// log_counts_1m, filtered by environment and levels only: the text and
// attribute filters would need the raw rows.
func LogHistogram(ctx context.Context, projectID int64, environment string, levels []string, r Range) ([]LogBucket, error) {
	filter, args := r.within("bucket", projectID, environment)
	if levels != nil {
		filter += ` and level in (?)`
		args = append(args, db.In(levels))
	}
	bucket, bargs := r.bucketOf("bucket")
	var cols strings.Builder
	for _, l := range LogLevels {
		fmt.Fprintf(&cols, `, coalesce(sum(count) filter (where level = '%s'), 0) as %s`, l, l)
	}
	rows, err := db.Select[LogBucket](ctx, `
		select `+bucket+` as t`+cols.String()+`
		from aggregates.log_counts_1m where`+filter+`
		group by 1`, append(bargs, args...)...)
	if err != nil {
		return nil, err
	}
	return fillBuckets(r, rows, func(b *LogBucket) *time.Time { return &b.T }), nil
}

// LogEnvironments are the environments of a project's logs in the last 7
// days, for the filter.
func LogEnvironments(ctx context.Context, projectID int64, now time.Time) ([]string, error) {
	return db.Select[string](ctx, `
		select distinct coalesce(environment, '') from aggregates.log_counts_1m
		where project_id = ? and bucket >= ? order by 1 limit 50`, projectID, now.Add(-7*24*time.Hour))
}

// TraceLogLimit is how many logs a trace shows.
const TraceLogLimit = 500

// TraceLogs are the logs of a trace in an organization's projects between
// from and to, oldest first, at most limit.
func TraceLogs(ctx context.Context, organizationID int64, traceID string, from, to time.Time, limit int) ([]LogRow, error) {
	return db.Select[LogRow](ctx, `
		select `+logColumns+` from logs
		where project_id in (select id from projects where organization_id = ? and deletion_requested_at is null)
		  and trace_id = ?::uuid and ts >= ? and ts < ?
		order by ts, id limit ?`, organizationID, traceID, from, to, limit)
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

func isUUID(s string) bool {
	return len(s) == 36 && isHex(strings.ReplaceAll(s, "-", ""), 32) && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-'
}

// SearchSlots bounds the log text searches running at once in this process,
// in all and per user: a search may hold a database connection for up to
// LogSearchTimeout, and the dashboard's pool is shared by every page.
type SearchSlots struct {
	mu             sync.Mutex
	total, perUser int
	running        int
	byUser         map[int64]int
}

// NewSearchSlots allows total searches at once, perUser of them by one user.
func NewSearchSlots(total, perUser int) *SearchSlots {
	return &SearchSlots{total: max(1, total), perUser: max(1, perUser), byUser: map[int64]int{}}
}

// Acquire takes a slot for user, or reports false at once when none is free:
// the caller answers without searching. release gives the slot back.
func (s *SearchSlots) Acquire(user int64) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running >= s.total || s.byUser[user] >= s.perUser {
		return nil, false
	}
	s.running++
	s.byUser[user]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.running--
			if s.byUser[user]--; s.byUser[user] == 0 {
				delete(s.byUser, user)
			}
		})
	}, true
}
