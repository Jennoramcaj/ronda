package event

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// CheckIn is one `check_in` item: a run of a scheduled task that starts
// (in_progress) or ends (ok, error) (docs/architecture.md, "Jobs, monitors and logs").
type CheckIn struct {
	CheckInID   [16]byte
	MonitorSlug string
	Status      string   // in_progress, ok or error
	DurationMS  *float64 // nil when the SDK sent none
	Environment string
	Release     string
	TraceID     [16]byte       // zero when absent
	Config      *MonitorConfig // nil when absent or invalid
}

// MonitorConfig is a valid monitor_config, with Sentry's defaults filled in.
type MonitorConfig struct {
	ScheduleType  string // crontab or interval
	ScheduleValue string // the expression, or the number of units
	ScheduleUnit  string // of an interval: minute, hour, day, week, month, year
	Timezone      string
	CheckinMargin int // minutes
	MaxRuntime    int // minutes
}

// Monitor limits and Sentry's defaults.
const (
	MaxSlug              = 128 // sentry-php cuts slugs there
	DefaultCheckinMargin = 1
	DefaultMaxRuntime    = 30
	maxCheckinMargin     = 24 * 60
	maxRuntime           = 7 * 24 * 60
	maxInterval          = 10000
	maxCrontab           = 100
)

var (
	checkInStatuses = map[string]bool{"in_progress": true, "ok": true, "error": true}
	intervalUnits   = map[string]bool{"minute": true, "hour": true, "day": true, "week": true, "month": true, "year": true}
	cronDescriptors = map[string]bool{"@yearly": true, "@annually": true, "@monthly": true, "@weekly": true, "@daily": true, "@midnight": true, "@hourly": true}
	cronField       = regexp.MustCompile(`^[0-9A-Za-z*/,?#-]{1,40}$`)
)

// ParseCheckIn decodes a `check_in` item. A check-in without an id, a slug
// or a known status is an error; an invalid monitor_config is dropped and
// the check-in kept.
func ParseCheckIn(payload []byte, lim Limits) (*CheckIn, error) {
	lim = lim.withDefaults()
	m, err := decode(payload, lim)
	if err != nil {
		return nil, err
	}

	id, ok := parseID(str(m["check_in_id"]))
	if !ok {
		return nil, errors.New("check_in: no valid check_in_id")
	}
	slug := monitorSlug(str(m["monitor_slug"]))
	if slug == "" {
		return nil, errors.New("check_in: no monitor_slug")
	}
	status := str(m["status"])
	if !checkInStatuses[status] {
		return nil, errors.New("check_in: unknown status")
	}

	c := &CheckIn{
		CheckInID:   id,
		MonitorSlug: slug,
		Status:      status,
		Environment: limit(cleanString(str(m["environment"]), lim.MaxString), 200),
		Release:     limit(cleanString(str(m["release"]), lim.MaxString), 200),
	}
	if secs, ok := number(m["duration"]); ok && secs >= 0 && secs < 1e7 {
		ms := secs * 1000
		c.DurationMS = &ms
	}
	c.TraceID, _ = parseID(str(path(m, "contexts", "trace", "trace_id")))
	if cfg, ok := m["monitor_config"].(map[string]any); ok {
		c.Config = monitorConfig(cfg)
	}
	return c, nil
}

// monitorSlug keeps a slug as sent, without control characters, up to MaxSlug.
func monitorSlug(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s))
	if len(s) > MaxSlug {
		s = cleanString(s, MaxSlug)
		s = strings.TrimSuffix(s, "…")
	}
	return s
}

// monitorConfig validates a monitor_config, or returns nil.
func monitorConfig(m map[string]any) *MonitorConfig {
	schedule, _ := m["schedule"].(map[string]any)
	cfg := &MonitorConfig{ScheduleType: str(schedule["type"]), Timezone: "UTC",
		CheckinMargin: DefaultCheckinMargin, MaxRuntime: DefaultMaxRuntime}

	switch cfg.ScheduleType {
	case "crontab":
		expr := strings.Join(strings.Fields(str(schedule["value"])), " ")
		if !validCrontab(expr) {
			return nil
		}
		cfg.ScheduleValue = expr
	case "interval":
		n, ok := wholeNumber(schedule["value"])
		unit := str(schedule["unit"])
		if !ok || n < 1 || n > maxInterval || !intervalUnits[unit] {
			return nil
		}
		cfg.ScheduleValue, cfg.ScheduleUnit = strconv.Itoa(n), unit
	default:
		return nil
	}

	if tz := str(m["timezone"]); tz != "" {
		if len(tz) > 64 || tz == "Local" {
			return nil
		}
		if _, err := time.LoadLocation(tz); err != nil {
			return nil
		}
		cfg.Timezone = tz
	}
	for _, f := range []struct {
		key      string
		dst      *int
		min, max int
	}{{"checkin_margin", &cfg.CheckinMargin, 1, maxCheckinMargin}, {"max_runtime", &cfg.MaxRuntime, 1, maxRuntime}} {
		if m[f.key] == nil {
			continue
		}
		n, ok := wholeNumber(m[f.key])
		if !ok || n < f.min || n > f.max {
			return nil
		}
		*f.dst = n
	}
	return cfg
}

// validCrontab accepts five fields of cron characters or a descriptor. The
// worker parses it for real; this keeps garbage out of the database.
func validCrontab(expr string) bool {
	if expr == "" || len(expr) > maxCrontab {
		return false
	}
	if strings.HasPrefix(expr, "@") {
		return cronDescriptors[expr]
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return false
	}
	for _, f := range fields {
		if !cronField.MatchString(f) {
			return false
		}
	}
	return true
}

// number reads a JSON number.
func number(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil
}

// wholeNumber reads an integer sent as a number or as text.
func wholeNumber(v any) (int, bool) {
	var s string
	switch t := v.(type) {
	case json.Number:
		s = string(t)
	case string:
		s = strings.TrimSpace(t)
	default:
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 1<<30 {
		return 0, false
	}
	return n, true
}
