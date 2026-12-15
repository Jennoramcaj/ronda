package telemetry

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
)

// SpanGroup is a group of spans (span_groups) with its measures over a range.
// GroupHash is a string: it is a 64-bit integer, past JavaScript's precision.
type SpanGroup struct {
	GroupHash   string  `json:"group_hash"`
	Op          string  `json:"op"`
	Description string  `json:"description"`
	Connection  *string `json:"connection"` // a query's database, when the SDK named it
	Stats
	Routes int64 `json:"routes"`
}

var spanSorts = map[string]string{
	"total_time": "total_time desc",
	"calls":      "count desc",
	"avg":        "avg desc",
}

// QuerySorts are the orders of the query list. Not p95: ordering by it would
// roll up the sketches of every group.
var QuerySorts = keys(spanSorts)

// spanGroups lists the groups of spans matching where, joined to their
// descriptions, in two steps: sums per group pick the limit rows in order,
// then only their sketches are rolled up, the costly part (about 10 µs a
// sketch). Routes are counted by grouping twice: count(distinct) would sort
// every row.
func (r Range) spanGroups(ctx context.Context, projectID int64, environment, where, sort string, limit int, args ...any) ([]SpanGroup, error) {
	filter, fargs := r.within("bucket", projectID, environment)
	from := r.totals("span_stats") + ` where` + filter + ` and ` + where
	scoped := append(fargs, args...)
	order := orderBy(spanSorts, sort, "total_time")
	return db.Select[SpanGroup](ctx, `
		with top as (
			select group_hash, op, sum(count) as count, sum(errors) as errors, sum(total_time) as total_time,
				sum(total_time) / nullif(sum(count), 0) as avg, count(*) as routes
			from (
				select group_hash, op, segment_name, `+weightedCount+` as count, `+spanErrors+` as errors,
					`+totalTime+` as total_time
				from `+from+`
				group by group_hash, op, segment_name
			) by_route
			group by group_hash, op
			order by `+order+`, group_hash limit ?
		)
		select t.group_hash::text as group_hash, t.op, g.description, g.connection, t.count, t.errors, t.total_time, t.avg, t.routes,
			`+percentiles+`
		from (
			select top.*, (select rollup(durations) from `+from+` and group_hash = top.group_hash and op = top.op) as sketch
			from top
		) t
		join span_groups g on g.project_id = ? and g.group_hash = t.group_hash
		order by `+order+`, t.group_hash`, slices.Concat(scoped, []any{limit}, scoped, []any{projectID})...)
}

// queriesWhere picks the query groups, of one connection when it isn't
// empty: the connection is part of a group (span_groups.connection).
func queriesWhere(projectID int64, connection string) (string, []any) {
	if connection == "" {
		return isQuery, nil
	}
	return isQuery + ` and group_hash in (select group_hash from span_groups where project_id = ? and connection = ?)`,
		[]any{projectID, connection}
}

// Queries lists the query groups of a project whose SQL contains query, at
// most 100, most called first unless sort says otherwise.
func Queries(ctx context.Context, projectID int64, environment, connection, query string, r Range, sort string) ([]SpanGroup, error) {
	where, args := queriesWhere(projectID, connection)
	if query != "" {
		where += ` and group_hash in (select group_hash from span_groups where project_id = ? and description ilike ?)`
		args = append(args, projectID, "%"+escapeLike(query)+"%")
	}
	if _, ok := spanSorts[sort]; !ok {
		sort = "calls"
	}
	return r.spanGroups(ctx, projectID, environment, where, sort, 100, args...)
}

// QueriesOverview totals the queries of a project over a range.
func QueriesOverview(ctx context.Context, projectID int64, environment, connection string, r Range) (Stats, error) {
	where, args := queriesWhere(projectID, connection)
	return r.statsOf(ctx, r.aggregate("span_stats"), projectID, environment, spanErrors, where, args...)
}

// QueriesSeries charts the queries of a project.
func QueriesSeries(ctx context.Context, projectID int64, environment, connection string, r Range) ([]StatPoint, error) {
	where, args := queriesWhere(projectID, connection)
	return r.seriesOf(ctx, r.aggregate("span_stats"), projectID, environment, spanErrors, false, where, args...)
}

