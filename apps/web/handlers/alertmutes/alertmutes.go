// Package alertmutes mutes and unmutes an organization's alerts for the user.
package alertmutes

import (
	"net/http"

	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

type Mute struct {
	OrganizationID int64 `json:"organization_id"`
	Muted          bool  `json:"muted"`
}

func (f *Mute) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.OrganizationID, rule.Required))
}

// Update changes only the user's own membership: another organization is 404.
func Update(r *web.Request) *web.Response {
	form, err := r.Validate[Mute]()
	if err != nil {
		return web.Fail(err)
	}
	ok, err := actions.MuteAlerts(r, models.CurrentUser(r).ID, form.OrganizationID, form.Muted)
	if err != nil {
		return web.Fail(err)
	}
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	inertia.Flash(r, "status", "Notification settings saved.")
	return web.RedirectRoute("settings.edit")
}
