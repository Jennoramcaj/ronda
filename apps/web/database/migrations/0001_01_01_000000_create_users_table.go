package migrations

import (
	"context"

	"go.laravel.com/schema"
	"go.laravel.com/session"
)

func createUsersTable(ctx context.Context) error {
	err := schema.Create(ctx, "users", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("email").Unique()
		table.Timestamp("email_verified_at").Nullable()
		table.String("password")
		table.RememberToken()
		table.Timestamps()
	})
	if err == nil {
		err = withTimeZone(ctx, "users", "email_verified_at", "created_at", "updated_at")
	}
	if err != nil {
		return err
	}

	return session.CreateTable(ctx)
}
