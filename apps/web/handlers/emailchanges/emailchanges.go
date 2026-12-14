// Package emailchanges moves a user to a new email address, confirmed from
// that address.
package emailchanges

import (
	"errors"
	"fmt"

	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

type Change struct {
	Email string `json:"email"`
}

func (f *Change) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Email, rule.Required, rule.Email, rule.Max(255)))
}

// Sent is the answer to every request, so the form doesn't tell whether
// another account uses the address.
const Sent = "Open the link we sent to the new address within 60 minutes to finish the change."

// Store asks for the change: it needs a recently confirmed password.
func Store(r *web.Request) *web.Response {
	form, err := r.Validate[Change]()
	if err != nil {
		return web.Fail(err)
	}
	user := models.CurrentUser(r)
	if form.Email == user.Email {
		return web.Invalid("email", "This is already your email address.")
	}
	// Each request mails an address the user picks: 3 an hour
	// (docs/security-review.md, auth 4).
	if _, err := rate.Attempt(r, fmt.Sprintf("email-changes:%d", user.ID), rate.PerHour(3)); err != nil {
		if tooMany, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			return web.Fail(tooMany.On("email", "Too many email changes. Please try again in :seconds seconds."))
		}
		return web.Fail(err)
	}
	if err := actions.RequestEmailChange(r, user, form.Email); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", Sent)
	return web.RedirectRoute("settings.edit")
}

// Show applies the change of the link, for the logged-in user who asked for it.
func Show(r *web.Request) *web.Response {
	email, err := actions.ConfirmEmailChange(r, models.CurrentUser(r), r.PathValue("token"))
	if errors.Is(err, actions.ErrInvalidEmailChange) {
		inertia.Flash(r, "status", "This link is not valid: it expired, was already used, or belongs to another account.")
		return web.RedirectRoute("settings.edit")
	}
	if err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Your email address is now "+email+".")
	return web.RedirectRoute("settings.edit")
}
