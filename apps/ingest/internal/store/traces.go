package store

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// GroupLimitDescription is the description of group 0, where the spans of new
// groups go once a project is at its span group limit.
const GroupLimitDescription = "(group limit reached)"

// GroupLimitReason counts those spans in client_outcomes.
const GroupLimitReason = "span_group_limit"

var transactionColumns = []string{"ts", "received_at", "project_id", "environment", "release", "trace_id", "segment_id",
	"name", "source", "op", "status", "http_method", "http_status", "duration_ms", "sample_rate", "spans_dropped", "user", "payload",
	"message_id", "retry_count", "queue", "queue_latency_ms"}

var repeatColumns = []string{"ts", "project_id", "environment", "segment_op", "segment_name", "trace_id", "segment_id",
	"group_hash", "repeats", "total_duration_ms", "sample_rate"}

var spanColumns = []string{"ts", "project_id", "environment", "trace_id", "segment_id", "span_id", "parent_span_id", "op",
	"group_hash", "segment_name", "segment_op", "status", "duration_ms", "sample_rate", "http_status", "cache_hit"}

// writeTraces stores transactions and spans through staging tables, like
// events. Duplicates (a resent envelope) are skipped by the unique keys:
// (trace_id, segment_id, ts) for a transaction, (segment_id, span_id, ts)
// for a span, so the spans of a resent transaction are skipped one by one
// and a span v2 sent again without its segment is too. A new span group
// stores its normalized description once. For a project at its span group
// limit, spans of groups not stored yet go to group 0 and are counted in
// client_outcomes, and their query repeats are dropped. Query repeats are
// keyed by (segment_id, group_hash, ts), so a resent transaction adds none.
func writeTraces(ctx context.Context, tx pgx.Tx, traces []Items, res *Result) error {
	if !slices.ContainsFunc(traces, func(t Items) bool { return len(t.Transactions)+len(t.Spans) > 0 }) {
		return nil // a batch of check-ins and logs only
	}
	_, err := tx.Exec(ctx, `
		create temp table transaction_staging (
			ts timestamptz, received_at timestamptz, project_id bigint, environment text, release text, trace_id uuid,
			segment_id bigint, name text, source text, op text, status text, http_method text, http_status smallint,
			duration_ms double precision, sample_rate double precision, spans_dropped integer, "user" jsonb, payload jsonb,
			message_id text, retry_count integer, queue text, queue_latency_ms double precision
		) on commit drop;
		create temp table span_staging (
			ts timestamptz, project_id bigint, environment text, trace_id uuid, segment_id bigint, span_id bigint,
			parent_span_id bigint, op text, group_hash bigint, segment_name text, segment_op text, status text,
			duration_ms double precision, sample_rate double precision, http_status smallint, cache_hit boolean,
			description text, connection text
		) on commit drop;
		create temp table repeat_staging (
			ts timestamptz, project_id bigint, environment text, segment_op text, segment_name text, trace_id uuid,
			segment_id bigint, group_hash bigint, repeats integer, total_duration_ms double precision,
			sample_rate double precision
		) on commit drop`)
	if err != nil {
		return err
	}

	var txRows, spanRows, repeatRows [][]any
	limited := map[int64]time.Time{} // project at its group limit -> when its spans arrived
	for _, t := range traces {
		if t.GroupLimited {
			limited[t.ProjectID] = t.ReceivedAt
		}
		for _, x := range t.Transactions {
			var messageID, retry, queue, latency any
			if j := x.Job; j != nil {
				messageID, queue = nullable(j.MessageID), nullable(j.Queue)
				if j.RetryCount != nil {
					retry = *j.RetryCount
				}
				if j.LatencyMS != nil {
					latency = *j.LatencyMS
				}
			}
			txRows = append(txRows, []any{x.Start, t.ReceivedAt, t.ProjectID, nullable(x.Environment), nullable(x.Release),
				x.TraceID, int64(x.SegmentID), x.Name, nullable(x.Source), x.Op, nullable(x.Status), nullable(x.HTTPMethod),
				nullableInt(x.HTTPStatus), x.DurationMS, x.SampleRate, x.SpansDropped, nullableJSON(x.User), json.RawMessage(x.Payload),
				messageID, retry, queue, latency})
			for _, r := range x.Repeats {
				repeatRows = append(repeatRows, []any{x.Start, t.ProjectID, nullable(x.Environment), x.Op, x.SegmentName(), x.TraceID,
					int64(x.SegmentID), r.GroupHash, r.Count, r.TotalDurationMS, x.SampleRate})
			}
		}
		for _, s := range t.Spans {
			var parent any
			if s.ParentSpanID != 0 {
				parent = int64(s.ParentSpanID)
			}
			spanRows = append(spanRows, []any{s.Start, t.ProjectID, nullable(s.Environment), s.TraceID, int64(s.SegmentID),
				int64(s.SpanID), parent, s.Op, s.GroupHash, nullable(s.SegmentName), nullable(s.SegmentOp), nullable(s.Status),
				s.DurationMS, s.SampleRate, nullableInt(s.HTTPStatus), s.CacheHit, s.Description, nullable(s.Connection)})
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

	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"span_staging"}, append(spanColumns, "description", "connection"), pgx.CopyFromRows(spanRows)); err != nil {
		return err
	}
	if len(limited) > 0 {
		if err := limitGroups(ctx, tx, limited, res); err != nil {
			return err
		}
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
		insert into span_groups (project_id, group_hash, op, description, connection, first_seen)
		select distinct on (project_id, group_hash) project_id, group_hash, op, description, connection, ts
		from span_staging
		order by project_id, group_hash, ts
		on conflict (project_id, group_hash) do nothing`)
	if err != nil || len(repeatRows) == 0 {
		return err
	}

	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"repeat_staging"}, repeatColumns, pgx.CopyFromRows(repeatRows)); err != nil {
		return err
	}
	// After span_groups: a repeat whose group never made it there was over the limit.
	tag, err = tx.Exec(ctx, `
		insert into query_repeats (`+columnList(repeatColumns)+`)
		select `+columnList(repeatColumns)+` from repeat_staging r
		where exists (select 1 from span_groups g where g.project_id = r.project_id and g.group_hash = r.group_hash)
		on conflict (project_id, segment_id, group_hash, ts) do nothing`)
	if err != nil {
		return err
	}
	res.Repeats = tag.RowsAffected()
	return nil
}

// limitGroups moves the spans of new groups of projects at their limit to
// group 0 and counts them, per project, at the minute they arrived.
func limitGroups(ctx context.Context, tx pgx.Tx, limited map[int64]time.Time, res *Result) error {
	ids := make([]int64, 0, len(limited))
	for id := range limited {
		ids = append(ids, id)
	}
	rows, err := tx.Query(ctx, `
		with moved as (
			update span_staging s set group_hash = 0, description = $2, connection = null
			where s.project_id = any($1) and s.group_hash <> 0
			  and not exists (select 1 from span_groups g where g.project_id = s.project_id and g.group_hash = s.group_hash)
			returning s.project_id
		)
		select project_id, count(*) from moved group by project_id`, ids, GroupLimitDescription)
	if err != nil {
		return err
	}
	outcomes := map[OutcomeKey]int64{}
	for rows.Next() {
		var id, n int64
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		outcomes[OutcomeKey{Bucket: limited[id].Truncate(time.Minute), ProjectID: id, Source: SourceServer, Category: "span", Reason: GroupLimitReason}] = n
		res.GroupLimited += n
	}
	if err := rows.Err(); err != nil || len(outcomes) == 0 {
		return err
	}
	return writeOutcomes(ctx, tx, outcomes)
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
