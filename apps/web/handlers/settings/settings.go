// Package settings shows the account settings and changes the user's name.
package settings

import (
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

type Profile struct {
	Name string `json:"name"`
}

func (f *Profile) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required, rule.Max(255)))
}

func Edit(r *web.Request) *web.Response {
	return inertia.Render("settings/Account")
}

func Update(r *web.Request) *web.Response {
	form, err := r.Validate[Profile]()
	if err != nil {
		return web.Fail(err)
	}
	if err := model.Update(r, models.CurrentUser(r), db.Values{"name": form.Name}); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Name saved.")
	return web.RedirectRoute("settings.edit")
}
