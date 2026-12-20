package admin

import (
	"errors"
	"fmt"
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
)

// envMailer is the environment's mailer, nil in panel mode.
func envMailer(r *web.Request) any {
	m := config.From(r).Mail.Mailer
	if m == actions.PanelMailerName {
		return nil
	}
	return map[string]any{"mailer": m}
}

// Mail shows the mail settings, read only when the environment chooses the mailer.
func Mail(r *web.Request) *web.Response {
	s, err := actions.CurrentMailSettings(r)
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("admin/Mail", inertia.Props{
		"providers": actions.MailProviders,
		"settings":  actions.MailPage(s),
		"env":       envMailer(r),
	})
}

// UpdateMail saves the panel's mail settings: they hold credentials, so the
// password must be confirmed. The environment, when it sets the mailer, wins.
func UpdateMail(r *web.Request) *web.Response {
	if envMailer(r) != nil {
		return web.Abort(http.StatusForbidden)
	}
	if !date.Now(r).Before(middleware.PasswordConfirmedUntil(r)) {
		return middleware.RequirePassword{}.Handle(r, nil)
	}
	in, err := r.Bind[actions.MailInput]()
	if err != nil {
		return web.Fail(err)
	}
	err = actions.SaveMailSettings(r, in, models.CurrentUser(r).ID)
	if errs, ok := errors.AsType[actions.MailErrors](err); ok {
		var invalid validation.Errors
		for field, message := range errs {
			invalid.Add(field, message)
		}
		return web.InvalidErrors(invalid)
	}
	if err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Mail settings saved.")
	return web.RedirectRoute("admin.mail")
}

var testMailLimit = rate.PerMinute(5)

// TestMail sends a mail to the admin at once, through the mailer in use.
func TestMail(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	// Each test holds this request and a connection to the provider.
	if _, err := rate.Attempt(r, fmt.Sprintf("mail-tests:%d", user.ID), testMailLimit); err != nil {
		if _, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			inertia.Flash(r, "status", "Too many test mails: try again in a minute.")
			return web.RedirectRoute("admin.mail")
		}
		return web.Fail(err)
	}
	if err := actions.SendTestMail(r, user); err != nil {
		inertia.Flash(r, "status", "The test mail failed: "+err.Error())
	} else {
		inertia.Flash(r, "status", "Test mail sent to "+user.Email+".")
	}
	return web.RedirectRoute("admin.mail")
}
