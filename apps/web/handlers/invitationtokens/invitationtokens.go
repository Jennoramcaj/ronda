// Package invitationtokens gives a pending invitation a new link, emailed or
// shown once ("Resend email", "Copy link").
package invitationtokens

import (
	"errors"
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/invitations"
	"app/middleware"
	"app/models"
)

var limit = rate.PerHour(10)

type Renewal struct {
	Delivery string `json:"delivery"`
}

func (f *Renewal) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Delivery, rule.Required, rule.In("email", "link")))
}

// Store replaces the invitation's token, which voids its old link, and
// emails the new one or shows it once.
func Store(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	// The least role that manages any invitation, before the lookup, as Destroy does.
	if err := auth.Authorize(r, models.ManageMember(org, models.Member)); err != nil {
		return web.Fail(err)
	}
	invitation, err := invitations.FindPending(r, org)
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r, models.ManageMember(org, invitation.Role)); err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[Renewal]()
	if err != nil {
		return web.Fail(err)
	}
	user := models.CurrentUser(r)
	if _, err := rate.Attempt(r, fmt.Sprintf("invitation-tokens:%d", user.ID), limit); err != nil {
		if _, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			inertia.Flash(r, "status", "Too many new invitation links: try again later.")
			return web.RedirectRoute("members.index", "organization", org)
		}
		return web.Fail(err)
	}
	send := form.Delivery == "email"
	token, err := actions.RenewInvitationToken(r, org, &invitation, user, send)
	if errors.Is(err, actions.ErrInvalidInvitation) {
		inertia.Flash(r, "status", "This invitation is no longer pending.")
		return web.RedirectRoute("members.index", "organization", org)
	}
	if err != nil {
		return web.Fail(err)
	}
	if send {
		inertia.Flash(r, "status", "We've emailed a new link to "+invitation.Email+". The previous link no longer works.")
		return web.RedirectRoute("members.index", "organization", org)
	}
	if err := invitations.FlashLink(r, token, invitation.ExpiresAt, false); err != nil {
		return web.Fail(err)
	}
	return web.RedirectRoute("members.index", "organization", org)
}
