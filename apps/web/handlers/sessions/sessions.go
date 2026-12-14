// Package sessions logs users in and out.
package sessions

import (
	"errors"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/twofactorchallenges"
	"app/models"
)

// Failed is the one message for an unknown email and a wrong password alike.
const Failed = "These credentials do not match our records."

// Failed logins: 5 a minute per email and address, and 20 an hour per email
// on any address (docs/security-review.md, auth 1).
var (
	limit      = rate.PerMinute(5)
	emailLimit = rate.PerHour(20)
)

type Login struct {
	Email    string `json:"email" transform:"lowercase"`
	Password string `json:"password"`
}

func (f *Login) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.Email),
		rule.Field(&f.Password, rule.Required),
	)
}

func Create(r *web.Request) *web.Response {
	open, err := actions.RegistrationOpen(r)
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("auth/Login", inertia.Props{"canRegister": open})
}

func Store(r *web.Request) *web.Response {
	form, err := r.Validate[Login]()
	if err != nil {
		return web.Fail(err)
	}

	email := strings.ToLower(form.Email)
	keys := []string{"login:" + email + "|" + r.IP(), "login:" + email}
	limits := []rate.Limit{limit, emailLimit}
	for i, key := range keys {
		if _, err := rate.Check(r, key, limits[i]); err != nil {
			if tooMany, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
				return web.Fail(tooMany.On("email", "Too many login attempts. Please try again in :seconds seconds."))
			}
			return web.Fail(err)
		}
	}

	user, err := auth.Validate[models.User](r, form.Email, form.Password)
	if err != nil {
		return web.Fail(err)
	}
	if user == nil {
		for i, key := range keys {
			if err := rate.Hit(r, key, limits[i]); err != nil {
				return web.Fail(err)
			}
		}
		return web.Invalid("email", Failed)
	}
	for _, key := range keys {
		if err := rate.Clear(r, key); err != nil {
			return web.Fail(err)
		}
	}

	if user.HasTwoFactor() {
		twofactorchallenges.Begin(r, user.ID, date.Now(r))
		return web.RedirectRoute("two-factor.challenge")
	}
	if err := actions.Login(r, user); err != nil {
		return web.Fail(err)
	}
	return auth.RedirectIntendedRoute("home")
}

func Destroy(r *web.Request) *web.Response {
	if err := auth.Logout(r); err != nil {
		return web.Fail(err)
	}
	inertia.ClearHistory(r)
	return web.RedirectRoute("login")
}
