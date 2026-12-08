package models

import (
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
)

// AlertChannel is where an organization's alerts go: emails to the members
// with some roles, or a webhook (docs/architecture.md, "Alert").
type AlertChannel struct {
	ID             int64                           `json:"id"`
	OrganizationID int64                           `json:"-"`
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
	Name         string    `json:"name"`
	Triggers     TextArray `json:"triggers"`
	Environments TextArray `json:"environments" db:",default"`
	Enabled      bool      `json:"enabled" db:",default"`
	CreatedAt    time.Time `json:"-"`
	UpdatedAt    time.Time `json:"-"`
}

// Triggers of a rule: the kinds of issue_activity.
const (
	TriggerNew       = "new"
	TriggerRegressed = "regressed"
)

var Triggers = []string{TriggerNew, TriggerRegressed}

// AlertDelivery is one message to one channel: queued, retried, then sent
// or failed. It is the alert queue and its log at once.
type AlertDelivery struct {
	ID            int64                 `json:"id"`
	ChannelID     *int64                `json:"-"`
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
