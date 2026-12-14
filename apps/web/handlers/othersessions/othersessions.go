// Package othersessions logs the user out of their other devices.
package othersessions

import (
	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/middleware"
)

type LogoutOtherDevices struct {
	Password string `json:"password"`
}

func (f *LogoutOtherDevices) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Password, rule.Required, auth.CurrentPassword))
}

func Destroy(r *web.Request) *web.Response {
	var form LogoutOtherDevices
	if err := middleware.CheckPassword(r, "password", func() (err error) {
		form, err = r.Validate[LogoutOtherDevices]()
		return err
	}); err != nil {
		return web.Fail(err)
	}
	if err := auth.UpdatePassword(r, form.Password); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "You're logged out on your other devices.")
	return web.RedirectRoute("settings.edit")
}
