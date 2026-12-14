// Package passwords changes the logged-in user's password.
package passwords

import (
	"go.laravel.com/auth"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/middleware"
)

type UpdatePassword struct {
	CurrentPassword string `json:"current_password"`
	Password        string `json:"password"`
}

func (f *UpdatePassword) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.CurrentPassword, rule.Required, auth.CurrentPassword),
		rule.Field(&f.Password, rule.Required, rule.Password, hash.Password, rule.Confirmed),
	)
}

// Update stores the new password; every other session is logged out, and
// this one gets a new ID.
func Update(r *web.Request) *web.Response {
	var form UpdatePassword
	if err := middleware.CheckPassword(r, "current_password", func() (err error) {
		form, err = r.Validate[UpdatePassword]()
		return err
	}); err != nil {
		return web.Fail(err)
	}
	if err := auth.UpdatePassword(r, form.Password); err != nil {
		return web.Fail(err)
	}
	r.Session().Regenerate()
	inertia.Flash(r, "status", "Password changed. Your other sessions are logged out.")
	return web.RedirectRoute("settings.edit")
}
