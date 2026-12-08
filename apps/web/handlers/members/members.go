// Package members lists an organization's members, changes their role and
// removes them.
package members

import (
	"errors"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
)

type Member struct {
	ID        int64       `json:"id"`
	Name      string      `json:"name"`
	Email     string      `json:"email"`
	Role      models.Role `json:"role"`
	TwoFactor bool        `json:"twoFactor"`
}

func Index(r *web.Request) *web.Response {
	org, role := middleware.CurrentOrganization(r)
	members, err := db.Select[Member](r, `
		select u.id, u.name, u.email, ou.role, u.two_factor_confirmed_at is not null as two_factor
		from organization_user ou join users u on u.id = ou.user_id
		where ou.organization_id = ? order by u.name, u.id`, org.ID)
	if err != nil {
		return web.Fail(err)
	}
	props := inertia.Props{"members": members, "invitations": []models.Invitation{}}
	if role.AtLeast(models.Admin) {
		invitations, err := actions.PendingInvitations(r, org.ID)
		if err != nil {
			return web.Fail(err)
		}
		props["invitations"] = invitations
	}
	return inertia.Render("members/Index", props)
}

type RoleForm struct {
	Role models.Role `json:"role"`
}

func (f *RoleForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Role, rule.Required, rule.In(models.Roles...)))
}

// Update changes a member's role: owners only.
func Update(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.UpdateOrganization(org)); err != nil {
		return web.Fail(err)
	}
	userID, err := r.PathInt("user")
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[RoleForm]()
	if err != nil {
		return web.Fail(err)
	}
	if err := actions.ChangeRole(r, org, userID, form.Role); err != nil {
		return failed(err)
	}
	inertia.Flash(r, "status", "Role changed.")
	return web.RedirectRoute("members.index", "organization", org)
}

// Destroy removes a member: owners remove anyone, admins only members.
func Destroy(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	userID, err := r.PathInt("user")
	if err != nil {
		return web.Fail(err)
	}
	target, err := models.RoleIn(r, org.ID, userID)
	if err != nil {
		return web.Fail(err)
	}
	if target == "" {
		return web.Fail(&db.NotFoundError{Table: "organization_user"})
	}
	if err := auth.Authorize(r, models.ManageMember(org, target)); err != nil {
		return web.Fail(err)
	}
	if err := actions.RemoveMember(r, org, userID); err != nil {
		return failed(err)
	}
	inertia.Flash(r, "status", "Member removed.")
	return web.RedirectRoute("members.index", "organization", org)
}

func failed(err error) *web.Response {
	if errors.Is(err, actions.ErrLastOwner) {
		return web.Invalid("member", "An organization needs at least one owner.")
	}
	return web.Fail(err)
}
