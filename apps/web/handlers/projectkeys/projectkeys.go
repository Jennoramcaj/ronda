// Package projectkeys adds and revokes a project's DSN keys.
package projectkeys

import (
	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/projects"
	"app/middleware"
	"app/models"
)

type NewKey struct {
	Label string `json:"label"`
}

func (f *NewKey) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Label, rule.Required, rule.Max(100)))
}

func Store(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageProjects(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[NewKey]()
	if err != nil {
		return web.Fail(err)
	}
	if _, err := actions.CreateKey(r, &project, form.Label); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Key created.")
	return web.RedirectRoute("projects.edit", "organization", org, "project", &project)
}

// Destroy revokes a key of the project: ingest stops accepting it within its cache reload.
func Destroy(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageProjects(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	key, err := model.Query[models.ProjectKey]().WhereEq("project_id", project.ID).FromRoute(r, "key")
	if err != nil {
		return web.Fail(err)
	}
	if err := actions.RevokeKey(r, &key); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Key revoked.")
	return web.RedirectRoute("projects.edit", "organization", org, "project", &project)
}
