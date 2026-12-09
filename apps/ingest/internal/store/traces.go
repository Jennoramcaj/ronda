package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

var transactionColumns = []string{"ts", "received_at", "project_id", "environment", "release", "trace_id", "segment_id",
	"name", "source", "op", "status", "http_method", "http_status", "duration_ms", "sample_rate", "spans_dropped", "user", "payload"}

var spanColumns = []string{"ts", "project_id", "environment", "trace_id", "segment_id", "span_id", "parent_span_id", "op",
	"group_hash", "segment_name", "segment_op", "status", "duration_ms", "sample_rate", "http_status", "cache_hit"}

// writeTraces stores transactions and spans through staging tables, like
// events. Duplicates (a resent envelope) are skipped by the unique keys:
// (trace_id, segment_id, ts) for a transaction, (segment_id, span_id, ts)
// for a span, so the spans of a resent transaction are skipped one by one
// and a span v2 sent again without its segment is too. A new span group
// stores its normalized description once.
func writeTraces(ctx context.Context, tx pgx.Tx, traces []Trace, res *Result) error {
	_, err := tx.Exec(ctx, `
		create temp table transaction_staging (
			ts timestamptz, received_at timestamptz, project_id bigint, environment text, release text, trace_id uuid,
			segment_id bigint, name text, source text, op text, status text, http_method text, http_status smallint,
			duration_ms double precision, sample_rate double precision, spans_dropped integer, "user" jsonb, payload jsonb
		) on commit drop;
		create temp table span_staging (
			ts timestamptz, project_id bigint, environment text, trace_id uuid, segment_id bigint, span_id bigint,
			parent_span_id bigint, op text, group_hash bigint, segment_name text, segment_op text, status text,
			duration_ms double precision, sample_rate double precision, http_status smallint, cache_hit boolean,
			description text
		) on commit drop`)
	if err != nil {
		return err
	}

	var txRows, spanRows [][]any
	for _, t := range traces {
		for _, x := range t.Transactions {
			txRows = append(txRows, []any{x.Start, t.ReceivedAt, t.ProjectID, nullable(x.Environment), nullable(x.Release),
				x.TraceID, int64(x.SegmentID), x.Name, nullable(x.Source), x.Op, nullable(x.Status), nullable(x.HTTPMethod),
				nullableInt(x.HTTPStatus), x.DurationMS, x.SampleRate, x.SpansDropped, nullableJSON(x.User), json.RawMessage(x.Payload)})
		}
		for _, s := range t.Spans {
			var parent any
			if s.ParentSpanID != 0 {
				parent = int64(s.ParentSpanID)
			}
			spanRows = append(spanRows, []any{s.Start, t.ProjectID, nullable(s.Environment), s.TraceID, int64(s.SegmentID),
				int64(s.SpanID), parent, s.Op, s.GroupHash, nullable(s.SegmentName), nullable(s.SegmentOp), nullable(s.Status),
				s.DurationMS, s.SampleRate, nullableInt(s.HTTPStatus), s.CacheHit, s.Description})
		}
	}

	if len(txRows) > 0 {
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"transaction_staging"}, transactionColumns, pgx.CopyFromRows(txRows)); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			insert into transactions (`+columnList(transactionColumns)+`)
			select `+columnList(transactionColumns)+` from transaction_staging
			on conflict (project_id, trace_id, segment_id, ts) do nothing`)
		if err != nil {
			return err
		}
		res.Transactions = tag.RowsAffected()
	}
	if len(spanRows) == 0 {
		return nil
	}

	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"span_staging"}, append(spanColumns, "description"), pgx.CopyFromRows(spanRows)); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		insert into spans (`+columnList(spanColumns)+`)
		select `+columnList(spanColumns)+` from span_staging
		on conflict (project_id, segment_id, span_id, ts) do nothing`)
	if err != nil {
		return err
	}
	res.Spans = tag.RowsAffected()

	// Ordered by key, so concurrent batches take the row locks in the same order.
	_, err = tx.Exec(ctx, `
		insert into span_groups (project_id, group_hash, op, description, first_seen)
		select distinct on (project_id, group_hash) project_id, group_hash, op, description, ts
		from span_staging
		order by project_id, group_hash, ts
		on conflict (project_id, group_hash) do nothing`)
	return err
}

// columnList quotes column names, all constants of this package.
func columnList(columns []string) string {
	out := ""
	for i, c := range columns {
		if i > 0 {
			out += ", "
		}
		out += `"` + c + `"`
	}
	return out
}
