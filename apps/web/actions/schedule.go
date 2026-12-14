package actions

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
	"go.laravel.com/db"
	"go.laravel.com/queue"

	"app/jobs"
	"app/models"
	"app/telemetry"
)

// DescribeSchedule is a monitor's schedule in words: "every minute", "daily
// at 03:00 Europe/Rome". A crontab it can't phrase is shown as is, with its
// time zone; no schedule is "".
func DescribeSchedule(m models.Monitor) string {
	if m.ScheduleType == nil || m.ScheduleValue == nil {
		return ""
	}
	if *m.ScheduleType == "interval" {
		n, _ := strconv.Atoi(*m.ScheduleValue)
		unit := ""
		if m.ScheduleUnit != nil {
			unit = *m.ScheduleUnit
		}
		if n == 1 {
			return "every " + unit
		}
		return fmt.Sprintf("every %d %ss", n, unit)
	}
	expr := strings.TrimSpace(*m.ScheduleValue)
	if phrase, timed := describeCron(expr); phrase != "" {
		if timed {
			return phrase + " " + m.Timezone
		}
		return phrase
	}
	return "cron " + expr + " (" + m.Timezone + ")"
}

var weekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// describeCron phrases the crontabs the Laravel scheduler writes; timed
// phrases name a time of day, so the time zone follows them.
func describeCron(expr string) (phrase string, timed bool) {
	switch expr {
	case "@hourly":
		return "hourly", false
	case "@daily", "@midnight":
		expr = "0 0 * * *"
	case "@weekly":
		expr = "0 0 * * 0"
	case "@monthly":
		expr = "0 0 1 * *"
	case "@yearly", "@annually":
		return "yearly on January 1 at 00:00", true
	}
	f := strings.Fields(expr)
	if len(f) != 5 {
		return "", false
	}
	minute, hour, dom, month, dow := f[0], f[1], f[2], f[3], f[4]
	if month != "*" {
		return "", false
	}
	number := func(s string, hi int) (int, bool) {
		n, err := strconv.Atoi(s)
		return n, err == nil && n >= 0 && n <= hi
	}
	every := func(s string) (int, bool) {
		n, err := strconv.Atoi(strings.TrimPrefix(s, "*/"))
		return n, strings.HasPrefix(s, "*/") && err == nil && n > 0
	}
	if dom == "*" && dow == "*" {
		m, mok := number(minute, 59)
		h, hok := number(hour, 23)
		switch {
		case minute == "*" && hour == "*":
			return "every minute", false
		case hour == "*":
			if n, ok := every(minute); ok {
				return fmt.Sprintf("every %d minutes", n), false
			}
			if mok {
				return fmt.Sprintf("hourly at :%02d", m), false
			}
		case mok && hok:
			return fmt.Sprintf("daily at %02d:%02d", h, m), true
		case mok:
			if n, ok := every(hour); ok {
				return fmt.Sprintf("every %d hours at :%02d", n, m), false
			}
		}
		return "", false
	}
	m, mok := number(minute, 59)
	h, hok := number(hour, 23)
	if !mok || !hok {
		return "", false
	}
	at := fmt.Sprintf(" at %02d:%02d", h, m)
	if dom == "*" {
		if dow == "1-5" {
			return "weekdays" + at, true
		}
		var days []string
		for _, d := range strings.Split(dow, ",") {
			n, ok := number(d, 7)
			if !ok {
				return "", false
			}
			days = append(days, weekdays[n%7])
		}
		return "weekly on " + strings.Join(days, ", ") + at, true
	}
	if d, ok := number(dom, 31); ok && dow == "*" && d > 0 {
		return fmt.Sprintf("monthly on day %d", d) + at, true
	}
	return "", false
}

// expectedRunsLimit bounds the expected runs computed for a monitor's page:
// a week of a task that runs every minute.
const expectedRunsLimit = 7 * 24 * 60

