package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"ronda/telemetry/event"
)

// SessionRow is an update of a session, or a group of a `sessions` item,
// ready to be written: Key is a hash of the item and the group, the same
// when the item is resent; DIDHash the did hashed with the project, "" without one.
type SessionRow struct {
	TS      time.Time
	Key     [16]byte
	DIDHash string
	*event.Session
}

var sessionColumns = []string{"ts", "project_id", "key", "environment", "release", "sid", "did_hash", "aggregate",
	"started", "exited", "crashed", "abnormal", "unhandled", "errored_count", "errored"}

// writeSessions stores the session rows of a batch; a resent item adds none.
func writeSessions(ctx context.Context, tx pgx.Tx, items []Items, res *Result) error {
	var src [][]any
	for _, it := range items {
		for _, s := range it.Sessions {
			var did any
			if s.DIDHash != "" {
				did = s.DIDHash
			}
			src = append(src, []any{s.TS, it.ProjectID, s.Key, nullable(s.Environment), s.Release, nullableID(s.SID), did, s.Aggregate,
				s.Started, s.Exited, s.Crashed, s.Abnormal, s.Unhandled, s.ErroredCount, s.Errored})
		}
	}
	if len(src) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `
		create temp table session_staging (
			ts timestamptz, project_id bigint, key uuid, environment text, release text, sid uuid, did_hash text,
			aggregate boolean, started integer, exited integer, crashed integer, abnormal integer, unhandled integer,
			errored_count integer, errored boolean
		) on commit drop`)
	if err != nil {
		return err
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"session_staging"}, sessionColumns, pgx.CopyFromRows(src)); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		insert into session_updates (`+columnList(sessionColumns)+`)
		select `+columnList(sessionColumns)+` from session_staging
		on conflict (project_id, key, ts) do nothing`)
	if err != nil {
		return err
	}
	res.Sessions = tag.RowsAffected()
	return nil
}