// QueryConnections are the connections of a project's query groups, for the filter.
func QueryConnections(ctx context.Context, projectID int64) ([]string, error) {
	return db.Select[string](ctx, `
		select distinct connection from span_groups
		where project_id = ? and connection is not null order by 1 limit 50`, projectID)
}

// RouteSpans are the queries, outgoing requests and cache operations of a
// route's requests, the 20 slowest in total of each.
type RouteSpans struct {
	Queries      []SpanGroup `json:"queries"`
	OutgoingHTTP []SpanGroup `json:"outgoing_http"`
	Cache        []SpanGroup `json:"cache"`
}

func RouteSpanGroups(ctx context.Context, k Kind, projectID int64, environment string, r Range, route Route) (RouteSpans, error) {
	out := RouteSpans{Queries: []SpanGroup{}, OutgoingHTTP: []SpanGroup{}, Cache: []SpanGroup{}}
	groups, err := r.spanGroups(ctx, projectID, environment,
		k.segments+` and segment_name = ? and (`+isQuery+` or op = 'http.client' or op like 'cache.%')`,
		"total_time", 1000, route.SegmentName())
	if err != nil {
		return out, err
	}
	for _, g := range groups {
		list := &out.Cache
		switch {
		case g.Op == "http.client":
			list = &out.OutgoingHTTP
		case strings.HasPrefix(g.Op, "db"):
			list = &out.Queries
		}
		if len(*list) < 20 {
			*list = append(*list, g)
		}
	}
	return out, nil
}

// QueryGroup is a query group of the project, or db.IsNotFound: another
// project's group is not found, like a missing one.
func QueryGroup(ctx context.Context, projectID, groupHash int64) (SpanGroup, error) {
	return db.SelectOne[SpanGroup](ctx, `
		select group_hash::text as group_hash, op, description, connection from span_groups
		where project_id = ? and group_hash = ? and `+isQuery, projectID, groupHash)
}

// GroupStats totals one span group.
func GroupStats(ctx context.Context, projectID int64, environment string, r Range, groupHash int64) (Stats, error) {
	return r.statsOf(ctx, r.aggregate("span_stats"), projectID, environment, spanErrors, `group_hash = ?`, groupHash)
}

// GroupSeries charts one span group.
func GroupSeries(ctx context.Context, projectID int64, environment string, r Range, groupHash int64) ([]StatPoint, error) {
	return r.seriesOf(ctx, r.aggregate("span_stats"), projectID, environment, spanErrors, false, `group_hash = ?`, groupHash)
}

// GroupRoute is a route (or job, command) that runs a span group.
type GroupRoute struct {
	SegmentOp   string `json:"segment_op"`
	SegmentName string `json:"segment_name"`
	Stats
}

// GroupRoutes are the transactions that run a span group, slowest in total first, at most 50.
func GroupRoutes(ctx context.Context, projectID int64, environment string, r Range, groupHash int64) ([]GroupRoute, error) {
	filter, args := r.within("bucket", projectID, environment)
	return db.Select[GroupRoute](ctx, `
		select segment_op, segment_name, count, errors, total_time, total_time / nullif(count, 0) as avg, `+percentiles+`
		from (
			select coalesce(segment_op, '') as segment_op, coalesce(segment_name, '') as segment_name,
				`+weightedCount+` as count, `+spanErrors+` as errors, `+totalTime+` as total_time, rollup(durations) as sketch
			from `+r.totals("span_stats")+` where`+filter+` and group_hash = ?
			group by 1, 2
		) s
		order by total_time desc, segment_name limit 50`, append(args, groupHash)...)
}

// SlowSpan is one of the slowest runs of a span group, from the raw spans.
type SlowSpan struct {
	TS          time.Time `json:"ts"`
	TraceID     string    `json:"trace_id"`
	DurationMS  float64   `json:"duration_ms"`
	SegmentName string    `json:"segment_name"`
	Environment string    `json:"environment"`
}

// SlowestSpans are the 20 slowest runs of a span group in the range (spans
// are kept 7 days).
func SlowestSpans(ctx context.Context, projectID int64, environment string, r Range, groupHash int64) ([]SlowSpan, error) {
	filter, args := r.within("ts", projectID, environment)
	return db.Select[SlowSpan](ctx, `
		select ts, trace_id::text as trace_id, duration_ms, coalesce(segment_name, '') as segment_name,
			coalesce(environment, '') as environment
		from spans where`+filter+` and group_hash = ?
		order by duration_ms desc limit 20`, append(args, groupHash)...)
}

