// Package passwordconfirmations asks the user for their password before a
// sensitive action (docs/architecture.md, "Account e accesso").
package passwordconfirmations

import (
	"errors"
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
)

var limit = rate.PerMinute(5)

type Confirmation struct {
	Password string `json:"password"`
}

func (f *Confirmation) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Password, rule.Required, auth.CurrentPassword))
}

func Create(r *web.Request) *web.Response {
	return inertia.Render("auth/ConfirmPassword")
}

// Store confirms the password. The full page goes on to the page that sent
// the user to it; the confirmation dialog stays on its page.
func Store(r *web.Request) *web.Response {
	key := fmt.Sprintf("confirm-password:%d", models.CurrentUser(r).ID)
	if _, err := rate.Check(r, key, limit); err != nil {
		if tooMany, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			return web.Fail(tooMany.On("password", "Too many attempts. Please try again in :seconds seconds."))
		}
		return web.Fail(err)
	}
	if _, err := r.Validate[Confirmation](); err != nil {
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
	middleware.ConfirmPassword(r)
	if r.Session().Has("url.intended") {
		return auth.RedirectIntendedRoute("home")
	}
	return web.Back()
}
