// Package registrations creates the first account, the instance admin.
package registrations

import (
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"sync"

	"go.laravel.com/config"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/services"
)

type SignUp struct {
	Name     string `json:"name"`
	Email    string `json:"email" transform:"lowercase"`
	Password string `json:"password"`
	Token    string `json:"token"`
}

// logged writes the setup link to the log once per process.
var logged sync.Once

// tokenValid reports whether the request carries the setup token, when the
// instance needs one (in production, where the dashboard is public: whoever
// registers first is the instance admin).
func tokenValid(r *web.Request, token string) bool {
	want := services.From(r).SetupToken
	return want == "" || subtle.ConstantTimeCompare([]byte(token), []byte(want)) == 1
}

func (f *SignUp) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Email, rule.Required, rule.Email, rule.Max(255)),
		rule.Field(&f.Password, rule.Required, rule.Password, hash.Password, rule.Confirmed),
	)
}

func Create(r *web.Request) *web.Response {
	open, err := actions.RegistrationOpen(r)
	if err != nil {
		return web.Fail(err)
	}
	if !open {
		return web.Abort(http.StatusNotFound)
	}
	token := r.URL.Query().Get("token")
	if !tokenValid(r, token) {
		logged.Do(func() {
			slog.WarnContext(r, "registration is open: create the first account, the instance admin, at this link",
				"url", config.From(r).App.URL+"/register?token="+services.From(r).SetupToken)
		})
		return inertia.Render("auth/Register", inertia.Props{"needsToken": true})
	}
	return inertia.Render("auth/Register", inertia.Props{"token": token})
}

func Store(r *web.Request) *web.Response {
	form, err := r.Validate[SignUp]()
	if err != nil {
		return web.Fail(err)
	}
	if !tokenValid(r, form.Token) {
		return web.Abort(http.StatusForbidden)
	}
	user, err := actions.RegisterFirstUser(r, form.Name, form.Email, form.Password)
	if errors.Is(err, actions.ErrRegistrationClosed) {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(err)
	}
	if err := actions.Login(r, &user); err != nil {
		return web.Fail(err)
	}
	return web.RedirectRoute("home")
}
