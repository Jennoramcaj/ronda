// Package recoverycodes replaces a user's two-factor recovery codes.
package recoverycodes

import (
	"errors"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

func Store(r *web.Request) *web.Response {
	codes, err := actions.RegenerateRecoveryCodes(r, models.CurrentUser(r))
	if errors.Is(err, actions.ErrTwoFactorOff) {
		return web.Invalid("two_factor", "Two-factor authentication is off: there are no recovery codes to replace.")
	}
	if err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "recoveryCodes", codes)
	inertia.Flash(r, "status", "New recovery codes. The old ones no longer work.")
	return web.RedirectRoute("two-factor.show")
}
