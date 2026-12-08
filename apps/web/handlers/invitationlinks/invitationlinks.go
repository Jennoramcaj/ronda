// Package invitationlinks opens an invitation link: a logged-in user with
// the invited email accepts it, someone without an account creates one.
package invitationlinks

import (
	"errors"
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

var limit = rate.PerMinute(10)

func Show(r *web.Request) *web.Response {
	if res := throttled(r); res != nil {
		return res
	}
	token := r.PathValue("token")
	invitation, org, err := actions.FindInvitation(r, token)
	if errors.Is(err, actions.ErrInvalidInvitation) {
		return invalid(r)
	}
	if err != nil {
		return web.Fail(err)
	}

	props := inertia.Props{
		"token":        token,
		"organization": org.Name,
		"role":         invitation.Role,
		"email":        invitation.Email,
	}
	if user := models.CurrentUser(r); user != nil {
		props["mode"] = "accept"
		if user.Email != invitation.Email {
			props["mode"] = "wrongAccount"
		}
		return inertia.Render("invitations/Show", props)
	}
	exists, err := model.Query[models.User]().WhereEq("email", invitation.Email).Exists(r)
	if err != nil {
		return web.Fail(err)
	}
	props["mode"] = "register"
	if exists {
		props["mode"] = "login"
		r.Session().Put("url.intended", r.URL.RequestURI())
	}
	return inertia.Render("invitations/Show", props)
}

type Account struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (f *Account) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Password, rule.Required, rule.Password, hash.Password, rule.Confirmed),
	)
}

func Store(r *web.Request) *web.Response {
	if res := throttled(r); res != nil {
		return res
	}
	token := r.PathValue("token")

	if user := models.CurrentUser(r); user != nil {
		org, err := actions.AcceptInvitation(r, token, user)
		if errors.Is(err, actions.ErrInvalidInvitation) {
			return invalid(r)
		}
		if err != nil {
			return web.Fail(err)
		}
		inertia.Flash(r, "status", "You joined "+org.Name+".")
		return web.RedirectRoute("organizations.show", "organization", &org)
	}

	form, err := r.Validate[Account]()
	if err != nil {
		return web.Fail(err)
	}
	user, org, err := actions.RegisterInvited(r, token, form.Name, form.Password)
	if errors.Is(err, actions.ErrInvalidInvitation) {
		return invalid(r)
	}
	if db.IsUniqueViolation(err) {
		// The email has an account: its owner accepts after logging in.
		return web.RedirectRoute("login")
	}
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Login(r, &user, false); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Welcome to "+org.Name+".")
	return web.RedirectRoute("organizations.show", "organization", &org)
}

func throttled(r *web.Request) *web.Response {
	if _, err := rate.Check(r, "invitation:"+r.IP(), limit); err != nil {
		return web.Fail(err)
	}
	return nil
}

// invalid is the one page for missing, expired, revoked and used invitations.
func invalid(r *web.Request) *web.Response {
	if err := rate.Hit(r, "invitation:"+r.IP(), limit); err != nil {
		return web.Fail(err)
	}
	return inertia.Render("invitations/Invalid").WithStatus(http.StatusNotFound)
}