// Host is a host of the outgoing requests, with its endpoints: the groups of
// http.client spans, whose normalized description is "METHOD url".
type Host struct {
	Host string `json:"host"`
	Stats
	ErrorRate float64     `json:"error_rate"`
	Endpoints []SpanGroup `json:"endpoints"`
}

// OutgoingHosts lists the hosts a project calls, slowest in total first, at
// most 50, each with its 25 slowest endpoints. An error is a 5xx response or,
// without a status code, a status other than ok.
func OutgoingHosts(ctx context.Context, projectID int64, environment string, r Range) ([]Host, error) {
	filter, args := r.within("bucket", projectID, environment)
	rows, err := db.Select[struct {
		Host string
		SpanGroup
	}](ctx, `
		select host, coalesce(group_hash::text, '') as group_hash, coalesce(description, '') as description, 'http.client' as op,
			count, errors, total_time, total_time / nullif(count, 0) as avg, `+percentiles+`
		from (
			select coalesce(substring(g.description from '://([^/?#]+)'), '') as host, s.group_hash, g.description,
				sum(s.count) as count, sum(s.errors) as errors, sum(s.total_time) as total_time, rollup(s.sketch) as sketch
			from (
				select group_hash, `+weightedCount+` as count, `+spanErrors+` as errors, `+totalTime+` as total_time,
					rollup(durations) as sketch
				from `+r.totals("span_stats")+` where`+filter+` and op = 'http.client'
				group by group_hash
			) s
			join span_groups g on g.project_id = ? and g.group_hash = s.group_hash
			group by grouping sets ((1), (1, s.group_hash, g.description))
		) x
		order by host, group_hash nulls first`, append(args, projectID)...)
	if err != nil {
		return nil, err
	}

	var hosts []Host
	for _, row := range rows {
		if row.GroupHash == "" {
			hosts = append(hosts, Host{Host: row.Host, Stats: row.Stats, ErrorRate: rate(row.Errors, row.Count), Endpoints: []SpanGroup{}})
			continue
		}
		if h := &hosts[len(hosts)-1]; h.Host == row.Host {
			h.Endpoints = append(h.Endpoints, row.SpanGroup)
		}
	}
	sortByTotalTime(hosts, func(h Host) float64 { return h.TotalTime })
	hosts = hosts[:min(len(hosts), 50)]
	for i := range hosts {
		sortByTotalTime(hosts[i].Endpoints, func(g SpanGroup) float64 { return g.TotalTime })
		hosts[i].Endpoints = hosts[i].Endpoints[:min(len(hosts[i].Endpoints), 25)]
	}
	return hosts, nil
}

// CacheKey is a normalized cache key with the operations on it.
type CacheKey struct {
	Key       string   `json:"key"`
	Reads     float64  `json:"reads"`
	Writes    float64  `json:"writes"`
	Deletes   float64  `json:"deletes"`
	Hits      float64  `json:"hits"`
	Lookups   float64  `json:"lookups"`
	HitRate   *float64 `json:"hit_rate"`
	TotalTime float64  `json:"total_time"`
}

var cacheSorts = map[string]string{
	"hit_rate":   "hit_rate asc nulls last, reads desc",
	"reads":      "reads desc",
	"writes":     "writes desc",
	"total_time": "total_time desc",
}

// CacheSorts are the orders of the cache key list.
var CacheSorts = keys(cacheSorts)

