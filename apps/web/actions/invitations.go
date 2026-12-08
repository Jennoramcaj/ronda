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

// InvitationLifetime is how long an invitation link works.
const InvitationLifetime = 72 * time.Hour

var (
	ErrAlreadyMember  = errors.New("already a member of this organization")
	ErrAlreadyInvited = errors.New("already invited: revoke the pending invitation first")
	// ErrInvalidInvitation covers missing, expired, revoked and used
	// invitations alike, so a link never tells them apart.
	ErrInvalidInvitation = errors.New("invalid invitation")
)

// Invite creates an invitation and queues its email. It returns the token,
// which only the hash in the database matches: callers show it once.
func Invite(ctx context.Context, org *models.Organization, inviter *models.User, email string, role models.Role) (string, error) {
	token := rand.Text() + rand.Text() // 2 × 26 base32 characters, 260 bits
	return token, db.Transaction(ctx, func(ctx context.Context) error {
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

		invitation := models.Invitation{
			OrganizationID: org.ID,
			Email:          email,
			Role:           role,
			TokenHash:      tokenHash(token),
			InvitedBy:      &inviter.ID,
			ExpiresAt:      date.Now(ctx).Add(InvitationLifetime),
		}
		if err := model.Create(ctx, &invitation); err != nil {
			return err
		}
		return mail.To(mail.Addr(email)).Queue(ctx, mails.Invitation{
			Organization: org.Name,
			Role:         string(role),
			InvitedBy:    inviter.Name,
			Token:        token,
		})
	})
}

// PendingInvitations lists the organization's invitations nobody used or revoked yet.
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
// link and adds it to the organization. Following the emailed link proves
// the address, so the email counts as verified.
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
	now := date.Now(ctx)
	user := models.User{Name: name, Email: email, Password: hashed, EmailVerifiedAt: &now, IsAdmin: admin}
	return user, model.Create(ctx, &user)
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
