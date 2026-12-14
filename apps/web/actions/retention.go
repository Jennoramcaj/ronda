package actions

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// Retention is the instance retention in days, per kind of data
// (docs/architecture.md, "Retention"). The bounds are also constraints on
// instance_settings.
type Retention struct {
	Spans        int `json:"spans" db:"spans_days"`
	Events       int `json:"events" db:"events_days"`
	Transactions int `json:"transactions" db:"transactions_days"`
	Logs         int `json:"logs" db:"logs_days"`
	CheckIns     int `json:"check_ins" db:"check_ins_days"`
	Minute       int `json:"minute" db:"minute_days"`
	Hour         int `json:"hour" db:"hour_days"`
	Day          int `json:"day" db:"day_days"`
}

// RetentionBounds are the days each kind may keep, min and max.
var RetentionBounds = map[string][2]int{
	"spans": {1, 30}, "events": {7, 90}, "transactions": {7, 90}, "logs": {7, 90}, "check_ins": {7, 90},
	"minute": {7, 90}, "hour": {30, 400}, "day": {90, 800},
}

func (r Retention) byKind() map[string]int {
	return map[string]int{
		"spans": r.Spans, "events": r.Events, "transactions": r.Transactions, "logs": r.Logs, "check_ins": r.CheckIns,
		"minute": r.Minute, "hour": r.Hour, "day": r.Day,
	}
}

// retentionKinds maps the hypertables with a retention policy to their kind;
// aggregates go by their suffix. client_outcomes keeps its fixed 30 days.
var retentionKinds = map[string]string{
	"public.spans": "spans", "public.events": "events", "public.session_updates": "events",
	"public.transactions": "transactions", "public.query_repeats": "transactions",
	"public.logs": "logs", "public.check_ins": "check_ins", "public.client_outcomes": "",
}

// RetentionKind is the kind of a hypertable or aggregate, "" for none.
func RetentionKind(schema, name string) (string, bool) {
	if schema == "aggregates" {
		switch {
		case strings.HasSuffix(name, "_1m"):
			return "minute", true
		case strings.HasSuffix(name, "_1h"):
			return "hour", true
		case strings.HasSuffix(name, "_1d"):
			return "day", true
		}
		return "", false
	}
	kind, ok := retentionKinds[schema+"."+name]
	return kind, ok
}

// RetentionSettings is the current retention, with who changed it last.
type RetentionSettings struct {
	Retention
	UpdatedBy *string    `json:"updated_by" db:"updated_by"`
	UpdatedAt *time.Time `json:"updated_at" db:"updated_at"`
}

func CurrentRetention(ctx context.Context) (RetentionSettings, error) {
	return db.SelectOne[RetentionSettings](ctx, `
		select s.spans_days, s.events_days, s.transactions_days, s.logs_days, s.check_ins_days,
		       s.minute_days, s.hour_days, s.day_days, u.name as updated_by, s.updated_at
		from instance_settings s left join users u on u.id = s.updated_by`)
}

// Valid reports whether every value is within its bounds and each aggregate
// level keeps at least as long as the one below, as the form requires.
func (r Retention) Valid() bool {
	for kind, days := range r.byKind() {
		if b := RetentionBounds[kind]; days < b[0] || days > b[1] {
			return false
		}
	}
	return r.Hour >= r.Minute && r.Day >= r.Hour
}

// Decreases are the kinds whose retention next keeps fewer days than now.
func (r Retention) Decreases(from Retention) []string {
	var out []string
	now := from.byKind()
	for kind, days := range r.byKind() {
		if days < now[kind] {
			out = append(out, kind)
		}
	}
	return out
}

type retentionJob struct {
	JobID  int64  `db:"job_id"`
	Schema string `db:"hypertable_schema"`
	Name   string `db:"hypertable_name"`
}

func retentionJobs(ctx context.Context) ([]retentionJob, error) {
	return db.Select[retentionJob](ctx, `select job_id, hypertable_schema, hypertable_name
		from timescaledb_information.jobs where proc_name = 'policy_retention' order by job_id`)
}

// SetRetention saves the retention and changes the TimescaleDB policies to
// it, in one transaction: the next run of each policy drops whole chunks
// past the new limit. The bounds are checked by the table's constraints too.
func SetRetention(ctx context.Context, r Retention, userID int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `
			update instance_settings set spans_days = ?, events_days = ?, transactions_days = ?, logs_days = ?,
				check_ins_days = ?, minute_days = ?, hour_days = ?, day_days = ?, updated_by = ?, updated_at = ?`,
			r.Spans, r.Events, r.Transactions, r.Logs, r.CheckIns, r.Minute, r.Hour, r.Day, userID, date.Now(ctx)); err != nil {
			return err
		}
		jobs, err := retentionJobs(ctx)
		if err != nil {
			return err
		}
		days := r.byKind()
		for _, j := range jobs {
			kind, ok := RetentionKind(j.Schema, j.Name)
			if !ok {
				return fmt.Errorf("retention policy of %s.%s has no kind", j.Schema, j.Name)
			}
			if kind == "" {
				continue
			}
			if _, err := db.Exec(ctx, `select alter_job(job_id, config => jsonb_set(config, '{drop_after}', to_jsonb(?::text)))
				from timescaledb_information.jobs where job_id = ?`, fmt.Sprintf("%d days", days[kind]), j.JobID); err != nil {
				return err
			}
		}
		return nil
	})
}

