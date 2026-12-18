package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// MaxMonitors is how many monitors a project may have: slugs come from SDKs.
const MaxMonitors = 1000

// MonitorLimitReason counts in client_outcomes the check-ins of new slugs of
// a project at its monitor limit.
const MonitorLimitReason = "monitor_limit"

var checkInColumns = []string{"ts", "project_id", "environment", "monitor_id", "check_in_id", "status", "duration_ms", "trace_id"}

var checkInStagingColumns = []string{"ts", "project_id", "environment", "slug", "check_in_id", "status", "duration_ms", "trace_id",
	"schedule_type", "schedule_value", "schedule_unit", "timezone", "checkin_margin", "max_runtime", "received_at"}

// writeCheckIns stores check-ins and keeps their monitors up to date
// (docs/architecture.md, "Jobs, monitors and logs"): a new slug creates its
// monitor, up to MaxMonitors per project; a check-in already stored (a
// resent envelope) changes nothing; the newest check-in of a monitor sets
// its last check-in and, when it carries one, its configuration. Monitor
// state is the worker's: ingest never writes it, nor can it.
func writeCheckIns(ctx context.Context, tx pgx.Tx, items []Items, res *Result) error {
	var src [][]any
	for _, it := range items {
		for _, c := range it.CheckIns {
			var duration any
			if c.DurationMS != nil {
				duration = *c.DurationMS
			}
			row := []any{c.TS, it.ProjectID, c.Environment, c.MonitorSlug, c.CheckInID, c.Status, duration, nullableID(c.TraceID),
				nil, nil, nil, nil, nil, nil, it.ReceivedAt}
			if cfg := c.Config; cfg != nil {
				row[8], row[9], row[10], row[11], row[12], row[13] = cfg.ScheduleType, cfg.ScheduleValue, nullable(cfg.ScheduleUnit),
					cfg.Timezone, cfg.CheckinMargin, cfg.MaxRuntime
			}
			src = append(src, row)
		}
	}
	if len(src) == 0 {
		return nil
	}

	_, err := tx.Exec(ctx, `
		create temp table checkin_staging (
			ts timestamptz, project_id bigint, environment text, slug text, check_in_id uuid, status text,
			duration_ms double precision, trace_id uuid, schedule_type text, schedule_value text, schedule_unit text,
			timezone text, checkin_margin integer, max_runtime integer, received_at timestamptz,
			monitor_id bigint, inserted boolean not null default false
		) on commit drop`)
	if err != nil {
		return err
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"checkin_staging"}, checkInStagingColumns, pgx.CopyFromRows(src)); err != nil {
		return err
	}

	// New monitors, numbered per project so a batch of new slugs stops at the limit too.
	_, err = tx.Exec(ctx, `
		insert into monitors (project_id, environment, slug)
		select project_id, environment, slug from (
			select n.project_id, n.environment, n.slug,
				row_number() over (partition by n.project_id order by n.environment, n.slug) as rn,
				(select count(*) from monitors m where m.project_id = n.project_id) as existing
			from (
				select distinct s.project_id, s.environment, s.slug from checkin_staging s
				where not exists (select 1 from monitors m
					where m.project_id = s.project_id and m.environment = s.environment and m.slug = s.slug)
			) n
		) c
		where existing + rn <= $1
		order by project_id, environment, slug
		on conflict (project_id, environment, slug) do nothing`, MaxMonitors)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		update checkin_staging s set monitor_id = m.id from monitors m
		where m.project_id = s.project_id and m.environment = s.environment and m.slug = s.slug`)
	if err != nil {
		return err
	}
	if err := countMonitorLimited(ctx, tx, res); err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `
		with ins as (
			insert into check_ins (`+columnList(checkInColumns)+`)
			select `+columnList(checkInColumns)+` from checkin_staging where monitor_id is not null
			on conflict (project_id, check_in_id, status, ts) do nothing
			returning project_id, check_in_id, status, ts
		)
		update checkin_staging s set inserted = true
		from ins where s.project_id = ins.project_id and s.check_in_id = ins.check_in_id and s.status = ins.status and s.ts = ins.ts`)
	if err != nil {
		return err
	}
	if res.CheckIns = tag.RowsAffected(); res.CheckIns == 0 {
		return nil
	}

	// The newest inserted check-in of each monitor; at the same second (sent_at
	// has no fraction) a final status wins over in_progress. It counts only if
	// newer than what the monitor has: a late check-in moves nothing back.
	// Configuration first, while last_checkin_at still tells which is newer.
	// updated_at is the clock at the update, after any lock of the worker:
	// the worker re-evaluates a monitor changed after its evaluation began.
	const newest = `
		with latest as (
			select distinct on (monitor_id) * from checkin_staging where inserted
			order by monitor_id, ts desc, status = 'in_progress'
		)`
	const isNewer = `(m.last_checkin_at is null or l.ts > m.last_checkin_at or (l.ts = m.last_checkin_at and l.status <> 'in_progress'))`
	_, err = tx.Exec(ctx, newest+`
		update monitors m set schedule_type = l.schedule_type, schedule_value = l.schedule_value, schedule_unit = l.schedule_unit,
			timezone = l.timezone, checkin_margin = l.checkin_margin, max_runtime = l.max_runtime, updated_at = clock_timestamp()
		from latest l
		where m.id = l.monitor_id and l.schedule_type is not null and `+isNewer)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, newest+`
		update monitors m set last_checkin_at = l.ts, last_status = l.status, updated_at = clock_timestamp()
		from latest l
		where m.id = l.monitor_id and `+isNewer)
	return err
}

// countMonitorLimited drops the check-ins left without a monitor and counts
// them, per project, at the minute they arrived.
func countMonitorLimited(ctx context.Context, tx pgx.Tx, res *Result) error {
	rows, err := tx.Query(ctx, `
		with dropped as (delete from checkin_staging where monitor_id is null returning project_id, received_at)
		select project_id, date_trunc('minute', received_at), count(*) from dropped group by 1, 2`)
	if err != nil {
		return err
	}
	outcomes := map[OutcomeKey]int64{}
	for rows.Next() {
		var id, n int64
		var bucket time.Time
		if err := rows.Scan(&id, &bucket, &n); err != nil {
			return err
		}
		outcomes[OutcomeKey{Bucket: bucket.UTC(), ProjectID: id, Source: SourceServer, Category: "monitor", Reason: MonitorLimitReason}] += n
		res.MonitorLimited += n
	}
	if err := rows.Err(); err != nil || len(outcomes) == 0 {
		return err
	}
	return writeOutcomes(ctx, tx, outcomes)
}
