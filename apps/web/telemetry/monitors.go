package telemetry

import (
	"context"
	"slices"
	"time"

	"go.laravel.com/db"
)

// Statuses of a run of a monitor: its closing check-in (ok, error), none yet
// (running, or timeout past max_runtime), or no check-in at an expected run
// (missed, which actions.MonitorRuns adds from the schedule).
const (
	RunOK      = "ok"
	RunError   = "error"
	RunRunning = "running"
	RunTimeout = "timeout"
	RunMissed  = "missed"
)

// MonitorRun is a run of a scheduled task: the check-ins of one check_in_id,
// in_progress then ok or error. Its duration is the SDK's, or the time
// between the two check-ins (sentry-laravel sends none).
type MonitorRun struct {
	CheckInID  string     `json:"check_in_id"`
	Status     string     `json:"status"`
	Start      time.Time  `json:"start"`
	End        *time.Time `json:"end"`
	DurationMS *float64   `json:"duration_ms"`
	TraceID    string     `json:"trace_id"`
}

// CheckIn is a check-in row.
type CheckIn struct {
	TS         time.Time `db:"ts"`
	CheckInID  string    `db:"check_in_id"`
	Status     string    `db:"status"`
	DurationMS *float64  `db:"duration_ms"`
	TraceID    string    `db:"trace_id"`
}

// monitorCheckIns is how many check-ins a monitor's page reads: two a run,
// for the last 100 runs.
const monitorCheckIns = 300

// MonitorCheckIns are the latest check-ins of a monitor of a project since a
// time, newest first. Compressed chunks are ordered by monitor_id, so their
// batches of other monitors are skipped.
func MonitorCheckIns(ctx context.Context, projectID, monitorID int64, since time.Time) ([]CheckIn, error) {
	return db.Select[CheckIn](ctx, `
		select ts, check_in_id::text as check_in_id, status, duration_ms,
			coalesce(replace(trace_id::text, '-', ''), '') as trace_id
		from check_ins
		where project_id = ? and monitor_id = ? and ts >= ?
		order by ts desc limit ?`, projectID, monitorID, since, monitorCheckIns)
}

// BuildRuns pairs check-ins into runs, newest first: a run starts at its
// in_progress check-in (or its closing one, when the SDK sent only that),
// and without a closing check-in it is running until maxRuntime, then a
// timeout.
func BuildRuns(checkIns []CheckIn, now time.Time, maxRuntime time.Duration) []MonitorRun {
	byID := map[string]*MonitorRun{}
	started := map[*MonitorRun]bool{} // with an in_progress check-in: a duration between the two
	var runs []*MonitorRun
	for _, c := range checkIns {
		run := byID[c.CheckInID]
		if run == nil {
			run = &MonitorRun{CheckInID: c.CheckInID, Start: c.TS}
			byID[c.CheckInID] = run
			runs = append(runs, run)
		}
		if c.TraceID != "" {
			run.TraceID = c.TraceID
		}
		switch c.Status {
		case "in_progress":
			run.Start, started[run] = c.TS, true
		case RunOK, RunError:
			if run.End == nil || c.TS.After(*run.End) {
				ts := c.TS
				run.End, run.Status, run.DurationMS = &ts, c.Status, c.DurationMS
			}
			if run.Start.After(c.TS) {
				run.Start = c.TS
			}
		}
	}
	out := make([]MonitorRun, 0, len(runs))
	for _, run := range runs {
		switch {
		case run.End == nil && now.Sub(run.Start) > maxRuntime:
			run.Status = RunTimeout
		case run.End == nil:
			run.Status = RunRunning
		case run.DurationMS == nil && started[run] && !run.End.Before(run.Start):
			ms := float64(run.End.Sub(run.Start)) / float64(time.Millisecond)
			run.DurationMS = &ms
		}
		out = append(out, *run)
	}
	slices.SortStableFunc(out, func(a, b MonitorRun) int { return b.Start.Compare(a.Start) })
	return out
}

// lastRunWindow is how far back a monitor's last run is looked for: a week,
// for the weekly tasks.
const lastRunWindow = 8 * 24 * time.Hour

// LastRunDurations is the duration of the last closed run of each monitor of
// a project, keyed by monitor id; a monitor without one in the last week, or
// whose run has no duration, is missing.
func LastRunDurations(ctx context.Context, projectID int64, now time.Time) (map[int64]float64, error) {
	since := now.Add(-lastRunWindow)
	rows, err := db.Select[struct {
		MonitorID  int64   `db:"monitor_id"`
		DurationMS float64 `db:"duration_ms"`
	}](ctx, `
		select m.id as monitor_id, coalesce(c.duration_ms, extract(epoch from c.ts - p.ts) * 1000) as duration_ms
		from monitors m
		cross join lateral (
			select ts, check_in_id, duration_ms from check_ins
			where project_id = m.project_id and monitor_id = m.id and ts >= ? and status in ('ok', 'error')
			order by ts desc limit 1
		) c
		left join lateral (
			select ts from check_ins
			where project_id = m.project_id and check_in_id = c.check_in_id and status = 'in_progress' and ts >= ? and ts <= c.ts
			order by ts limit 1
		) p on true
		where m.project_id = ? and (c.duration_ms is not null or p.ts is not null)`, since, since, projectID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]float64, len(rows))
	for _, r := range rows {
		out[r.MonitorID] = r.DurationMS
	}
	return out, nil
}
