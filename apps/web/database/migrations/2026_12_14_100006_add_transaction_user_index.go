package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addTransactionUserIndex serves the user filter of the requests views and
// the users view: partial, so only the transactions of signed-in users
// (sentry-laravel sends the user with send_default_pii) are in it.
func addTransactionUserIndex(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		create index transactions_project_id_user_id_ts_index on transactions (project_id, ("user"->>'id'), ts desc)
		where "user"->>'id' is not null`)
	return err
}
