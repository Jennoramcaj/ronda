// Package middleware holds the dashboard's own HTTP middleware.
package middleware

import (
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// PasswordConfirmation is how long a confirmed password unlocks sensitive actions.
const PasswordConfirmation = 15 * time.Minute

const confirmedAtKey = "auth.password_confirmed_at"

// ConfirmPassword records that the user just typed their password.
func ConfirmPassword(r *web.Request) {
	r.Session().Put(confirmedAtKey, date.Now(r).Unix())
}

// PasswordConfirmedUntil is when the last password confirmation stops counting, or zero.
func PasswordConfirmedUntil(r *web.Request) time.Time {
	at, ok := r.Session().Value[int64](confirmedAtKey)
	if !ok {
		return time.Time{}
	}
	return time.Unix(at, 0).Add(PasswordConfirmation)
}

// RequirePassword lets a sensitive action through only within
// PasswordConfirmation of the user typing their password.
type RequirePassword struct{}

func (RequirePassword) Handle(r *web.Request, next web.Next) *web.Response {
	if date.Now(r).Before(PasswordConfirmedUntil(r)) {
		return next(r)
	}
	if r.ExpectsJSON() {
		return web.Abort(http.StatusLocked)
	}
	if r.Method == http.MethodGet {
		// The path of this request, never a URL from input...
		r.Session().Put("url.intended", r.URL.RequestURI())
		return web.RedirectRoute("password.confirm")
	}
	inertia.Flash(r, "confirmPassword", true)
	return web.Back()
}
