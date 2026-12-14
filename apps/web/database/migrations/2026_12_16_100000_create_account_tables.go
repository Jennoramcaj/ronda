package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createAccountTables adds the accounts and the organizations
// (docs/architecture.md, "Multi-utente e multi-progetto", "Account e
// accesso"): the instance admin and two-factor columns of users,
// organizations with their members' roles, invitations, email changes, and
// the instance settings of the admin area.
func createAccountTables(ctx context.Context) error {
	err := schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Boolean("is_admin").Default(false)
		table.Text("two_factor_secret").Nullable()
		table.Timestamp("two_factor_confirmed_at").Nullable()
		table.BigInteger("two_factor_last_counter").Nullable()
		table.JSONB("two_factor_recovery_codes").Nullable()
		table.Timestamp("last_login_at").Nullable()
	})
	if err == nil {
		err = withTimeZone(ctx, "users", "two_factor_confirmed_at", "last_login_at")
	}
	if err != nil {
		return err
	}
	// Only the first user is the instance admin: two concurrent registrations
	// both see no users, and the second insert fails here.
	if _, err := db.Exec(ctx, `create unique index users_single_admin_unique on users ((true)) where is_admin`); err != nil {
		return err
	}

	err = schema.Create(ctx, "organizations", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("slug").Unique()
		table.Timestamps()
	})
	if err == nil {
		err = withTimeZone(ctx, "organizations", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	// Muting alerts belongs to one membership, and goes with it.
	err = schema.Create(ctx, "organization_user", func(table *schema.Blueprint) {
		table.ForeignID("organization_id").Constrained().CascadeOnDelete()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.Enum("role", "owner", "admin", "member")
		table.Timestamps()
		table.Boolean("alerts_muted").Default(false)
		table.Primary("organization_id", "user_id")
	})
	if err == nil {
		err = withTimeZone(ctx, "organization_user", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	// Tokens are stored as sha256: the database never holds a valid link.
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

	err = schema.Create(ctx, "email_changes", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("email")
		table.Char("token_hash").Length(64).Unique()
		table.Timestamp("expires_at")
		table.Timestamp("used_at").Nullable()
		table.Timestamps()
	})
	if err == nil {
		err = withTimeZone(ctx, "email_changes", "expires_at", "used_at", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	// The retention of the instance, one row, with its bounds as constraints
	// (docs/architecture.md, "Retention"): the defaults are those of the
	// policies the telemetry migrations create.
	_, err = db.Exec(ctx, `
		create table instance_settings (
			id                smallint primary key default 1 check (id = 1),
			spans_days        integer not null default 7   check (spans_days between 1 and 30),
			events_days       integer not null default 30  check (events_days between 7 and 90),
			transactions_days integer not null default 30  check (transactions_days between 7 and 90),
			logs_days         integer not null default 30  check (logs_days between 7 and 90),
			check_ins_days    integer not null default 30  check (check_ins_days between 7 and 90),
			minute_days       integer not null default 30  check (minute_days between 7 and 90),
			hour_days         integer not null default 395 check (hour_days between 30 and 400),
			day_days          integer not null default 395 check (day_days between 90 and 800),
			updated_by        bigint references users (id) on delete set null,
			updated_at        timestamptz,
			check (hour_days >= minute_days and day_days >= hour_days)
		);
		insert into instance_settings default values;
	`)
	return err
}
