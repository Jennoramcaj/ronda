package models

import (
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
)

// AlertChannel is where an organization's alerts go: emails to the members
// with some roles, or a webhook (docs/architecture.md, "Alerts").
type AlertChannel struct {
	ID             int64                           `json:"id"`
	OrganizationID int64                           `json:"-"`
	ProjectID      *int64                          `json:"-"` // a project webhook's project; nil for the organization's channels
	Name           string                          `json:"name"`
	Type           ChannelType                     `json:"type"`
	Config         *crypt.Encrypted[ChannelConfig] `json:"-"`
	CreatedAt      time.Time                       `json:"created_at"`
	UpdatedAt      time.Time                       `json:"-"`
}

type ChannelType string

const (
	EmailChannel   ChannelType = "email"
	WebhookChannel ChannelType = "webhook"
)

var ChannelTypes = []ChannelType{EmailChannel, WebhookChannel}

type WebhookFormat string

const (
	GenericFormat WebhookFormat = "generic"
	SlackFormat   WebhookFormat = "slack"
	DiscordFormat WebhookFormat = "discord"
)

var WebhookFormats = []WebhookFormat{GenericFormat, SlackFormat, DiscordFormat}

// ChannelConfig is a channel's encrypted settings: the roles of an email
// channel, or the URL, format and signing secret of a webhook.
type ChannelConfig struct {
	Roles  []Role        `json:"roles,omitempty"`
	URL    string        `json:"url,omitempty"`
	Format WebhookFormat `json:"format,omitempty"`
	Secret string        `json:"secret,omitempty"`
}

// Settings is the channel's plain configuration, empty when it has none.
func (c AlertChannel) Settings() ChannelConfig {
	if c.Config == nil {
		return ChannelConfig{}
	}
	return c.Config.Value
}

// AlertRule sends a project's new or regressed issues to channels.
type AlertRule struct {
	ID           int64     `json:"id"`
	ProjectID    int64     `json:"-"`
	ChannelID    *int64    `json:"-"` // the project webhook the rule belongs to; nil for the rules users write
	Name         string    `json:"name"`
	Triggers     TextArray `json:"triggers"`
	Environments TextArray `json:"environments" db:",default"`
	Enabled      bool      `json:"enabled" db:",default"`
	CreatedAt    time.Time `json:"-"`
	UpdatedAt    time.Time `json:"-"`
}

// Triggers of a rule: the kinds of issue_activity and of monitor_activity.
const (
	TriggerNew              = "new"
	TriggerRegressed        = "regressed"
	TriggerMonitorMissed    = "monitor_missed"
	TriggerMonitorFailed    = "monitor_failed"
	TriggerMonitorRecovered = "monitor_recovered"
)

var Triggers = []string{TriggerNew, TriggerRegressed, TriggerMonitorMissed, TriggerMonitorFailed, TriggerMonitorRecovered}

// Triggers of what users do to issues, for project webhooks only
// (docs/architecture.md, "Alerts"): an assignment, or a status change made by
// hand (resolved, ignored, reopened).
const (
	TriggerAssigned      = "assigned"
	TriggerStatusChanged = "status_changed"
)

// Kinds of issue_activity that users write; ingest writes new and regressed.
const (
	ActivityAssigned = "assigned"
	ActivityResolved = "resolved"
	ActivityIgnored  = "ignored"
	ActivityReopened = "reopened"
)

// WebhookEvents are the triggers a project webhook may add to new issues,
// which it always has.
var WebhookEvents = []string{TriggerRegressed, TriggerAssigned, TriggerStatusChanged}

// ActivityTrigger is the trigger a kind of issue_activity matches.
func ActivityTrigger(kind string) string {
	switch kind {
	case ActivityAssigned:
		return TriggerAssigned
	case ActivityResolved, ActivityIgnored, ActivityReopened:
		return TriggerStatusChanged
	}
	return kind
}

