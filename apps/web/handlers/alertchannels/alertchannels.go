// Package alertchannels lists, creates, changes and deletes an
// organization's alert channels.
package alertchannels

import (
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
	"app/services"
	"app/support/webhook"
)

// Channel is a channel as the page shows it: never its URL or secret.
type Channel struct {
	ID         int64                `json:"id"`
	Name       string               `json:"name"`
	Type       models.ChannelType   `json:"type"`
	Roles      []models.Role        `json:"roles"`
	Format     models.WebhookFormat `json:"format"`
	URL        string               `json:"url"` // scheme and host only
	Deliveries []Delivery           `json:"deliveries"`
	Rules      []ChannelRule        `json:"rules"`
}

// ChannelRule is a project's rule that sends to the channel.
type ChannelRule struct {
	Project     string `json:"project"`
	ProjectSlug string `json:"project_slug"`
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
}

type Delivery struct {
	ID        int64                 `json:"id"`
	Test      bool                  `json:"test"`
	Status    models.DeliveryStatus `json:"status"`
	Attempts  int                   `json:"attempts"`
	LastError *string               `json:"last_error"`
	CreatedAt time.Time             `json:"created_at"`
	SentAt    *time.Time            `json:"sent_at"`
	Project   *string               `json:"project"`
}

func Index(r *web.Request) *web.Response {
	org, role := middleware.CurrentOrganization(r)
	channels, err := model.Query[models.AlertChannel]().WhereEq("organization_id", org.ID).WhereNull("project_id").
		OrderBy("name").OrderBy("id").Get(r)
	if err != nil {
		return web.Fail(err)
	}
	out := make([]Channel, 0, len(channels))
	for _, c := range channels {
		cfg := c.Settings()
		view := Channel{ID: c.ID, Name: c.Name, Type: c.Type, Roles: cfg.Roles, Format: cfg.Format, Deliveries: []Delivery{}}
		if c.Type == models.WebhookChannel {
			view.URL = actions.MaskURL(cfg.URL)
		}
		view.Deliveries, err = db.Select[Delivery](r, `
			select d.id, d.test, d.status, d.attempts, d.last_error, d.created_at, d.sent_at, p.name as project
			from alert_deliveries d left join projects p on p.id = d.project_id
			where d.channel_id = ? order by d.created_at desc, d.id desc limit 5`, c.ID)
		if err != nil {
			return web.Fail(err)
		}
		view.Rules, err = db.Select[ChannelRule](r, `
			select p.name as project, p.slug as project_slug, ar.name, ar.enabled
			from alert_rule_channel arc
			join alert_rules ar on ar.id = arc.alert_rule_id
			join projects p on p.id = ar.project_id and p.organization_id = ?
			where arc.alert_channel_id = ? order by p.name, ar.name`, org.ID, c.ID)
		if err != nil {
			return web.Fail(err)
		}
		out = append(out, view)
	}
	return inertia.Render("alerts/Index", inertia.Props{
		"channels":  out,
		"canManage": role.AtLeast(models.Admin),
		"roles":     models.Roles,
		"formats":   models.WebhookFormats,
	})
}

type Form struct {
	Name   string               `json:"name"`
	Type   models.ChannelType   `json:"type"`
	Roles  []models.Role        `json:"roles"`
	URL    string               `json:"url"`
	Format models.WebhookFormat `json:"format"`
}

func (f *Form) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(100)),
		rule.Field(&f.Type, rule.In(models.ChannelTypes...)), // required on create only: a channel keeps its type
		rule.Field(&f.Roles, rule.Max(3), rule.Each(rule.In(models.Roles...))),
		rule.Field(&f.URL, rule.Max(2000)),
		rule.Field(&f.Format, rule.In(models.WebhookFormats...)),
	)
}

