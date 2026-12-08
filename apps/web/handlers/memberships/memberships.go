// Package memberships lets a user leave an organization.
package memberships

import (
	"errors"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
)

func Destroy(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	err := actions.RemoveMember(r, org, models.CurrentUser(r).ID)
	if errors.Is(err, actions.ErrLastOwner) {
		return web.Invalid("member", "You're the last owner. Make someone else an owner before you leave.")
	}
	if err != nil {
		return web.Fail(err)
	}
	r.Session().Forget(middleware.LastOrganizationKey, middleware.LastProjectKey)
	inertia.Flash(r, "status", "You left "+org.Name+".")
	return web.RedirectRoute("home")
}
