package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addEventTransaction stores the transaction an event happened in, extracted
// by ingest (docs/architecture.md, "Trace e correzioni"), so the page of a
// route lists the issues of its events. Existing events stay without one.
func addEventTransaction(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table events add column transaction text;
		create index events_project_id_transaction_ts_index on events (project_id, transaction, ts desc) where transaction is not null;
	`)
	return err
}
