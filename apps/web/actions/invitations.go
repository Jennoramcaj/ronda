package actions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/mail"
	"go.laravel.com/model"

	"app/mails"
	"app/models"
)

// InvitationDays are the lifetimes an invitation may get, in days, and
// DefaultInvitationDays the one it gets when none is chosen.
var InvitationDays = []int64{1, 3, 7, 14}

const DefaultInvitationDays = 7

var (
	ErrAlreadyMember  = errors.New("already a member of this organization")
	ErrAlreadyInvited = errors.New("already invited: revoke the pending invitation first")
	// ErrInvalidInvitation covers missing, expired, revoked and used
	// invitations alike, so a link never tells them apart.
	ErrInvalidInvitation = errors.New("invalid invitation")
)

// Invite creates an invitation that works for days and queues its email.
// It returns the token, which only the hash in the database matches:
// callers show it once.
func Invite(ctx context.Context, org *models.Organization, inviter *models.User, email string, role models.Role, days int64) (string, models.Invitation, error) {
	token := newToken()
	var invitation models.Invitation
	err := db.Transaction(ctx, func(ctx context.Context) error {
		member, err := db.SelectOne[bool](ctx, `select exists(select 1 from organization_user ou join users u on u.id = ou.user_id
			where ou.organization_id = ? and u.email = ?)`, org.ID, email)
		if err != nil {
			return err
		}
		if member {
			return ErrAlreadyMember
		}
		pending, err := pendingInvitations(ctx, org.ID).WhereEq("email", email).Exists(ctx)
		if err != nil {
			return err
		}
		if pending {
			return ErrAlreadyInvited
		}

		invitation = models.Invitation{
			OrganizationID: org.ID,
			Email:          email,
			Role:           role,
			TokenHash:      tokenHash(token),
			InvitedBy:      &inviter.ID,
			ExpiresAt:      date.Now(ctx).Add(time.Duration(days) * 24 * time.Hour),
		}
		if err := model.Create(ctx, &invitation); err != nil {
			return err
		}
		return queueInvitation(ctx, org, &invitation, inviter, token)
	})
	return token, invitation, err
}

// RenewInvitationToken gives a pending invitation a new token, which voids
// the link of the old one: only hashes are stored, so the old link can't be
// shown or sent again. The expiry stays. With send, the new link is emailed
// to the invited address. It returns the token, to show once.
func RenewInvitationToken(ctx context.Context, org *models.Organization, invitation *models.Invitation, sender *models.User, send bool) (string, error) {
	token := newToken()
	return token, db.Transaction(ctx, func(ctx context.Context) error {
		renewed, err := pendingInvitations(ctx, org.ID).WhereEq("id", invitation.ID).
			Update(ctx, db.Values{"token_hash": tokenHash(token), "updated_at": date.Now(ctx)})
		if err != nil {
			return err
		}
		if renewed == 0 {
			return ErrInvalidInvitation
		}
		if !send {
			return nil
		}
		return queueInvitation(ctx, org, invitation, sender, token)
	})
}

func queueInvitation(ctx context.Context, org *models.Organization, invitation *models.Invitation, sender *models.User, token string) error {
	return mail.To(mail.Addr(invitation.Email)).Queue(ctx, mails.Invitation{
		Organization: org.Name,
		Role:         string(invitation.Role),
		InvitedBy:    sender.Name,
		Email:        invitation.Email,
		ExpiresAt:    invitation.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC"),
		Token:        token,
	})
}

func newToken() string {
	return rand.Text() + rand.Text() // 2 × 26 base32 characters, 260 bits
}

// PendingInvitations lists the organization's invitations nobody used or revoked yet, unexpired.
func PendingInvitations(ctx context.Context, organizationID int64) ([]models.Invitation, error) {
	return pendingInvitations(ctx, organizationID).OrderBy("created_at").Get(ctx)
}

func pendingInvitations(ctx context.Context, organizationID int64) *model.Builder[models.Invitation] {
	return model.Query[models.Invitation]().
		WhereEq("organization_id", organizationID).
		WhereNull("accepted_at").
		WhereNull("revoked_at").
		Where("expires_at", ">", date.Now(ctx))
}

// FindInvitation returns the pending invitation the token opens, with its organization.
func FindInvitation(ctx context.Context, token string) (models.Invitation, models.Organization, error) {
	invitation, err := model.Query[models.Invitation]().
		WhereEq("token_hash", tokenHash(token)).
		WhereNull("accepted_at").
		WhereNull("revoked_at").
		Where("expires_at", ">", date.Now(ctx)).
		First(ctx)
	if db.IsNotFound(err) {
		return invitation, models.Organization{}, ErrInvalidInvitation
	}
	if err != nil {
		return invitation, models.Organization{}, err
	}
	org, err := model.Find[models.Organization](ctx, invitation.OrganizationID)
	return invitation, org, err
}

// RevokeInvitation stops a pending invitation from working.
func RevokeInvitation(ctx context.Context, invitation *models.Invitation) error {
	return model.Update(ctx, invitation, db.Values{"revoked_at": date.Now(ctx)})
}

// AcceptInvitation adds user to the invitation's organization. The user's
// email must be the invited one. A user who is already a member keeps their role.
func AcceptInvitation(ctx context.Context, token string, user *models.User) (models.Organization, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) (models.Organization, error) {
		invitation, org, err := FindInvitation(ctx, token)
		if err != nil {
			return org, err
		}
		if invitation.Email != user.Email {
			return org, ErrInvalidInvitation
		}
		// Single use: only one of two concurrent acceptances updates the row.
		used, err := model.Query[models.Invitation]().
			WhereEq("id", invitation.ID).
			WhereNull("accepted_at").
			Update(ctx, db.Values{"accepted_at": date.Now(ctx)})
		if err != nil {
			return org, err
		}
		if used == 0 {
			return org, ErrInvalidInvitation
		}
		_, err = db.Exec(ctx, `
			insert into organization_user (organization_id, user_id, role, created_at, updated_at)
			values (?, ?, ?, now(), now()) on conflict do nothing`, org.ID, user.ID, invitation.Role)
		return org, err
	})
}

// RegisterInvited creates the account of someone who followed an invitation
// link and adds it to the organization. The email is not marked verified:
// whoever sent the invitation has the same link (docs/security-review.md,
// auth 5).
func RegisterInvited(ctx context.Context, token, name, password string) (models.User, models.Organization, error) {
	var org models.Organization
	user, err := db.TransactionValue(ctx, func(ctx context.Context) (models.User, error) {
		invitation, _, err := FindInvitation(ctx, token)
		if err != nil {
			return models.User{}, err
		}
		user, err := createUser(ctx, name, invitation.Email, password, false)
		if err != nil {
			return user, err
		}
		org, err = AcceptInvitation(ctx, token, &user)
		return user, err
	})
	return user, org, err
}

func createUser(ctx context.Context, name, email, password string, admin bool) (models.User, error) {
	hashed, err := hash.Make(ctx, password)
	if err != nil {
		return models.User{}, err
	}
	user := models.User{Name: name, Email: email, Password: hashed, IsAdmin: admin}
	return user, model.Create(ctx, &user)
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
