package actions

import (
	"strings"
	"testing"
	"time"

	"app/models"
)

func monitor(kind, value, unit string) models.Monitor {
	m := models.Monitor{ScheduleType: &kind, ScheduleValue: &value, Timezone: "Europe/Rome", CheckinMargin: 1,
		CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	if unit != "" {
		m.ScheduleUnit = &unit
	}
	return m
}

func TestDescribeSchedule(t *testing.T) {
	for expr, want := range map[string]string{
		"* * * * *":    "every minute",
		"*/5 * * * *":  "every 5 minutes",
		"0 * * * *":    "hourly at :00",
		"15 */2 * * *": "every 2 hours at :15",
		"0 3 * * *":    "daily at 03:00 Europe/Rome",
		"@daily":       "daily at 00:00 Europe/Rome",
		"30 8 * * 1-5": "weekdays at 08:30 Europe/Rome",
		"0 0 * * 0":    "weekly on Sunday at 00:00 Europe/Rome",
		"0 9 * * 1,5":  "weekly on Monday, Friday at 09:00 Europe/Rome",
		"0 0 1 * *":    "monthly on day 1 at 00:00 Europe/Rome",
		"0 0 1 1 *":    "cron 0 0 1 1 * (Europe/Rome)",
		"0-30 * * * *": "cron 0-30 * * * * (Europe/Rome)",
	} {
		if got := DescribeSchedule(monitor("crontab", expr, "")); got != want {
			t.Errorf("%s: %q, want %q", expr, got, want)
		}
	}
	if got := DescribeSchedule(monitor("interval", "1", "hour")); got != "every hour" {
		t.Errorf("interval 1 hour: %q", got)
	}
	if got := DescribeSchedule(monitor("interval", "10", "minute")); got != "every 10 minutes" {
		t.Errorf("interval 10 minutes: %q", got)
	}
	if got := DescribeSchedule(models.Monitor{}); got != "" {
		t.Errorf("no schedule: %q", got)
	}
}

func TestExpectedRuns(t *testing.T) {
	from := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC) // 02:00 in Rome
	str := func(ts []time.Time) string {
		var s []string
		for _, t := range ts {
			s = append(s, t.Format("15:04"))
		}
		return strings.Join(s, " ")
	}
	if got := str(ExpectedRuns(monitor("crontab", "0 3 * * *", ""), from, from.Add(48*time.Hour))); got != "02:00 02:00" {
		t.Errorf("daily at 03:00 Rome, in UTC: %s", got)
	}
	if got := str(ExpectedRuns(monitor("crontab", "*/20 * * * *", ""), from, from.Add(time.Hour))); got != "01:00 01:20 01:40" {
		t.Errorf("every 20 minutes: %s", got)
	}
	// Every 25 minutes from the creation, Dec 1 at 00:00 UTC: 18,775 minutes later is Dec 14 at 00:55.
	if got := str(ExpectedRuns(monitor("interval", "25", "minute"), from, from.Add(time.Hour))); got != "01:20 01:45" {
		t.Errorf("interval 25 minutes: %s", got)
	}
	if got := len(ExpectedRuns(monitor("crontab", "* * * * *", ""), from.Add(-30*24*time.Hour), from)); got != expectedRunsLimit {
		t.Errorf("a month every minute: %d runs, want the last %d", got, expectedRunsLimit)
	}
}
