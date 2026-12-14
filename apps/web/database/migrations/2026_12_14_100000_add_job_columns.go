package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addJobColumns stores what a queue.process transaction says of its job
// (docs/architecture.md, "Job, monitor e log"): one transaction is one
// attempt, and the attempts of a job share its message_id. Other
// transactions leave them null. ronda_ingest already inserts every column.
func addJobColumns(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		alter table transactions add column message_id text;
		alter table transactions add column retry_count integer;
		alter table transactions add column queue text;
		alter table transactions add column queue_latency_ms double precision;
		create index transactions_project_id_message_id_index on transactions (project_id, message_id) where message_id is not null;
	`)
	return err
}