// RetentionDeletes estimates, per kind that decreases, the bytes the next
// policy run would drop: the chunks wholly past the new limit, compressed
// size where compressed.
func RetentionDeletes(ctx context.Context, from, to Retention) (map[string]int64, error) {
	out := map[string]int64{}
	decreases := to.Decreases(from)
	if len(decreases) == 0 {
		return out, nil
	}
	jobs, err := retentionJobs(ctx)
	if err != nil {
		return nil, err
	}
	days := to.byKind()
	for _, kind := range decreases {
		out[kind] = 0
	}
	for _, j := range jobs {
		kind, _ := RetentionKind(j.Schema, j.Name)
		if _, ok := out[kind]; !ok || kind == "" {
			continue
		}
		rel := fmt.Sprintf("%q.%q", j.Schema, j.Name)
		bytes, err := db.SelectOne[int64](ctx, `
			select coalesce(sum(d.total_bytes), 0)::bigint from chunks_detailed_size(?::regclass) d
			where format('%I.%I', d.chunk_schema, d.chunk_name)::regclass in (select show_chunks(?::regclass, older_than => ?::interval))`,
			rel, rel, fmt.Sprintf("%d days", days[kind]))
		if err != nil {
			return nil, err
		}
		out[kind] += bytes
	}
	return out, nil
}

// StorageRow is the space of a hypertable or continuous aggregate.
type StorageRow struct {
	Name         string     `json:"name"`
	Aggregate    bool       `json:"aggregate"`
	TotalBytes   int64      `json:"total_bytes" db:"total_bytes"`
	BeforeBytes  *int64     `json:"before_compression_bytes" db:"before_bytes"`
	AfterBytes   *int64     `json:"after_compression_bytes" db:"after_bytes"`
	Uncompressed int64      `json:"uncompressed_bytes" db:"uncompressed_bytes"`
	Chunks       int64      `json:"chunks"`
	Compressed   int64      `json:"compressed_chunks" db:"compressed_chunks"`
	Oldest       *time.Time `json:"oldest"`
	Newest       *time.Time `json:"newest"`
}

// Storage is the space of every hypertable and aggregate, largest first; an
// aggregate's is its materialization hypertable's.
// Compressed bytes are the compressed chunks' size; uncompressed, what the
// chunks not yet compressed take.
func Storage(ctx context.Context) ([]StorageRow, error) {
	return db.Select[StorageRow](ctx, `
		select h.name, h.aggregate, d.total_bytes,
		       c.before_compression_total_bytes as before_bytes, c.after_compression_total_bytes as after_bytes,
		       greatest(d.total_bytes - coalesce(c.after_compression_total_bytes, 0), 0) as uncompressed_bytes,
		       ch.chunks, ch.compressed_chunks, ch.oldest, ch.newest
		from (
			select format('%I.%I', hypertable_schema, hypertable_name) as name, false as aggregate,
			       hypertable_schema as s, hypertable_name as t
			from timescaledb_information.hypertables where hypertable_schema = 'public'
			union all
			select format('%I.%I', view_schema, view_name), true, materialization_hypertable_schema, materialization_hypertable_name
			from timescaledb_information.continuous_aggregates
		) h
		cross join lateral hypertable_detailed_size(format('%I.%I', h.s, h.t)::regclass) d
		left join lateral hypertable_compression_stats(format('%I.%I', h.s, h.t)::regclass) c on true
		cross join lateral (
			select count(*) as chunks, count(*) filter (where k.is_compressed) as compressed_chunks,
			       min(k.range_start) as oldest, max(k.range_end) as newest
			from timescaledb_information.chunks k where k.hypertable_schema = h.s and k.hypertable_name = h.t
		) ch
		order by d.total_bytes desc, h.name`)
}

// DatabaseSize is the size of the whole database, in bytes.
func DatabaseSize(ctx context.Context) (int64, error) {
	return db.SelectOne[int64](ctx, `select pg_database_size(current_database())`)
}

// InstanceUser is a user as the admin area lists them.
type InstanceUser struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Email         string     `json:"email"`
	IsAdmin       bool       `json:"is_admin" db:"is_admin"`
	TwoFactor     bool       `json:"two_factor" db:"two_factor"`
	LastLoginAt   *time.Time `json:"last_login_at" db:"last_login_at"`
	Organizations []string   `json:"organizations"`
}

func InstanceUsers(ctx context.Context) ([]InstanceUser, error) {
	return db.Select[InstanceUser](ctx, `
		select u.id, u.name, u.email, u.is_admin,
		       u.two_factor_confirmed_at is not null and u.two_factor_secret is not null as two_factor,
		       u.last_login_at,
		       coalesce(array_agg(o.name order by o.name) filter (where o.id is not null), '{}') as organizations
		from users u
		left join organization_user ou on ou.user_id = u.id
		left join organizations o on o.id = ou.organization_id
		group by u.id order by u.name, u.id`)
}
