// Package queries shows the database queries of a project and one query group.
package queries

import (
	"net/http"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/handlers/projects"
	"app/telemetry"
)

func Index(r *web.Request) *web.Response {
	v, err := projects.LoadView(r)
	if err != nil {
		return web.Fail(err)
	}
	p, env, conn := v.Project.ID, v.Filter.Environment, v.Filter.Connection
	connections, err := telemetry.QueryConnections(r, p)
	if err != nil {
		return web.Fail(err)
	}
	overview, err := telemetry.QueriesOverview(r, p, env, conn, v.Range)
	if err != nil {
		return web.Fail(err)
	}
	series, err := telemetry.QueriesSeries(r, p, env, conn, v.Range)
	if err != nil {
		return web.Fail(err)
	}
	queries, err := telemetry.Queries(r, p, env, conn, v.Filter.Query, v.Range, v.Filter.Sort)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["connections"] = connections
	v.Props["overview"] = overview
	v.Props["series"] = series
	v.Props["queries"] = queries
	v.Props["sorts"] = telemetry.QuerySorts
	return inertia.Render("performance/Queries", v.Props)
}

// Show is a query group of the project: another project's group is 404, like a missing one.
func Show(r *web.Request) *web.Response {
	v, err := projects.LoadView(r)
	if err != nil {
		return web.Fail(err)
	}
	hash, err := strconv.ParseInt(r.PathValue("group"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	p, env := v.Project.ID, v.Filter.Environment
	group, err := telemetry.QueryGroup(r, p, hash)
	if db.IsNotFound(err) {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(err)
	}
	stats, err := telemetry.GroupStats(r, p, env, v.Range, hash)
	if err != nil {
		return web.Fail(err)
	}
	series, err := telemetry.GroupSeries(r, p, env, v.Range, hash)
	if err != nil {
		return web.Fail(err)
	}
	routes, err := telemetry.GroupRoutes(r, p, env, v.Range, hash)
	if err != nil {
		return web.Fail(err)
	}
	repeats, err := telemetry.Repeats(r, p, env, v.Range, v.Project.NPlusOneThreshold, &hash, "")
	if err != nil {
		return web.Fail(err)
	}
	slowest, err := telemetry.SlowestSpans(r, p, env, v.Range, hash)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["group"] = group
	v.Props["stats"] = stats
	v.Props["series"] = series
	v.Props["routes"] = routes
	v.Props["repeats"] = repeats
	v.Props["slowest"] = slowest
	return inertia.Render("performance/Query", v.Props)
}
