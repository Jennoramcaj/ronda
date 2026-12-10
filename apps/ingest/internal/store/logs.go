package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

var logColumns = []string{"id", "ts", "project_id", "environment", "release", "level", "body", "template", "trace_id", "span_id", "attributes"}

// writeLogs stores logs through a staging table: a resent envelope repeats
// the ids, made from each log's content, and the unique key skips them.
func writeLogs(ctx context.Context, tx pgx.Tx, items []Items, res *Result) error {
	var src [][]any
	for _, it := range items {
		for _, l := range it.Logs {
			var span any
			if l.SpanID != 0 {
				span = int64(l.SpanID)
			}
			attrs, err := json.Marshal(l.Attributes)
			if err != nil {
				return err
			}
			src = append(src, []any{l.ID, l.Timestamp, it.ProjectID, nullable(l.Environment), nullable(l.Release), l.Level, l.Body,
				nullable(l.Template), nullableID(l.TraceID), span, json.RawMessage(attrs)})
		}
	}
	if len(src) == 0 {
		return nil
	}

	_, err := tx.Exec(ctx, `
		create temp table log_staging (
			id uuid, ts timestamptz, project_id bigint, environment text, release text, level text, body text,
			template text, trace_id uuid, span_id bigint, attributes jsonb
		) on commit drop`)
	if err != nil {
		return err
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"log_staging"}, logColumns, pgx.CopyFromRows(src)); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		insert into logs (`+columnList(logColumns)+`)
		select `+columnList(logColumns)+` from log_staging
		on conflict (project_id, id, ts) do nothing`)
	res.Logs = tag.RowsAffected()
	return err
}
