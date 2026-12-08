package actions

import (
	"context"
	"errors"

	"go.laravel.com/db"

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