// ActivityData is what a user's activity was before and after: the status
// before a status change, the assignees before and after an assignment.
type ActivityData struct {
	PreviousStatus     string `json:"previous_status,omitempty"`
	PreviousAssigneeID *int64 `json:"previous_assignee_id,omitempty"`
	AssigneeID         *int64 `json:"assignee_id,omitempty"`
}

// AlertDelivery is one message to one channel: queued, retried, then sent
// or failed. It is the alert queue and its log at once.
type AlertDelivery struct {
	ID            int64                 `json:"id"`
	ChannelID     *int64                `json:"-"`
	UserID        *int64                `json:"-"` // a personal email's recipient, instead of a channel
	ProjectID     *int64                `json:"-"`
	Payload       db.JSON[AlertPayload] `json:"-"`
	Test          bool                  `json:"test" db:",default"`
	Status        DeliveryStatus        `json:"status" db:",default"`
	Attempts      int                   `json:"attempts" db:",default"`
	NextAttemptAt time.Time             `json:"next_attempt_at"`
	LastError     *string               `json:"last_error"`
	SentAt        *time.Time            `json:"sent_at"`
	CreatedAt     time.Time             `json:"created_at"`
	UpdatedAt     time.Time             `json:"-"`
}

type DeliveryStatus string

const (
	DeliveryPending DeliveryStatus = "pending"
	DeliverySent    DeliveryStatus = "sent"
	DeliveryFailed  DeliveryStatus = "failed"
)

// AlertPayload is what a delivery says, fixed when it is created: the
// issues as they were then. Titles and culprits come from SDKs, so every
// format escapes them.
type AlertPayload struct {
	Organization AlertOrganization `json:"organization"`
	Project      *AlertProject     `json:"project,omitempty"`
	Issues       []AlertIssue      `json:"issues"`
	New          int               `json:"new"`
	Regressed    int               `json:"regressed"`
	// A delivery about monitors has no issues: monitors and issues alert apart.
	Monitors  []AlertMonitor `json:"monitors,omitempty"`
	Missed    int            `json:"missed,omitempty"`
	Failed    int            `json:"failed,omitempty"`
	Recovered int            `json:"recovered,omitempty"`
	// A delivery about what users did has only changes; Changed counts them
	// all, Changes keeps the first ones.
	Changes []AlertChange `json:"changes,omitempty"`
	Changed int           `json:"changed,omitempty"`
}

// AlertChange is what a user did to an issue: an assignment, or a status
// change. Title and culprit come from an SDK, the names from users: every
// format escapes them all.
type AlertChange struct {
	IssueID        int64   `json:"issue_id"`
	Kind           string  `json:"kind"`
	Title          string  `json:"title"`
	Culprit        string  `json:"culprit"`
	Level          string  `json:"level"`
	Actor          string  `json:"actor"`
	ActorID        *int64  `json:"actor_id,omitempty"`
	Assignee       *string `json:"assignee,omitempty"`
	PreviousStatus string  `json:"previous_status,omitempty"`
}

// AlertMonitor is a monitor's change of state as it was when queued. The
// slug comes from an SDK, so every format escapes it like an issue title.
type AlertMonitor struct {
	ID             int64      `json:"id"`
	Kind           string     `json:"kind"`
	Slug           string     `json:"slug"`
	Environment    string     `json:"environment"`
	State          string     `json:"state"`
	LastCheckinAt  *time.Time `json:"last_checkin_at"`
	LastStatus     string     `json:"last_status"`
	NextExpectedAt *time.Time `json:"next_expected_at"`
}

type AlertOrganization struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type AlertProject struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type AlertIssue struct {
	ID           int64    `json:"id"`
	Kind         string   `json:"kind"`
	Title        string   `json:"title"`
	Culprit      string   `json:"culprit"`
	Level        string   `json:"level"`
	TimesSeen    int64    `json:"times_seen"`
	Environments []string `json:"environments"`
}

// ManageAlerts lets admins and owners change channels and rules; members read them.
func ManageAlerts(org *Organization) auth.Ability[User] {
	return withRole(org, Admin)
}
