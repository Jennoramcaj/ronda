// Package settings shows the account settings and changes the user's name.
package settings

import (
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/notificationsettings"
	"app/models"
)

type Profile struct {
	Name string `json:"name"`
}

func (f *Profile) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required, rule.Max(255)))
}

func Edit(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	mutes, err := actions.AlertMutes(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	pending, err := actions.PendingEmailChange(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	notifications, err := notificationsettings.Of(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("settings/Account", inertia.Props{"alertMutes": mutes, "pendingEmail": pending, "notifications": notifications})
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
