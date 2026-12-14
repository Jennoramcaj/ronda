package models

import (
	"context"
	"strconv"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/mail"
)

type User struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	EmailVerifiedAt *time.Time `json:"-"`
	Password        string     `json:"-"`
	RememberToken   *string    `json:"-"`
	IsAdmin         bool       `json:"is_admin" db:",default"`

	TwoFactorSecret        *crypt.Encrypted[string] `json:"-"`
	TwoFactorConfirmedAt   *time.Time               `json:"-"`
	TwoFactorLastCounter   *int64                   `json:"-"`
	TwoFactorRecoveryCodes *db.JSON[[]string]       `json:"-"`

	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

// AuthIdentifier is the ID as text, as fmt.Sprint wrote it before v0.3.0:
// sessions and remember cookies keep matching their users.
func (u User) AuthIdentifier() string {
	return strconv.FormatInt(u.ID, 10)
}

func (u User) AuthPassword() string {
	return u.Password
}

func (u User) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}
	return *u.RememberToken
}

func CurrentUser(ctx context.Context) *User {
	return auth.User[User](ctx)
}

func (u User) MailAddress() mail.Address {
	return mail.Address{Name: u.Name, Email: u.Email}
}

// HasTwoFactor reports whether the user confirmed a TOTP app.
func (u *User) HasTwoFactor() bool {
	return u.TwoFactorConfirmedAt != nil && u.TwoFactorSecret != nil
}

// CreateOrganization lets only the instance admin create organizations.
func CreateOrganization() auth.Ability[User] {
	return func(_ context.Context, user *User) error {
		return auth.Allow(user.IsAdmin)
	}
}

// EmailChange is a pending change of a user's email address, confirmed by
// a single-use link sent to the new address.
type EmailChange struct {
	ID        int64      `json:"-"`
	UserID    int64      `json:"-"`
	Email     string     `json:"email"`
	TokenHash string     `json:"-"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"-"`
	CreatedAt time.Time  `json:"-"`
	UpdatedAt time.Time  `json:"-"`
}