// ExpectedRuns are the runs a monitor's schedule expects in [from, to), in
// its time zone, at most expectedRunsLimit, the latest kept. Without a usable
// schedule there are none.
func ExpectedRuns(m models.Monitor, from, to time.Time) []time.Time {
	if m.ScheduleType == nil || m.ScheduleValue == nil {
		return nil
	}
	loc, err := time.LoadLocation(m.Timezone)
	if err != nil {
		return nil
	}
	var next func(time.Time) time.Time
	switch *m.ScheduleType {
	case "crontab":
		schedule, err := cron.ParseStandard(*m.ScheduleValue)
		if err != nil {
			return nil
		}
		next = schedule.Next
	case "interval":
		n, err := strconv.Atoi(*m.ScheduleValue)
		if err != nil || n < 1 || m.ScheduleUnit == nil {
			return nil
		}
		// An interval counts from the monitor's creation, as NextExpectedRun
		// counts from the last check-in: close enough to tell a missed run.
		at := m.CreatedAt.In(loc)
		if from.Before(at) {
			from = at
		}
		if step := map[string]time.Duration{"minute": time.Minute, "hour": time.Hour}[*m.ScheduleUnit] * time.Duration(n); step > 0 {
			at = at.Add(from.Sub(at) / step * step) // calendar units step one by one, a few hundred a year
		}
		// Called with growing times: the cursor only moves forward.
		next = func(t time.Time) time.Time {
			for !at.IsZero() && !at.After(t) {
				at = addInterval(at, n, *m.ScheduleUnit)
			}
			return at
		}
	default:
		return nil
	}
	var out []time.Time
	for t := next(from.Add(-time.Second).In(loc)); !t.IsZero() && t.Before(to); t = next(t) {
		out = append(out, t.UTC())
		if len(out) > expectedRunsLimit {
			out = out[1:]
		}
	}
	return out
}

// MonitorRunLimit is how many runs a monitor's page shows.
const MonitorRunLimit = 100

// MonitorRuns are a monitor's last runs, newest first: its check-ins of the
// retention paired by check_in_id, and the runs its schedule expected
// without a check-in starting within a minute before to checkin_margin
// after, as missed. A run matches one expected time at most, so a task that
// runs twice doesn't hide a missed run.
func MonitorRuns(ctx context.Context, m models.Monitor, now time.Time) ([]telemetry.MonitorRun, error) {
	since := now.Add(-30 * 24 * time.Hour)
	checkIns, err := telemetry.MonitorCheckIns(ctx, m.ProjectID, m.ID, since)
	if err != nil {
		return nil, err
	}
	runs := telemetry.BuildRuns(checkIns, now, time.Duration(m.MaxRuntime)*time.Minute)
	if len(runs) > MonitorRunLimit {
		runs = runs[:MonitorRunLimit]
	}

	// Expected runs from the oldest run shown, or the monitor's creation,
	// to those whose margin has passed.
	from := m.CreatedAt
	if len(runs) == MonitorRunLimit {
		from = runs[len(runs)-1].Start
	}
	from = latest(from, since, now.Add(-7*24*time.Hour))
	margin := time.Duration(m.CheckinMargin) * time.Minute
	expected := ExpectedRuns(m, from, now.Add(-margin))

	starts := make([]time.Time, len(runs))
	for i, r := range runs {
		starts[i] = r.Start
	}
	slices.SortFunc(starts, time.Time.Compare)
	i := 0
	for _, t := range expected {
		for i < len(starts) && starts[i].Before(t.Add(-time.Minute)) {
			i++
		}
		if i < len(starts) && starts[i].Before(t.Add(margin)) {
			i++
			continue
		}
		runs = append(runs, telemetry.MonitorRun{Status: telemetry.RunMissed, Start: t})
	}
	slices.SortStableFunc(runs, func(a, b telemetry.MonitorRun) int { return b.Start.Compare(a.Start) })
	if len(runs) > MonitorRunLimit {
		runs = runs[:MonitorRunLimit]
	}
	return runs, nil
}

func latest(ts ...time.Time) time.Time {
	return slices.MaxFunc(ts, time.Time.Compare)
}

// MuteMonitor turns a monitor's alerts off or on; its state keeps changing.
func MuteMonitor(ctx context.Context, m *models.Monitor, muted bool) error {
	_, err := db.Exec(ctx, `update monitors set muted = ? where id = ? and project_id = ?`, muted, m.ID, m.ProjectID)
	m.Muted = muted
	return err
}

// DeleteMonitor deletes a monitor and its outbox rows, and queues the
// deletion of its check-ins (web doesn't write telemetry). The SDK's next
// check-in creates the monitor again, with a new id.
func DeleteMonitor(ctx context.Context, m *models.Monitor) error {
	if _, err := db.Exec(ctx, `delete from monitors where id = ? and project_id = ?`, m.ID, m.ProjectID); err != nil {
		return err
	}
	_, err := queue.Dispatch(ctx, jobs.DeleteCheckIns{ProjectID: m.ProjectID, MonitorID: m.ID})
	return err
}
