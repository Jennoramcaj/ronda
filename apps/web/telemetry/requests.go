package telemetry

import (
	"context"
	"maps"
	"slices"
	"time"

	"go.laravel.com/db"
)

// A request is a transaction with op http.server; a route is its method and
// name (sentry-laravel names a transaction after the route's path only).
const isRequest = `op = 'http.server'`

// Kind is the family of transactions a requests view shows: HTTP requests,
// whose errors are 5xx responses, or console commands, run by hand or by the
// scheduler, whose errors are their failed runs. A command is a "route"
// without a method.
type Kind struct {
	Name     string
	where    string // the transactions, in transaction_stats
	segments string // their spans, in span_stats
	errors   string // the weighted errors
	order    string // of the transactions listed on a route's page
}

var (
	Requests = Kind{"requests", isRequest, `segment_op = 'http.server'`, requestErrors, "duration_ms desc"}
	Commands = Kind{"commands", `op in ('console.command', 'console.command.scheduled')`,
		`segment_op in ('console.command', 'console.command.scheduled')`, `sum(errors * weighted_count / count)`, "ts desc"}
)

// RequestsOverview is the requests (or commands) of a project over a range,
// or of one of its users when user is set.
func RequestsOverview(ctx context.Context, k Kind, projectID int64, environment, user string, r Range) (Stats, error) {
	return r.statsOf(ctx, r.requests(projectID, user), projectID, environment, k.errors, k.where)
}

// RequestsSeries charts the requests of a project, or of one route when route is set.
func RequestsSeries(ctx context.Context, k Kind, projectID int64, environment, user string, r Range, route *Route) ([]StatPoint, error) {
	src := r.requests(projectID, user)
	if route == nil {
		return r.seriesOf(ctx, src, projectID, environment, k.errors, true, k.where)
	}
	return r.seriesOf(ctx, src, projectID, environment, k.errors, true,
		k.where+` and coalesce(http_method, '') = ? and name = ?`, route.Method, route.Name)
}

// Route is a route of the requests views.
type Route struct {
	Method string `json:"method"`
	Name   string `json:"name"`
}

// SegmentName is the route as span aggregates and query_repeats name it
// (event.Transaction.SegmentName): "GET /users/{id}".
func (r Route) SegmentName() string {
	if r.Method == "" {
		return r.Name
	}
	return r.Method + " " + r.Name
}

// RouteRow is a route with its measures over a range. StatusOK counts the
// responses that are neither 4xx nor 5xx (1xx, 2xx, 3xx, no status).
type RouteRow struct {
	Route
	Stats
	ErrorRate float64 `json:"error_rate"`
	StatusOK  float64 `json:"status_ok" db:"status_ok"`
	Status4xx float64 `json:"status_4xx" db:"status_4xx"`
	Status5xx float64 `json:"status_5xx" db:"status_5xx"`
}

var routeSorts = map[string]string{
	"total_time": "total_time desc",
	"requests":   "count desc",
	"errors":     "error_rate desc",
	"4xx":        "status_4xx desc",
	"5xx":        "status_5xx desc",
	"ok":         "status_ok desc",
	"p50":        "p50 desc nulls last",
	"p95":        "p95 desc nulls last",
	"avg":        "avg desc nulls last",
	"path":       "name asc",
	"method":     "method asc",
}

// RouteSorts are the orders of the route list.
var RouteSorts = keys(routeSorts)

