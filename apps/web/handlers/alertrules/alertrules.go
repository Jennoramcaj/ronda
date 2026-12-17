// Package alertrules lists and changes the alert rules of a project.
package alertrules

import (
	"context"
	"slices"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/handlers/projects"
	"app/middleware"
	"app/models"
	"app/telemetry"
)

type Rule struct {
	models.AlertRule
	ChannelIDs []int64 `json:"channel_ids"`
}

type ChannelOption struct {
	ID     int64                `json:"id"`
	Name   string               `json:"name"`
	Type   models.ChannelType   `json:"type"`
	Format models.WebhookFormat `json:"format"`
	Roles  []models.Role        `json:"roles"`
}

func Index(r *web.Request) *web.Response {
	org, role := middleware.CurrentOrganization(r)
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	rules, err := model.Query[models.AlertRule]().WhereEq("project_id", project.ID).WhereNull("channel_id").OrderBy("id").Get(r)
	if err != nil {
		return web.Fail(err)
	}
	out := make([]Rule, 0, len(rules))
	for _, rl := range rules {
		ids, err := db.Select[int64](r, `select alert_channel_id from alert_rule_channel where alert_rule_id = ? order by alert_channel_id`, rl.ID)
		if err != nil {
			return web.Fail(err)
		}
		out = append(out, Rule{AlertRule: rl, ChannelIDs: ids})
	}
	rows, err := model.Query[models.AlertChannel]().WhereEq("organization_id", org.ID).WhereNull("project_id").
		OrderBy("name").OrderBy("id").Get(r)
	if err != nil {
		return web.Fail(err)
	}
	channels := make([]ChannelOption, 0, len(rows))
	for _, c := range rows {
		cfg := c.Settings()
		channels = append(channels, ChannelOption{ID: c.ID, Name: c.Name, Type: c.Type, Format: cfg.Format, Roles: cfg.Roles})
	}
	return inertia.Render("projects/Alerts", inertia.Props{
		"project":   project,
		"rules":     out,
		"channels":  channels,
		"triggers":  models.Triggers,
		"canManage": role.AtLeast(models.Admin),
		"environments": inertia.Lazy(func(ctx context.Context) ([]string, error) {
			return telemetry.ProjectEnvironments(ctx, project.ID)
		}),
	})
}

type Form struct {
	Name         string   `json:"name"`
	Triggers     []string `json:"triggers"`
	Environments []string `json:"environments"`
	ChannelIDs   []int64  `json:"channel_ids"`
	Enabled      bool     `json:"enabled"`
}

func (f *Form) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(100)),
		rule.Field(&f.Triggers, rule.Required, rule.Max(len(models.Triggers)), rule.Each(rule.In(models.Triggers...))),
		rule.Field(&f.Environments, rule.Max(20), rule.Each(rule.Max(200))),
		rule.Field(&f.ChannelIDs, rule.Required, rule.Max(20)),
	)
}

func Store(r *web.Request) *web.Response {
	return save(r, false)
}

func Update(r *web.Request) *web.Response {
	return save(r, true)
}

// save creates or changes a rule. Its channels must be channels of the
// project's organization.
func save(r *web.Request, existing bool) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageAlerts(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	var current models.AlertRule
	if existing {
		if current, err = Find(r, &project); err != nil {
			return web.Fail(err)
		}
	}
	form, err := r.Validate[Form]()
	if err != nil {
		return web.Fail(err)
	}
	channelIDs := slices.Compact(slices.Sorted(slices.Values(form.ChannelIDs)))
	// A project webhook has its own rule: no other rule, of this project or
	// another, may use it.
	owned, err := db.SelectOne[int](r, `
		select count(*) from alert_channels where organization_id = ? and project_id is null and id in (?)`, org.ID, db.In(channelIDs))
	if err != nil {
		return web.Fail(err)
	}
	if owned != len(channelIDs) {
		return web.Invalid("channel_ids", "Choose channels of this organization.")
	}
	triggers := slices.Compact(slices.Sorted(slices.Values(form.Triggers)))
	envs := []string{}
	for _, e := range form.Environments {
		if e == telemetry.NoEnvironment {
			e = ""
		}
		envs = append(envs, e)
	}
	envs = slices.Compact(slices.Sorted(slices.Values(envs)))

	err = db.Transaction(r, func(ctx context.Context) error {
		values := db.Values{"name": form.Name, "triggers": models.TextArray(triggers), "environments": models.TextArray(envs), "enabled": form.Enabled}
		if existing {
			if err := model.Update(ctx, &current, values); err != nil {
				return err
			}
		} else {
			current = models.AlertRule{ProjectID: project.ID, Name: form.Name, Triggers: triggers, Environments: envs, Enabled: form.Enabled}
			if err := model.Create(ctx, &current); err != nil {
				return err
			}
		}
		if _, err := db.Exec(ctx, `delete from alert_rule_channel where alert_rule_id = ?`, current.ID); err != nil {
			return err
		}
		for _, id := range channelIDs {
			if _, err := db.Exec(ctx, `insert into alert_rule_channel (alert_rule_id, alert_channel_id) values (?, ?)`, current.ID, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Rule saved.")
	return web.RedirectRoute("alertrules.index", "organization", org, "project", project.Slug)
}

func Destroy(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageAlerts(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	current, err := Find(r, &project)
	if err != nil {
		return web.Fail(err)
	}
	if err := model.Delete(r, &current); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Rule deleted.")
	return web.RedirectRoute("alertrules.index", "organization", org, "project", project.Slug)
}

// Find is the {rule} of the route, looked up inside project among the rules
// users write: a project webhook's rule changes with its webhook.
func Find(r *web.Request, project *models.Project) (models.AlertRule, error) {
	return model.Query[models.AlertRule]().WhereEq("project_id", project.ID).WhereNull("channel_id").FromRoute(r, "rule")
}
