// Package twofactorchallenges asks for the second factor of a login whose
// password was right.
package twofactorchallenges

import (
	"errors"
	"fmt"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

// Window is how long the second factor may follow the password.
const Window = 5 * time.Minute

const (
	userKey  = "login.two_factor.user_id"
	untilKey = "login.two_factor.until"
)

var limit = rate.PerMinute(5)

// Begin remembers, for Window, the user whose password was right.
func Begin(r *web.Request, userID int64, now time.Time) {
	r.Session().Regenerate()
	r.Session().Put(userKey, userID)
	r.Session().Put(untilKey, now.Add(Window).Unix())
}

type Challenge struct {
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
}

func (f *Challenge) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Code, rule.Max(10)),
		rule.Field(&f.RecoveryCode, rule.Max(32)),
	)
}

func Create(r *web.Request) *web.Response {
	if _, ok := pending(r); !ok {
		return expired(r)
	}
	return inertia.Render("auth/TwoFactorChallenge")
}

func Store(r *web.Request) *web.Response {
	userID, ok := pending(r)
	if !ok {
		return expired(r)
	}
	form, err := r.Validate[Challenge]()
	if err != nil {
		return web.Fail(err)
	}
	if form.Code == "" && form.RecoveryCode == "" {
		return web.Invalid("code", "Enter the code from your app or a recovery code.")
	}

	key := fmt.Sprintf("two-factor:%d|%s", userID, r.IP())
	if _, err := rate.Check(r, key, limit); err != nil {
		if tooMany, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			return web.Fail(tooMany.On("code", "Too many attempts. Please try again in :seconds seconds."))
		}
		return web.Fail(err)
	}

	user, err := model.Find[models.User](r, userID)
	if err != nil {
		return web.Fail(err)
	}
	var valid bool
	if form.RecoveryCode != "" {
		valid, err = actions.UseRecoveryCode(r, &user, form.RecoveryCode)
	} else {
		valid, err = actions.VerifyTOTP(r, &user, form.Code)
	}
	if err != nil {
		return web.Fail(err)
	}
	if !valid {
		if err := rate.Hit(r, key, limit); err != nil {
			return web.Fail(err)
		}
		if form.RecoveryCode != "" {
			return web.Invalid("recovery_code", "The recovery code is invalid.")
		}
		return web.Invalid("code", "The code is invalid.")
	}

	if err := rate.Clear(r, key); err != nil {
		return web.Fail(err)
	}
	r.Session().Forget(userKey, untilKey)
	if err := auth.Login(r, &user, false); err != nil {
		return web.Fail(err)
	}
	return auth.RedirectIntendedRoute("home")
}

func pending(r *web.Request) (int64, bool) {
	userID, ok := r.Session().Value[int64](userKey)
	until, _ := r.Session().Value[int64](untilKey)
	if !ok || date.Now(r).Unix() >= until {
		return 0, false
	}
	return userID, true
}

func expired(r *web.Request) *web.Response {
	r.Session().Forget(userKey, untilKey)
	inertia.Flash(r, "status", "Your login expired. Please log in again.")
	return web.RedirectRoute("login")
}
