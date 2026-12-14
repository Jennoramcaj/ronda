package actions

import (
	"context"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
)

// spanGroupsPrunedKey holds, in the cache, when the span groups were last pruned.
const spanGroupsPrunedKey = "maintenance.span_groups.pruned_at"

// SpanGroupsEvery is how often unused span groups are pruned.
const SpanGroupsEvery = 7 * 24 * time.Hour

// PruneSpanGroupsWeekly prunes the span groups when the last pruning is
// older than SpanGroupsEvery. The tick that calls it runs hourly: a weekly
// tick would count from the worker's start and never run on a worker
// restarted more often than that.
func PruneSpanGroupsWeekly(ctx context.Context) error {
	now := date.Now(ctx)
	last, ok, err := cache.Get[int64](ctx, spanGroupsPrunedKey)
	if err != nil || (ok && now.Sub(time.Unix(last, 0)) < SpanGroupsEvery) {
		return err
	}
	if _, err := PruneSpanGroups(ctx, now); err != nil {
		return err
	}
	return cache.Put(ctx, spanGroupsPrunedKey, now.Unix(), 2*SpanGroupsEvery)
}

// pruneBatch is how many span groups one short transaction deletes.
const pruneBatch = 1000

// PruneSpanGroups deletes the span groups that no span of the retention uses
// any more (docs/architecture.md, "Debito tecnico"): span_stats_1h, real-time,
// covers the 13 months of the hourly aggregates and, above its watermark, the
// per-minute ones and the raw spans, so a group missing from it is in no
// aggregate and no span. A group created in the last day stays: ingest may be
// writing its first spans.
//
// The scan reads (7.8 s for 3 million hourly rows) and locks nothing; the
// deletes go in batches of pruneBatch, each its own short transaction, so
// ingest, which may insert a group being deleted, never waits long. A group
// pruned while a span of it arrives is written again by ingest with its next
// span. One worker scans at a time (advisory lock). It returns how many
// groups it deleted.
func PruneSpanGroups(ctx context.Context, now time.Time) (int64, error) {
	type key struct {
		ProjectID int64 `db:"project_id"`
		GroupHash int64 `db:"group_hash"`
	}
	cutoff := now.Add(-24 * time.Hour)
	unused, err := db.TransactionValue(ctx, func(ctx context.Context) ([]key, error) {
		locked, err := db.SelectOne[bool](ctx, `select pg_try_advisory_xact_lock(hashtext('ronda.prune_span_groups'))`)
		if err != nil || !locked {
			return nil, err
		}
		return db.Select[key](ctx, `
			select g.project_id, g.group_hash from span_groups g
			where g.first_seen < ?
			  and not exists (select 1 from (select distinct project_id, group_hash from aggregates.span_stats_1h) used
			                  where used.project_id = g.project_id and used.group_hash = g.group_hash)`, cutoff)
	})
	if err != nil {
		return 0, err
	}
	var deleted int64
	for i := 0; i < len(unused); i += pruneBatch {
		batch := unused[i:min(i+pruneBatch, len(unused))]
		projects, hashes := make([]int64, len(batch)), make([]int64, len(batch))
		for j, k := range batch {
			projects[j], hashes[j] = k.ProjectID, k.GroupHash
		}
		res, err := db.Exec(ctx, `
			delete from span_groups where first_seen < ?
			  and (project_id, group_hash) in (select * from unnest(?::bigint[], ?::bigint[]))`, cutoff, projects, hashes)
		if err != nil {
			return deleted, err
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	return deleted, nil
}
