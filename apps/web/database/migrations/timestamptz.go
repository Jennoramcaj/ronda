package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
)

// withTimeZone turns timestamp columns into timestamptz. The schema builder
// only writes timestamp without time zone on PostgreSQL. Table and column
// names are constants of the migrations, never input.
func withTimeZone(ctx context.Context, table string, columns ...string) error {
	for _, c := range columns {
		sql := fmt.Sprintf(`alter table %q alter column %q type timestamptz using %q at time zone 'UTC'`, table, c, c)
		if _, err := db.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}
