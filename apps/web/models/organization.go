package models

import (
	"context"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
)

type Organization struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

func (Organization) RouteKeyName() string { return "slug" }

// Role is a user's role in an organization (docs/architecture.md, "Ruoli per organizzazione").
type Role string

const (
	Owner  Role = "owner"
	Admin  Role = "admin"
	Member Role = "member"
)

var Roles = []Role{Owner, Admin, Member}

func (r Role) rank() int {
	switch r {
	case Owner:
		return 3
	case Admin:
		return 2
	case Member:
		return 1
	}
	return 0
}

// AtLeast reports whether r grants at least what min grants.
func (r Role) AtLeast(min Role) bool { return r.rank() >= min.rank() }

// OrganizationSummary is an organization as the layout shows it.
type OrganizationSummary struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
	Role Role   `json:"role"`
}

// OrganizationsOf lists the organizations the user belongs to.
func OrganizationsOf(ctx context.Context, userID int64) ([]OrganizationSummary, error) {
	return db.Select[OrganizationSummary](ctx, `
		select o.id, o.name, o.slug, ou.role from organizations o
		join organization_user ou on ou.organization_id = o.id
		where ou.user_id = ? order by o.name, o.id`, userID)
}

// RoleIn returns the user's role in the organization, or "" when the user
// is not a member.
func RoleIn(ctx context.Context, organizationID, userID int64) (Role, error) {
	roles, err := db.Select[Role](ctx,
		`select role from organization_user where organization_id = ? and user_id = ?`, organizationID, userID)
	if err != nil || len(roles) == 0 {
		return "", err
	}
	return roles[0], nil
}

// ViewOrganization lets members in, and answers 404 to everyone else so an
// organization's existence never leaks.
func ViewOrganization(org *Organization) auth.Ability[User] {
	return withRole(org, Member)
}

// UpdateOrganization lets owners rename the organization and change roles.
func UpdateOrganization(org *Organization) auth.Ability[User] {
	return withRole(org, Owner)
}

// ManageProjects lets admins and owners create, change and delete projects and keys.
func ManageProjects(org *Organization) auth.Ability[User] {
	return withRole(org, Admin)
}

// ManageMember lets owners invite, remove or revoke the invitation of
// anyone, and admins only of members.
func ManageMember(org *Organization, role Role) auth.Ability[User] {
	if role == Member {
		return withRole(org, Admin)
	}
	return withRole(org, Owner)
}

func withRole(org *Organization, min Role) auth.Ability[User] {
	return func(ctx context.Context, user *User) error {
		role, err := RoleIn(ctx, org.ID, user.ID)
		if err != nil {
			return err
		}
		if role == "" {
			return auth.DenyAsNotFound()
		}
		return auth.Allow(role.AtLeast(min))
	}
}
