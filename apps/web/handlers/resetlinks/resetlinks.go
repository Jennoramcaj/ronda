// Package resetlinks emails password reset links.
package resetlinks

import (
	"context"
	"errors"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/mail"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/mails"
	"app/models"
)

// Sent is the same message whether the email has an account or not.
const Sent = "If that email has an account, we've sent it a reset link."

type ForgotPassword struct {
	Email string `json:"email" transform:"lowercase"`
}

func (f *ForgotPassword) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Email, rule.Required, rule.Email))
}

func Create(r *web.Request) *web.Response {
	return inertia.Render("auth/ForgotPassword")
}

func Store(r *web.Request) *web.Response {
	form, err := r.Validate[ForgotPassword]()
	if err != nil {
		return web.Fail(err)
	}
	if _, err := rate.Attempt(r, "reset-link:"+r.IP(), rate.PerMinute(5)); err != nil {
		if tooMany, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			return web.Fail(tooMany.On("email", "Too many requests. Please try again in :seconds seconds."))
		}
		return web.Fail(err)
	}
	err = auth.SendResetLinkWith(r, form.Email, func(ctx context.Context, user *models.User, link string) error {
		return mail.To(user).Queue(ctx, mails.ResetPassword{Name: user.Name, Link: link, Minutes: 60})
	})
	if err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", Sent)
	return web.RedirectRoute("password.request")
}
