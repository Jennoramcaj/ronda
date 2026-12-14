package actions

import (
	"context"
	"errors"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/models"
)

// ErrLastOwner is returned when a change would leave an organization without owners.
var ErrLastOwner = errors.New("an organization needs at least one owner")

// ChangeRole gives a member a new role, keeping at least one owner.
func ChangeRole(ctx context.Context, org *models.Organization, userID int64, role models.Role) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		current, err := lockMember(ctx, org, userID)
		if err != nil {
			return err
		}
		_, err = db.Exec(ctx, `update organization_user set role = ?, updated_at = now()
			where organization_id = ? and user_id = ?`, role, org.ID, userID)
		if err == nil && current == models.Owner && role != models.Owner {
			err = ensureOwner(ctx, org)
		}
		if err == nil {
			err = revokeInvitationsBeyond(ctx, org, userID, role)
		}
		return err
	})
}

// RemoveMember removes a user from the organization, keeping at least one owner.
func RemoveMember(ctx context.Context, org *models.Organization, userID int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		current, err := lockMember(ctx, org, userID)
		if err != nil {
			return err
		}
		_, err = db.Exec(ctx, `delete from organization_user where organization_id = ? and user_id = ?`, org.ID, userID)
		if err == nil {
			err = unassign(ctx, org, userID)
		}
		if err == nil {
			err = revokeInvitationsBeyond(ctx, org, userID, "")
		}
		if err == nil && current == models.Owner {
			err = ensureOwner(ctx, org)
		}
		return err
	})
}

// revokeInvitationsBeyond revokes the pending invitations a member sent that
// their role no longer lets them send: every one when they leave ("") or
// become a member, those for owners and admins when they become an admin.
// A departing owner can't keep a link to come back (docs/security-review.md,
// authorization 1).
func revokeInvitationsBeyond(ctx context.Context, org *models.Organization, userID int64, role models.Role) error {
	var roles []models.Role
	switch role {
	case models.Owner:
		return nil
	case models.Admin:
		roles = []models.Role{models.Owner, models.Admin}
	default:
		roles = []models.Role{models.Owner, models.Admin, models.Member}
	}
	_, err := db.Exec(ctx, `update invitations set revoked_at = ?, updated_at = ?
		where organization_id = ? and invited_by = ? and role in (?) and accepted_at is null and revoked_at is null`,
		date.Now(ctx), date.Now(ctx), org.ID, userID, db.In(roles))
	return err
}

// lockMember locks the organization's member rows, so concurrent changes
// can't each remove a different last owner, and returns the user's role.
func lockMember(ctx context.Context, org *models.Organization, userID int64) (models.Role, error) {
	type row struct {
		UserID int64       `db:"user_id"`
		Role   models.Role `db:"role"`
	}
	rows, err := db.Select[row](ctx,
		`select user_id, role from organization_user where organization_id = ? order by user_id for update`, org.ID)
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if r.UserID == userID {
			return r.Role, nil
		}
	}
	return "", &db.NotFoundError{Table: "organization_user"}
}

func ensureOwner(ctx context.Context, org *models.Organization) error {
	owners, err := db.SelectOne[int](ctx,
		`select count(*) from organization_user where organization_id = ? and role = 'owner'`, org.ID)
	if err == nil && owners == 0 {
		err = ErrLastOwner
	}
	return err
}

// unassign gives back the issues of the organization's projects assigned to
// someone who is leaving it, and forgets that they assigned the others.
func unassign(ctx context.Context, org *models.Organization, userID int64) error {
	_, err := db.Exec(ctx, `update issues set assignee_id = null, assigned_by = null, updated_at = now()
		where assignee_id = ? and project_id in (select id from projects where organization_id = ?)`, userID, org.ID)
	if err == nil {
		_, err = db.Exec(ctx, `update issues set assigned_by = null
			where assigned_by = ? and project_id in (select id from projects where organization_id = ?)`, userID, org.ID)
	}
	return err
}

// Assignee is a member an issue can be assigned to.
type Assignee struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Assignees are the organization's members, by name.
func Assignees(ctx context.Context, org *models.Organization) ([]Assignee, error) {
	return db.Select[Assignee](ctx, `
		select u.id, u.name from organization_user ou join users u on u.id = ou.user_id
		where ou.organization_id = ? order by u.name, u.id`, org.ID)
}
