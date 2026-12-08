package actions

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/model"

	"app/mails"
	"app/models"
)

// EmailChangeLifetime is how long the link to the new address works.
const EmailChangeLifetime = 60 * time.Minute

// ErrInvalidEmailChange is a link that is unknown, used, expired, someone
// else's, or for an address taken in the meantime.
var ErrInvalidEmailChange = errors.New("the email change link is not valid")

// RequestEmailChange starts moving user to email: a single-use link to the new
// address and a notice to the current one, cancelling earlier requests. An
// address that another account uses gets nothing, and the caller can't tell,
// so the form doesn't reveal who has an account.
func RequestEmailChange(ctx context.Context, user *models.User, email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	token := rand.Text() + rand.Text()
	return db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `delete from email_changes where user_id = ? and used_at is null`, user.ID); err != nil {
			return err
		}
		taken, err := db.SelectOne[bool](ctx, `select exists(select 1 from users where lower(email) = ?)`, email)
		if err != nil || taken {
			return err
		}
		change := models.EmailChange{
			UserID: user.ID, Email: email, TokenHash: tokenHash(token), ExpiresAt: date.Now(ctx).Add(EmailChangeLifetime),
		}
		if err := model.Create(ctx, &change); err != nil {
			return err
		}
		err = mail.To(mail.Address{Name: user.Name, Email: email}).
			Queue(ctx, mails.EmailChangeVerification{Name: user.Name, Email: email, Token: token})
		if err != nil {
			return err
		}
		return mail.To(user).Queue(ctx, mails.EmailChangeRequested{Name: user.Name, NewEmail: email})
	})
}

// ConfirmEmailChange applies the change of the token, for the user who asked
// for it, once.
func ConfirmEmailChange(ctx context.Context, user *models.User, token string) (string, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (string, error) {
		changes, err := db.Select[models.EmailChange](ctx, `
			select * from email_changes
			where token_hash = ? and user_id = ? and used_at is null and expires_at > ?
			for update`, tokenHash(token), user.ID, date.Now(ctx))
		if err != nil {
			return "", err
		}
		if len(changes) == 0 {
			return "", ErrInvalidEmailChange
		}
		change := changes[0]
		now := date.Now(ctx)
		_, err = db.Exec(ctx, `update users set email = ?, email_verified_at = ?, updated_at = ? where id = ?`,
			change.Email, now, now, user.ID)
		if db.IsUniqueViolation(err) {
			return "", ErrInvalidEmailChange
		}
		if err != nil {
			return "", err
		}
		_, err = db.Exec(ctx, `update email_changes set used_at = ?, updated_at = ? where id = ?`, now, now, change.ID)
		return change.Email, err
	})
}

// PendingEmailChange is the address a user asked to move to, if any.
func PendingEmailChange(ctx context.Context, userID int64) (*models.EmailChange, error) {
	rows, err := db.Select[models.EmailChange](ctx, `
		select * from email_changes where user_id = ? and used_at is null and expires_at > ?
		order by id desc limit 1`, userID, date.Now(ctx))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// AlertMute is whether a user muted the alerts of one of their organizations.
type AlertMute struct {
	OrganizationID int64  `json:"organization_id"`
	Name           string `json:"name"`
	Muted          bool   `json:"muted"`
}

func AlertMutes(ctx context.Context, userID int64) ([]AlertMute, error) {
	return db.Select[AlertMute](ctx, `
		select o.id as organization_id, o.name, ou.alerts_muted as muted
		from organization_user ou join organizations o on o.id = ou.organization_id
		where ou.user_id = ? order by o.name, o.id`, userID)
}

// MuteAlerts mutes or unmutes an organization's alerts for one of its
// members; for anyone else it changes nothing.
func MuteAlerts(ctx context.Context, userID, organizationID int64, muted bool) (bool, error) {
	n, err := db.Exec(ctx, `update organization_user set alerts_muted = ?, updated_at = now()
		where user_id = ? and organization_id = ?`, muted, userID, organizationID)
	if err != nil {
		return false, err
	}
	affected, err := n.RowsAffected()
	return affected == 1, err
}