// Routes lists the routes of a project, or of one of its users, whose method
// and path contain query, slowest in total first, at most 100.
func Routes(ctx context.Context, k Kind, projectID int64, environment, user, query string, r Range, sort string) ([]RouteRow, error) {
	src := r.requests(projectID, user)
	filter, args := r.within("bucket", projectID, environment)
	where := k.where
	if query != "" {
		where += ` and coalesce(http_method, '') || ' ' || name ilike ?`
		args = append(args, "%"+escapeLike(query)+"%")
	}
	return db.Select[RouteRow](ctx, `
		select method, name, count, errors, total_time, total_time / nullif(count, 0) as avg,
			errors / nullif(count, 0) as error_rate, count - status_4xx - status_5xx as status_ok, status_4xx, status_5xx,
			`+percentiles+`
		from (
			select coalesce(http_method, '') as method, name, `+weightedCount+` as count, `+k.errors+` as errors,
				`+totalTime+` as total_time, sum(status_4xx) as status_4xx, sum(status_5xx) as status_5xx,
				rollup(durations) as sketch
			from `+src.totals+` where`+filter+` and `+where+`
			group by 1, 2
		) s
		order by `+orderBy(routeSorts, sort, "total_time")+`, name, method limit 100`, slices.Concat(src.args, args)...)
}

// RouteStats totals one route.
func RouteStats(ctx context.Context, k Kind, projectID int64, environment, user string, r Range, route Route) (Stats, error) {
	return r.statsOf(ctx, r.requests(projectID, user), projectID, environment, k.errors,
		k.where+` and coalesce(http_method, '') = ? and name = ?`, route.Method, route.Name)
}

// SlowTransaction is one of the transactions of a route, from the raw rows.
type SlowTransaction struct {
	TS          time.Time `json:"ts"`
	TraceID     string    `json:"trace_id"`
	DurationMS  float64   `json:"duration_ms"`
	HTTPStatus  *int64    `json:"http_status"`
	Status      string    `json:"status"`
	Environment string    `json:"environment"`
}

// RouteTransactions are 20 transactions of a route in the range: the
// slowest requests, the latest runs of a command.
func RouteTransactions(ctx context.Context, k Kind, projectID int64, environment, user string, r Range, route Route) ([]SlowTransaction, error) {
	filter, args := r.raw().within("ts", projectID, environment)
	if user != "" {
		filter += ` and "user"->>'id' = ?`
		args = append(args, user)
	}
	return db.Select[SlowTransaction](ctx, `
		select ts, trace_id::text as trace_id, duration_ms, http_status, coalesce(status, '') as status,
			coalesce(environment, '') as environment
		from transactions
		where`+filter+` and `+k.where+` and coalesce(http_method, '') = ? and name = ?
		order by `+k.order+` limit 20`, append(args, route.Method, route.Name)...)
}

func keys(m map[string]string) []string {
	return slices.Sorted(maps.Keys(m))
}

// RouteIssue is an issue with events in a route's transactions.
type RouteIssue struct {
	IssueID  int64     `json:"issue_id"`
	Title    string    `json:"title"`
	Level    string    `json:"level"`
	Events   int64     `json:"events"`
	LastSeen time.Time `json:"last_seen"`
}

// RouteIssues are the 20 issues with the most events in a route over the
// range, from events.transaction: the route's name, every method, since an
// event doesn't always carry one.
func RouteIssues(ctx context.Context, projectID int64, environment string, r Range, route Route) ([]RouteIssue, error) {
	filter, args := r.raw().within("ts", projectID, environment)
	return db.Select[RouteIssue](ctx, `
		select i.id as issue_id, i.title, i.level, e.events, e.last_seen
		from (
			select `+issueOfEvent+` as issue_id, count(*) as events, max(e.ts) as last_seen
			from events e`+eventIssue+`
			where`+prefixedFilter("e", filter)+` and e.transaction = ?
			group by 1
		) e
		join issues i on i.project_id = ? and i.id = e.issue_id
		order by e.events desc, i.id limit 20`, append(args, route.Name, projectID)...)
}

// TraceExists tells whether an organization's projects have a transaction
// of the trace around ts: the "View trace" link of an event.
func TraceExists(ctx context.Context, organizationID int64, traceID string, ts time.Time) (bool, error) {
	from, to := TraceWindow(&ts, ts)
	return db.SelectOne[bool](ctx, `
		select exists(select 1 from transactions
			where project_id in (select id from projects where organization_id = ? and deletion_requested_at is null)
			  and trace_id = ?::uuid and ts >= ? and ts < ?)`, organizationID, traceID, from, to)
}
