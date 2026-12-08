// Package organizations creates, shows and renames organizations.
package organizations

import (
	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
)

type OrganizationForm struct {
	Name string `json:"name"`
}

func (f *OrganizationForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required, rule.Max(100)))
}

func Create(r *web.Request) *web.Response {
	if err := auth.Authorize(r, models.CreateOrganization()); err != nil {
		return web.Fail(err)
	}
	return inertia.Render("organizations/Create")
}

func Store(r *web.Request) *web.Response {
	if err := auth.Authorize(r, models.CreateOrganization()); err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[OrganizationForm]()
	if err != nil {
		return web.Fail(err)
	}
	org, err := actions.CreateOrganization(r, models.CurrentUser(r), form.Name)
	if err != nil {
		return web.Fail(err)
	}
	return web.RedirectRoute("organizations.show", "organization", &org)
}

func Show(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	return web.RedirectRoute("members.index", "organization", org)
}

func Edit(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	canUpdate, err := auth.Can(r, models.UpdateOrganization(org))
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("organizations/Edit", inertia.Props{"canUpdate": canUpdate})
}

func Update(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.UpdateOrganization(org)); err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[OrganizationForm]()
	if err != nil {
		return web.Fail(err)
	}
	if err := model.Update(r, org, db.Values{"name": form.Name}); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Organization renamed.")
	return web.RedirectRoute("organizations.edit", "organization", org)
}
