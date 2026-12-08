// Package recoverycodes replaces a user's two-factor recovery codes.
package recoverycodes

import (
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

func Store(r *web.Request) *web.Response {
	codes, err := actions.RegenerateRecoveryCodes(r, models.CurrentUser(r))
	if err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "recoveryCodes", codes)
	inertia.Flash(r, "status", "New recovery codes. The old ones no longer work.")
	return web.RedirectRoute("two-factor.show")
}
