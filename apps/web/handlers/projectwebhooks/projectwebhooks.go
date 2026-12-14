// Package projectwebhooks lists, creates, changes and deletes a project's
// webhooks (Settings → Notifications): channels of the project, each with
// the rule of its events.
package projectwebhooks

import (
	"slices"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/alertchannels"
	"app/handlers/projects"
	"app/middleware"
	"app/models"
)

// Webhook is a project webhook as the page shows it: never its URL or secret.
type Webhook struct {
	ID         int64                    `json:"id"`
	Format     models.WebhookFormat     `json:"format"`
	URL        string                   `json:"url"` // scheme and host only
	Events     []string                 `json:"events"`
	Deliveries []alertchannels.Delivery `json:"deliveries"`
}

func Index(r *web.Request) *web.Response {
	org, role := middleware.CurrentOrganization(r)
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	channels, err := model.Query[models.AlertChannel]().WhereEq("project_id", project.ID).OrderBy("id").Get(r)
	if err != nil {
		return web.Fail(err)
	}
	out := make([]Webhook, 0, len(channels))
	for _, c := range channels {
		cfg := c.Settings()
		triggers, err := db.Select[models.TextArray](r, `select triggers from alert_rules where channel_id = ? and project_id = ?`, c.ID, project.ID)
		if err != nil {
			return web.Fail(err)
		}
		events := []string{}
		if len(triggers) > 0 {
			events = slices.DeleteFunc(slices.Clone(triggers[0]), func(t string) bool { return t == models.TriggerNew })
		}
		deliveries, err := db.Select[alertchannels.Delivery](r, `
			select d.id, d.test, d.status, d.attempts, d.last_error, d.created_at, d.sent_at, null as project
			from alert_deliveries d where d.channel_id = ? order by d.created_at desc, d.id desc limit 10`, c.ID)
		if err != nil {
			return web.Fail(err)
		}
		out = append(out, Webhook{ID: c.ID, Format: cfg.Format, URL: actions.MaskURL(cfg.URL), Events: events, Deliveries: deliveries})
	}
	return inertia.Render("projects/Notifications", inertia.Props{
		"project":   project,
		"webhooks":  out,
		"formats":   models.WebhookFormats,
		"events":    models.WebhookEvents,
		"canManage": role.AtLeast(models.Admin),
	})
}

type Form struct {
	URL    string               `json:"url"`
	Format models.WebhookFormat `json:"format"`
	Events []string             `json:"events"`
}

func (f *Form) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.URL, rule.Max(2000)),
		rule.Field(&f.Format, rule.Required, rule.In(models.WebhookFormats...)),
		rule.Field(&f.Events, rule.Max(len(models.WebhookEvents)+1), rule.Each(rule.In(append([]string{models.TriggerNew}, models.WebhookEvents...)...))),
	)
}

func Store(r *web.Request) *web.Response {
	return save(r, false)
}

// Update changes a webhook; an empty URL keeps the current one.
func Update(r *web.Request) *web.Response {
	return save(r, true)
}

func save(r *web.Request, existing bool) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageAlerts(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	var channel models.AlertChannel
	if existing {
		if channel, err = Find(r, &project); err != nil {
			return web.Fail(err)
		}
	}
	form, err := r.Validate[Form]()
	if err != nil {
		return web.Fail(err)
	}
	var current models.ChannelConfig
	if existing {
		current = channel.Settings()
	}
	cfg, invalid := alertchannels.WebhookConfig(r, form.URL, form.Format, current)
	if invalid != nil {
		return invalid
	}
	if err := actions.SaveProjectWebhook(r, &project, &channel, cfg, form.Events); err != nil {
		return web.Fail(err)
	}
	if cfg.Secret != "" && cfg.Secret != current.Secret {
		inertia.Flash(r, "webhookSecret", cfg.Secret)
	}
	inertia.Flash(r, "status", "Webhook saved.")
	return web.RedirectRoute("projectwebhooks.index", "organization", org, "project", project.Slug)
}

// Destroy deletes a webhook with its rule; its pending deliveries fail.
func Destroy(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageAlerts(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	channel, err := Find(r, &project)
	if err != nil {
		return web.Fail(err)
	}
	if err := model.Delete(r, &channel); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Webhook deleted.")
	return web.RedirectRoute("projectwebhooks.index", "organization", org, "project", project.Slug)
}

// Find is the {webhook} of the route, looked up among project's webhooks.
func Find(r *web.Request, project *models.Project) (models.AlertChannel, error) {
	return model.Query[models.AlertChannel]().WhereEq("project_id", project.ID).FromRoute(r, "webhook")
}
