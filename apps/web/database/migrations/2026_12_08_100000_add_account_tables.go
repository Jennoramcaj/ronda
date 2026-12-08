package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// addAccountTables adds what phase 1B-1 needs: the instance admin and
// two-factor columns on users, invitations, and project deletion
// (docs/architecture.md, "Multi-utente e multi-progetto").
func addAccountTables(ctx context.Context) error {
	err := schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Boolean("is_admin").Default(false)
		table.Text("two_factor_secret").Nullable()
		table.Timestamp("two_factor_confirmed_at").Nullable()
		table.BigInteger("two_factor_last_counter").Nullable()
		table.JSONB("two_factor_recovery_codes").Nullable()
	})
	if err == nil {
		err = withTimeZone(ctx, "users", "two_factor_confirmed_at")
	}
	if err != nil {
		return err
	}
	// Only the first user is the instance admin: two concurrent registrations
	// both see no users, and the second insert fails here.
	if _, err := db.Exec(ctx, `create unique index users_single_admin_unique on users ((true)) where is_admin`); err != nil {
		return err
	}

	err = schema.Create(ctx, "invitations", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("organization_id").Constrained().CascadeOnDelete()
		table.String("email")
		table.Enum("role", "owner", "admin", "member")
		table.Char("token_hash").Length(64).Unique()
		table.ForeignID("invited_by").Nullable().References("users").NullOnDelete()
		table.Timestamp("expires_at")
		table.Timestamp("accepted_at").Nullable()
		table.Timestamp("revoked_at").Nullable()
		table.Timestamps()
		table.Index("organization_id", "accepted_at", "revoked_at")
	})
	if err == nil {
		err = withTimeZone(ctx, "invitations", "expires_at", "accepted_at", "revoked_at", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	err = schema.Alter(ctx, "projects", func(table *schema.Blueprint) {
		table.Timestamp("deletion_requested_at").Nullable()
	})
	if err == nil {
		err = withTimeZone(ctx, "projects", "deletion_requested_at")
	}
	return err
}
