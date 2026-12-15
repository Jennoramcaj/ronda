package actions

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/cookie"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/models"
)

// ErrRegistrationClosed is returned once the instance has a user: everyone
// else joins by invitation.
var ErrRegistrationClosed = errors.New("registration is closed")

// RegistrationOpen reports whether the instance has no users yet.
func RegistrationOpen(ctx context.Context) (bool, error) {
	exists, err := db.SelectOne[bool](ctx, `select exists(select 1 from users)`)
	return !exists, err
}

// RegisterFirstUser creates the instance admin. Two concurrent registrations
// can both see no users; the unique index on is_admin rejects the second.
func RegisterFirstUser(ctx context.Context, name, email, password string) (models.User, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (models.User, error) {
		open, err := RegistrationOpen(ctx)
		if err != nil {
			return models.User{}, err
		}
		if !open {
			return models.User{}, ErrRegistrationClosed
		}
		user, err := createUser(ctx, name, email, password, true)
		if db.IsUniqueViolation(err) {
			return user, ErrRegistrationClosed
		}
		return user, err
	})
}

// Login logs the user in and records when, for the admin area.
func Login(r *web.Request, user *models.User) error {
	if err := auth.Login(r, user, false); err != nil {
		return err
	}
	_, err := db.Exec(r, `update users set last_login_at = ? where id = ?`, date.Now(r), user.ID)
	return err
}

// Device is the cookie a browser gets once it has logged in, with the email
// it used: encrypted, like every cookie of the web group. Its browser skips
// the login limit per email (sessions.Store).
const Device = "ronda_device"

// DeviceCookie marks the browser as one that logged in with email.
func DeviceCookie(email string) *http.Cookie {
	return cookie.Forever(Device, strings.ToLower(email))
}

// KnownDevice reports whether the browser has logged in with email before.
func KnownDevice(r *web.Request, email string) bool {
	c, err := r.Cookie(Device)
	return err == nil && c.Value == strings.ToLower(email)
}
