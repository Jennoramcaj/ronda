// Package passwordconfirmations asks the user for their password before a
// sensitive action (docs/architecture.md, "Account and access").
package passwordconfirmations

import (
	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/middleware"
)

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
	if err := middleware.CheckPassword(r, "password", func() error {
		_, err := r.Validate[Confirmation]()
		return err
	}); err != nil {
		return web.Fail(err)
	}
	middleware.ConfirmPassword(r)
	if r.Session().Has("url.intended") {
		return auth.RedirectIntendedRoute("home")
	}
	return web.Back()
}
