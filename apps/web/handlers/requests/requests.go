// Package requests shows the requests of a project: the overview with its
// routes, and one route.
package requests

import (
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
	p, env, user := v.Project.ID, v.Filter.Environment, v.Filter.User
	overview, err := telemetry.RequestsOverview(r, p, env, user, v.Range)
	if err != nil {
		return web.Fail(err)
	}
	series, err := telemetry.RequestsSeries(r, p, env, user, v.Range, nil)
	if err != nil {
		return web.Fail(err)
	}
	routes, err := telemetry.Routes(r, p, env, user, v.Filter.Query, v.Range, v.Filter.Sort)
	if err != nil {
		return web.Fail(err)
	}
	users, err := telemetry.Users(r, p, env, "", v.Range, "requests", 200, false)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["users"] = users
	v.Props["overview"] = overview
	v.Props["series"] = series
	v.Props["routes"] = routes
	v.Props["sorts"] = telemetry.RouteSorts
	return inertia.Render("performance/Requests", v.Props)
}

// RouteQuery names a route in the query string: another project's route has no data here.
type RouteQuery struct {
	Method string `json:"method"`
	Name   string `json:"name"`
}

func Show(r *web.Request) *web.Response {
	v, err := projects.LoadView(r)
	if err != nil {
		return web.Fail(err)
	}
	q, err := r.Query[RouteQuery]()
	if err != nil {
		return web.Fail(err)
	}
	route := telemetry.Route{Method: limit(q.Method, 16), Name: limit(q.Name, 500)}
	p, env, user := v.Project.ID, v.Filter.Environment, v.Filter.User
	stats, err := telemetry.RouteStats(r, p, env, user, v.Range, route)
	if err != nil {
		return web.Fail(err)
	}
	series, err := telemetry.RequestsSeries(r, p, env, user, v.Range, &route)
	if err != nil {
		return web.Fail(err)
	}
	spans, err := telemetry.RouteSpanGroups(r, p, env, v.Range, route)
	if err != nil {
		return web.Fail(err)
	}
	slowest, err := telemetry.SlowestTransactions(r, p, env, user, v.Range, route)
	if err != nil {
		return web.Fail(err)
	}
	routeIssues, err := telemetry.RouteIssues(r, p, env, v.Range, route)
	if err != nil {
		return web.Fail(err)
	}
	users, err := telemetry.Users(r, p, env, "", v.Range, "requests", 200, false)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["users"] = users
	v.Props["route"] = route
	v.Props["stats"] = stats
	v.Props["series"] = series
	v.Props["spans"] = spans
	v.Props["slowest"] = slowest
	v.Props["issues"] = routeIssues
	return inertia.Render("performance/Route", v.Props)
}

func limit(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
