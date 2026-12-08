package models

import (
	"context"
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

// NeedsTwoFactor reports whether the user is an owner or admin of an
// organization, and so may not work without two-factor authentication.
func (u *User) NeedsTwoFactor(ctx context.Context) (bool, error) {
	return db.SelectOne[bool](ctx, `
		select exists(select 1 from organization_user where user_id = ? and role in ('owner', 'admin'))`, u.ID)
}

// CreateOrganization lets only the instance admin create organizations.
func CreateOrganization() auth.Ability[User] {
	return func(_ context.Context, user *User) error {
		return auth.Allow(user.IsAdmin)
	}
}
