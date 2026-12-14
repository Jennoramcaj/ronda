// Package invitations invites people to an organization and revokes invitations.
package invitations

import (
	"errors"
	"fmt"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/urls"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
)

var inviteLimit = rate.PerHour(20)

type InvitationForm struct {
	Email         string      `json:"email" transform:"lowercase"`
	Role          models.Role `json:"role"`
	ExpiresInDays int64       `json:"expires_in_days"`
}

func (f *InvitationForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.Email, rule.Max(255)),
		rule.Field(&f.Role, rule.Required, rule.In(models.Roles...)),
		rule.Field(&f.ExpiresInDays, rule.In(append([]int64{0}, actions.InvitationDays...)...)),
	)
}

// Link is the flash that shows an invitation link once, with its expiry.
type Link struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
	Emailed   bool      `json:"emailed"`
}

// FlashLink shows the link of a token once, on the members page.
func FlashLink(r *web.Request, token string, expiresAt time.Time, emailed bool) error {
	link, err := urls.Route(r, "invitations.show", "token", token)
	if err != nil {
		return err
	}
	inertia.Flash(r, "invitationLink", Link{URL: link, ExpiresAt: expiresAt, Emailed: emailed})
	return nil
}

// FindPending is the organization's invitation of the route that can still be
// accepted.
func FindPending(r *web.Request, org *models.Organization) (models.Invitation, error) {
	return model.Query[models.Invitation]().
		WhereEq("organization_id", org.ID).
		WhereNull("accepted_at").
		WhereNull("revoked_at").
		Where("expires_at", ">", date.Now(r)).
		FromRoute(r, "invitation")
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
	// Each invitation emails an address the inviter chooses: revoking and
	// inviting again mustn't get around the limit of the resends
	// (docs/security-review.md, 4D).
	if _, err := rate.Attempt(r, fmt.Sprintf("invitations:%d", models.CurrentUser(r).ID), inviteLimit); err != nil {
		if _, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			return web.Invalid("email", "Too many invitations: try again later.")
		}
		return web.Fail(err)
	}
	days := form.ExpiresInDays
	if days == 0 {
		days = actions.DefaultInvitationDays
	}
	token, invitation, err := actions.Invite(r, org, models.CurrentUser(r), form.Email, form.Role, days)
	switch {
	case errors.Is(err, actions.ErrAlreadyMember):
		return web.Invalid("email", "This person is already a member.")
	case errors.Is(err, actions.ErrAlreadyInvited):
		return web.Invalid("email", "This person already has a pending invitation. Revoke it to send a new one.")
	case err != nil:
		return web.Fail(err)
	}
	if err := FlashLink(r, token, invitation.ExpiresAt, true); err != nil {
		return web.Fail(err)
	}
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