// config checks the fields of the form's type and builds the configuration,
// keeping the current URL and secret when the form leaves them out. A
// non-nil response is the validation error to return.
func (f *Form) config(r *web.Request, current models.ChannelConfig) (models.ChannelConfig, *web.Response) {
	if f.Type == models.EmailChannel {
		if len(f.Roles) == 0 {
			return models.ChannelConfig{}, web.Invalid("roles", "Choose at least one role.")
		}
		roles := slices.Compact(slices.Sorted(slices.Values(f.Roles)))
		return models.ChannelConfig{Roles: roles}, nil
	}
	return WebhookConfig(r, f.URL, f.Format, current)
}

// WebhookConfig checks a webhook's URL and format and builds its
// configuration: an empty URL keeps the current one, and a generic webhook
// keeps its secret or gets one. A non-nil response is the validation error
// to return.
func WebhookConfig(r *web.Request, url string, format models.WebhookFormat, current models.ChannelConfig) (models.ChannelConfig, *web.Response) {
	if format == "" {
		return models.ChannelConfig{}, web.Invalid("format", "Choose a format.")
	}
	cfg := models.ChannelConfig{URL: current.URL, Format: format, Secret: current.Secret}
	if url != "" {
		cfg.URL = url
	}
	if cfg.URL == "" {
		return cfg, web.Invalid("url", "Enter the webhook URL.")
	}
	if err := services.From(r).Webhooks.Check(cfg.URL); err != nil {
		msg := "Use an https URL without a username or password."
		if errors.Is(err, webhook.ErrForbiddenAddress) {
			msg = "Webhooks can only reach public addresses."
		}
		return cfg, web.Invalid("url", msg)
	}
	if cfg.Format == models.GenericFormat && cfg.Secret == "" {
		cfg.Secret = NewSecret()
	}
	return cfg, nil
}

// NewSecret is a signing secret for a generic webhook.
func NewSecret() string { return "whsec_" + rand.Text() + rand.Text() }

// Store creates a channel. A generic webhook's secret shows once, in the flash.
func Store(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageAlerts(org)); err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[Form]()
	if err != nil {
		return web.Fail(err)
	}
	if form.Type == "" {
		return web.Invalid("type", "Choose a type.")
	}
	cfg, invalid := form.config(r, models.ChannelConfig{})
	if invalid != nil {
		return invalid
	}
	channel := models.AlertChannel{OrganizationID: org.ID, Name: form.Name, Type: form.Type, Config: &crypt.Encrypted[models.ChannelConfig]{Value: cfg}}
	if err := model.Create(r, &channel); err != nil {
		return web.Fail(err)
	}
	if cfg.Secret != "" {
		inertia.Flash(r, "webhookSecret", cfg.Secret)
	}
	inertia.Flash(r, "status", "Channel created.")
	return web.RedirectRoute("alerts.index", "organization", org)
}

// Update changes a channel; its type stays. An empty URL keeps the current one.
func Update(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageAlerts(org)); err != nil {
		return web.Fail(err)
	}
	channel, err := Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[Form]()
	if err != nil {
		return web.Fail(err)
	}
	form.Type = channel.Type
	cfg, invalid := form.config(r, channel.Settings())
	if invalid != nil {
		return invalid
	}
	if err := model.Update(r, &channel, db.Values{"name": form.Name, "config": cfg}); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Channel saved.")
	return web.RedirectRoute("alerts.index", "organization", org)
}

// Destroy deletes a channel; its pending deliveries fail.
func Destroy(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageAlerts(org)); err != nil {
		return web.Fail(err)
	}
	channel, err := Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	if err := model.Delete(r, &channel); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Channel deleted.")
	return web.RedirectRoute("alerts.index", "organization", org)
}

// Find is the {channel} of the route, looked up among org's own channels:
// a project webhook is managed from its project.
func Find(r *web.Request, org *models.Organization) (models.AlertChannel, error) {
	return model.Query[models.AlertChannel]().WhereEq("organization_id", org.ID).WhereNull("project_id").FromRoute(r, "channel")
}
