// Package passwordresets sets a new password from a reset link.
package passwordresets

import (
	"errors"

	"go.laravel.com/auth"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

var limit = rate.PerMinute(5)

type NewPassword struct {
	Token    string `json:"token"`
	Email    string `json:"email" transform:"lowercase"`
	Password string `json:"password"`
}

func (f *NewPassword) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Token, rule.Required, rule.Max(255)),
		rule.Field(&f.Email, rule.Required, rule.Email),
		rule.Field(&f.Password, rule.Required, rule.Password, hash.Password, rule.Confirmed),
	)
}

func Create(r *web.Request) *web.Response {
	return inertia.Render("auth/ResetPassword", inertia.Props{
		"token": r.PathValue("token"),
		"email": r.URL.Query().Get("email"),
	})
}

func Store(r *web.Request) *web.Response {
	form, err := r.Validate[NewPassword]()
	if err != nil {
		return web.Fail(err)
	}
	key := "password-reset:" + r.IP()
	if _, err := rate.Check(r, key, limit); err != nil {
		if tooMany, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			return web.Fail(tooMany.On("email", "Too many attempts. Please try again in :seconds seconds."))
		}
		return web.Fail(err)
	}
	if _, err := auth.ResetPassword[models.User](r, form.Email, form.Token, form.Password); err != nil {
		if _, invalid := errors.AsType[*web.InputError](err); invalid {
			if err := rate.Hit(r, key, limit); err != nil {
				return web.Fail(err)
			}
		}
		return web.Fail(err)
	}
	if err := rate.Clear(r, key); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Your password has been reset. Log in with the new one.")
	return web.RedirectRoute("login")
}
