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

// RequestsOverview is the requests of a project over a range.
func RequestsOverview(ctx context.Context, projectID int64, environment string, r Range) (Stats, error) {
	return r.statsOf(ctx, "transaction_stats", projectID, environment, requestErrors, isRequest)
}

// RequestsSeries charts the requests of a project, or of one route when name is set.
func RequestsSeries(ctx context.Context, projectID int64, environment string, r Range, route *Route) ([]StatPoint, error) {
	if route == nil {
		return r.seriesOf(ctx, "transaction_stats", projectID, environment, requestErrors, true, isRequest)
	}
	return r.seriesOf(ctx, "transaction_stats", projectID, environment, requestErrors, true,
		isRequest+` and coalesce(http_method, '') = ? and name = ?`, route.Method, route.Name)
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

// RouteRow is a route with its measures over a range.
type RouteRow struct {
	Route
	Stats
	ErrorRate float64 `json:"error_rate"`
}

var routeSorts = map[string]string{
	"total_time": "total_time desc",
	"requests":   "count desc",
	"errors":     "error_rate desc",
	"p95":        "p95 desc",
	"avg":        "avg desc",
}

// RouteSorts are the orders of the route list.
var RouteSorts = keys(routeSorts)

// Routes lists the routes of a project, slowest in total first, at most 100.
func Routes(ctx context.Context, projectID int64, environment string, r Range, sort string) ([]RouteRow, error) {
	filter, args := r.within("bucket", projectID, environment)
	return db.Select[RouteRow](ctx, `
		select method, name, count, errors, total_time, total_time / nullif(count, 0) as avg,
			errors / nullif(count, 0) as error_rate, `+percentiles+`
		from (
			select coalesce(http_method, '') as method, name, `+weightedCount+` as count, `+requestErrors+` as errors,
				`+totalTime+` as total_time, rollup(durations) as sketch
			from `+r.totals("transaction_stats")+` where`+filter+` and `+isRequest+`
			group by 1, 2
		) s
		order by `+orderBy(routeSorts, sort, "total_time")+`, name, method limit 100`, args...)
}

// RouteStats totals one route.
func RouteStats(ctx context.Context, projectID int64, environment string, r Range, route Route) (Stats, error) {
	return r.statsOf(ctx, "transaction_stats", projectID, environment, requestErrors,
		isRequest+` and coalesce(http_method, '') = ? and name = ?`, route.Method, route.Name)
}

// SlowTransaction is one of the slowest transactions of a route, from the raw rows.
type SlowTransaction struct {
	TS          time.Time `json:"ts"`
	TraceID     string    `json:"trace_id"`
	DurationMS  float64   `json:"duration_ms"`
	HTTPStatus  *int64    `json:"http_status"`
	Environment string    `json:"environment"`
}

// SlowestTransactions are the 20 slowest requests of a route in the range.
func SlowestTransactions(ctx context.Context, projectID int64, environment string, r Range, route Route) ([]SlowTransaction, error) {
	filter, args := r.within("ts", projectID, environment)
	return db.Select[SlowTransaction](ctx, `
		select ts, trace_id::text as trace_id, duration_ms, http_status, coalesce(environment, '') as environment
		from transactions
		where`+filter+` and `+isRequest+` and coalesce(http_method, '') = ? and name = ?
		order by duration_ms desc limit 20`, append(args, route.Method, route.Name)...)
}

func keys(m map[string]string) []string {
	return slices.Sorted(maps.Keys(m))
}

// TraceTransaction is a transaction of a trace.
type TraceTransaction struct {
	TS          time.Time `json:"ts"`
	Name        string    `json:"name"`
	Op          string    `json:"op"`
	HTTPMethod  string    `json:"http_method"`
	HTTPStatus  *int64    `json:"http_status"`
	Status      string    `json:"status"`
	DurationMS  float64   `json:"duration_ms"`
	Environment string    `json:"environment"`
}

// TraceTransactions are the transactions of a trace in the project, at most 100.
func TraceTransactions(ctx context.Context, projectID int64, traceID string) ([]TraceTransaction, error) {
	return db.Select[TraceTransaction](ctx, `
		select ts, name, op, coalesce(http_method, '') as http_method, http_status, coalesce(status, '') as status,
			duration_ms, coalesce(environment, '') as environment
		from transactions where project_id = ? and trace_id = ?::uuid
		order by ts limit 100`, projectID, traceID)
}
