// Package invitations invites people to an organization and revokes invitations.
package invitations

import (
	"errors"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/urls"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
)

type InvitationForm struct {
	Email string      `json:"email" transform:"lowercase"`
	Role  models.Role `json:"role"`
}

func (f *InvitationForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.Email, rule.Max(255)),
		rule.Field(&f.Role, rule.Required, rule.In(models.Roles...)),
	)
}

// Store invites someone, emails them the link and shows it once to the inviter.
func Store(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	form, err := r.Validate[InvitationForm]()
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r, models.ManageMember(org, form.Role)); err != nil {
		return web.Fail(err)
	}
	token, err := actions.Invite(r, org, models.CurrentUser(r), form.Email, form.Role)
	switch {
	case errors.Is(err, actions.ErrAlreadyMember):
		return web.Invalid("email", "This person is already a member.")
	case errors.Is(err, actions.ErrAlreadyInvited):
		return web.Invalid("email", "This person already has a pending invitation. Revoke it to send a new one.")
	case err != nil:
		return web.Fail(err)
	}
	link, err := urls.Route(r, "invitations.show", "token", token)
	if err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "invitationLink", link)
	return web.RedirectRoute("members.index", "organization", org)
}

// Destroy revokes a pending invitation of this organization.
func Destroy(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	// The least role that revokes any invitation, before the lookup: a member
	// can't tell which ids exist (docs/security-review.md, authorization 3).
	if err := auth.Authorize(r, models.ManageMember(org, models.Member)); err != nil {
		return web.Fail(err)
	}
	invitation, err := model.Query[models.Invitation]().
		WhereEq("organization_id", org.ID).
		WhereNull("accepted_at").
		WhereNull("revoked_at").
		FromRoute(r, "invitation")
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r, models.ManageMember(org, invitation.Role)); err != nil {
		return web.Fail(err)
	}
	if err := actions.RevokeInvitation(r, &invitation); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Invitation revoked.")
	return web.RedirectRoute("members.index", "organization", org)
}
