package models

import "time"

// Monitor is a scheduled task watched through its check-ins
// (docs/architecture.md, "Jobs, monitors and logs"). Ingest creates it and writes
// its configuration and last check-in; State and NextExpectedAt are the
// worker's.
type Monitor struct {
	ID             int64      `json:"id"`
	ProjectID      int64      `json:"-"`
	Environment    string     `json:"environment" db:",default"`
	Slug           string     `json:"slug"`
	ScheduleType   *string    `json:"schedule_type"`
	ScheduleValue  *string    `json:"schedule_value"`
	ScheduleUnit   *string    `json:"schedule_unit"`
	Timezone       string     `json:"timezone" db:",default"`
	CheckinMargin  int        `json:"checkin_margin" db:",default"`
	MaxRuntime     int        `json:"max_runtime" db:",default"`
	State          string     `json:"state" db:",default"`
	LastCheckinAt  *time.Time `json:"last_checkin_at"`
	LastStatus     *string    `json:"last_status"`
	NextExpectedAt *time.Time `json:"next_expected_at"`
	EvaluatedAt    *time.Time `json:"-"`
	Muted          bool       `json:"muted" db:",default"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"-"`
}

// Monitor states. A monitor starts unknown, before its first evaluation.
const (
	MonitorUnknown = "unknown"
	MonitorOK      = "ok"
	MonitorMissed  = "missed"
	MonitorFailed  = "failed"
	MonitorTimeout = "timeout"
)

// Check-in statuses.
const (
	CheckInInProgress = "in_progress"
	CheckInOK         = "ok"
	CheckInError      = "error"
)
