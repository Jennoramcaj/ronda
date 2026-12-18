package actions

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/robfig/cron/v3"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/models"
)

// MonitorBatch is how many monitors one tick evaluates.
const MonitorBatch = 1000

// ClaimMonitorsSQL takes the monitors whose state may change, that no other
// worker holds: never evaluated, changed by ingest since (updated_at is the
// clock at its update, after any lock of ours), past their deadline and not
// missed yet and not running, or with a run in progress past its
// max_runtime. The evaluation changes a running monitor only when it times
// out, so claimed before that it would come back at every tick: a run that
// can't time out yet changes nothing, and claimed at every tick thousands of
// them would fill every batch (docs/security-review.md, data 2). The
// deadlines use the tick's clock, a parameter; evaluated_at the database's,
// like updated_at.
const ClaimMonitorsSQL = `
	select * from monitors
	where evaluated_at is null or updated_at > evaluated_at
	   or (next_expected_at is not null and state <> 'missed' and last_status is distinct from 'in_progress'
	       and next_expected_at + checkin_margin * interval '1 minute' <= ?)
	   or (last_status = 'in_progress' and state <> 'timeout'
	       and last_checkin_at + max_runtime * interval '1 minute' <= ?)
	order by id
	limit ?
	for update skip locked`

// EvaluateMonitors brings the state of up to limit monitors up to date, in
// one transaction (docs/architecture.md, "Jobs, monitors and logs"), and writes
// monitor_activity for the state changes that alert. It returns how many
// monitors it evaluated.
func EvaluateMonitors(ctx context.Context, limit int) (int, error) {
	now := date.Now(ctx)
	return db.TransactionValue(ctx, func(ctx context.Context) (int, error) {
		monitors, err := db.Select[models.Monitor](ctx, ClaimMonitorsSQL, now, now, limit)
		if err != nil {
			return 0, err
		}
		for _, m := range monitors {
			state, next := MonitorState(m, now)
			if _, err := db.Exec(ctx, `update monitors set state = ?, next_expected_at = ?, evaluated_at = now() where id = ?`,
				state, next, m.ID); err != nil {
				return 0, err
			}
			kind := monitorActivity(m.State, state)
			if kind == "" || m.Muted {
				continue
			}
			if _, err := db.Exec(ctx, `
				insert into monitor_activity (monitor_id, kind, state, previous_state, last_checkin_at, last_status, next_expected_at)
				values (?, ?, ?, ?, ?, ?, ?)`, m.ID, kind, state, m.State, m.LastCheckinAt, m.LastStatus, next); err != nil {
				return 0, err
			}
		}
		return len(monitors), nil
	})
}

// MonitorState is the state of a monitor at now, and when its next run is
// expected (nil without a usable schedule):
//   - a run in progress for longer than max_runtime is a timeout; a shorter
//     one leaves the state as it is, since the run has not been missed;
//   - past the next expected run plus the margin, the monitor missed it;
//   - otherwise the last check-in decides: error is failed, ok is ok.
func MonitorState(m models.Monitor, now time.Time) (string, *time.Time) {
	next := NextExpectedRun(m)
	status := ""
	if m.LastStatus != nil {
		status = *m.LastStatus
	}
	switch {
	case status == models.CheckInInProgress:
		if m.LastCheckinAt != nil && now.Sub(*m.LastCheckinAt) > time.Duration(m.MaxRuntime)*time.Minute {
			return models.MonitorTimeout, next
		}
		return m.State, next
	case next != nil && !now.Before(next.Add(time.Duration(m.CheckinMargin)*time.Minute)):
		return models.MonitorMissed, next
	case status == models.CheckInError:
		return models.MonitorFailed, next
	case status == models.CheckInOK:
		return models.MonitorOK, next
	}
	return m.State, next
}

// NextExpectedRun is the first run of the monitor's schedule after its last
// check-in (or its creation), in its time zone; nil without a schedule or
// with one robfig/cron can't read.
func NextExpectedRun(m models.Monitor) *time.Time {
	if m.ScheduleType == nil || m.ScheduleValue == nil {
		return nil
	}
	loc, err := time.LoadLocation(m.Timezone)
	if err != nil {
		return nil
	}
	anchor := m.CreatedAt
	if m.LastCheckinAt != nil {
		anchor = *m.LastCheckinAt
	}
	anchor = anchor.In(loc)

	var next time.Time
	switch *m.ScheduleType {
	case "crontab":
		schedule, err := cron.ParseStandard(*m.ScheduleValue)
		if err != nil {
			slog.Warn("unreadable monitor schedule, treated as none", "monitor", m.ID, "error", err)
			return nil
		}
		next = schedule.Next(anchor)
	case "interval":
		n, err := strconv.Atoi(*m.ScheduleValue)
		if err != nil || n < 1 || m.ScheduleUnit == nil {
			return nil
		}
		next = addInterval(anchor, n, *m.ScheduleUnit)
	}
	if next.IsZero() {
		return nil
	}
	next = next.UTC()
	return &next
}

// addInterval adds n units to t; days and longer follow the calendar of t's
// location, so a daily interval keeps its hour across a change of time.
func addInterval(t time.Time, n int, unit string) time.Time {
	switch unit {
	case "minute":
		return t.Add(time.Duration(n) * time.Minute)
	case "hour":
		return t.Add(time.Duration(n) * time.Hour)
	case "day":
		return t.AddDate(0, 0, n)
	case "week":
		return t.AddDate(0, 0, 7*n)
	case "month":
		return t.AddDate(0, n, 0)
	case "year":
		return t.AddDate(n, 0, 0)
	}
	return time.Time{}
}

// monitorActivity is the alert a change of state raises, or "": a miss, a
// failure (failed and timeout are one: a run that times out and then ends in
// error alerts once), a recovery from either. From unknown to ok is no news.
func monitorActivity(from, to string) string {
	failing := func(s string) bool { return s == models.MonitorFailed || s == models.MonitorTimeout }
	switch {
	case from == to:
		return ""
	case to == models.MonitorMissed:
		return models.TriggerMonitorMissed
	case failing(to) && !failing(from):
		return models.TriggerMonitorFailed
	case to == models.MonitorOK && (from == models.MonitorMissed || failing(from)):
		return models.TriggerMonitorRecovered
	}
	return ""
}