// CacheKeys lists the cache keys of a project, every operation on a key
// together, the lowest hit rate first, at most 100; the first row, with an
// empty key, is the whole project. Reads are cache.get, writes cache.put,
// deletes cache.remove and cache.flush; the hit rate is hits over lookups,
// of the sampled spans.
func CacheKeys(ctx context.Context, projectID int64, environment string, r Range, sort string) (CacheKey, []CacheKey, error) {
	filter, args := r.within("bucket", projectID, environment)
	rows, err := db.Select[CacheKey](ctx, `
		select key, reads, writes, deletes, hits, lookups, hits / nullif(lookups, 0) as hit_rate, total_time
		from (
			select coalesce(g.description, '') as key,
				coalesce(sum(s.count) filter (where s.op = 'cache.get'), 0) as reads,
				coalesce(sum(s.count) filter (where s.op = 'cache.put'), 0) as writes,
				coalesce(sum(s.count) filter (where s.op in ('cache.remove', 'cache.flush')), 0) as deletes,
				coalesce(sum(s.hits), 0) as hits, coalesce(sum(s.lookups), 0) as lookups, coalesce(sum(s.total_time), 0) as total_time,
				grouping(g.description) as whole
			from (
				select group_hash, op, `+weightedCount+` as count, `+totalTime+` as total_time,
					sum(cache_hits)::float8 as hits, sum(cache_lookups)::float8 as lookups
				from `+r.totals("span_stats")+` where`+filter+` and op like 'cache.%'
				group by group_hash, op
			) s
			join span_groups g on g.project_id = ? and g.group_hash = s.group_hash
			group by grouping sets ((), (g.description))
		) x
		order by whole desc, `+orderBy(cacheSorts, sort, "hit_rate")+`, key limit 101`, append(args, projectID)...)
	if err != nil || len(rows) == 0 {
		return CacheKey{}, []CacheKey{}, err
	}
	return rows[0], rows[1:], nil
}

// RepeatRow is a query repeated in a route's transactions at least the
// project's N+1 threshold: an N+1.
type RepeatRow struct {
	SegmentOp   string    `json:"segment_op"`
	SegmentName string    `json:"segment_name"`
	GroupHash   string    `json:"group_hash"`
	Description string    `json:"description"`
	Occurrences float64   `json:"occurrences"`
	AvgRepeats  float64   `json:"avg_repeats"`
	MaxRepeats  int64     `json:"max_repeats"`
	TotalTime   float64   `json:"total_time"`
	LastSeen    time.Time `json:"last_seen"`
	TraceID     string    `json:"trace_id"`
	TraceTS     time.Time `json:"trace_ts"`
}

var repeatSorts = map[string]string{
	"occurrences": "occurrences desc",
	"total_time":  "total_time desc",
	"max_repeats": "max_repeats desc",
	"last_seen":   "last_seen desc",
}

// RepeatSorts are the orders of the N+1 list.
var RepeatSorts = keys(repeatSorts)

// Repeats lists the N+1 of a project, (route, query) pairs from query_repeats
// with at least threshold repeats, weighted by sample rate, at most 100; with
// groupHash set, only that query's. The example trace is the occurrence with
// the most repeats.
func Repeats(ctx context.Context, projectID int64, environment string, r Range, threshold int64, groupHash *int64, sort string) ([]RepeatRow, error) {
	filter, args := r.within("ts", projectID, environment)
	args = append(args, threshold)
	where := ""
	if groupHash != nil {
		where = ` and group_hash = ?`
		args = append(args, *groupHash)
	}
	example, eargs := r.within("ts", projectID, environment)
	args = append(append(append(args, projectID), eargs...), threshold)
	return db.Select[RepeatRow](ctx, `
		select q.segment_op, q.segment_name, q.group_hash::text as group_hash, g.description, q.occurrences,
			q.avg_repeats, q.max_repeats, q.total_time, q.last_seen, e.trace_id, e.trace_ts
		from (
			select segment_op, segment_name, group_hash, sum(1 / sample_rate) as occurrences,
				sum(repeats / sample_rate) / sum(1 / sample_rate) as avg_repeats, max(repeats) as max_repeats,
				sum(total_duration_ms / sample_rate) as total_time, max(ts) as last_seen
			from query_repeats where`+filter+` and repeats >= ?`+where+`
			group by segment_op, segment_name, group_hash
			order by `+orderBy(repeatSorts, sort, "occurrences")+`, segment_name, group_hash limit 100
		) q
		join span_groups g on g.project_id = ? and g.group_hash = q.group_hash
		cross join lateral (
			select e.trace_id::text as trace_id, e.ts as trace_ts from query_repeats e
			where`+example+` and e.group_hash = q.group_hash and e.segment_name = q.segment_name and e.repeats >= ?
			order by e.repeats desc, e.ts desc limit 1
		) e
		order by `+orderBy(repeatSorts, sort, "occurrences")+`, q.segment_name, q.group_hash`, args...)
}

func rate(part, whole float64) float64 {
	if whole == 0 {
		return 0
	}
	return part / whole
}

func sortByTotalTime[T any](s []T, total func(T) float64) {
	slices.SortStableFunc(s, func(a, b T) int { return cmp.Compare(total(b), total(a)) })
}
