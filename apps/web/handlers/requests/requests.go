// Package requests shows the requests of a project: the overview with its
// routes, and one route. The commands views are the same pages, for another
// telemetry.Kind.
package requests

import (
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/handlers/projects"
	"app/telemetry"
)

func Index(r *web.Request) *web.Response { return IndexOf(r, telemetry.Requests) }

func Show(r *web.Request) *web.Response { return ShowOf(r, telemetry.Requests) }

// IndexOf is the overview of a kind of transactions. Commands have no users:
// the user filter is the requests'.
func IndexOf(r *web.Request, k telemetry.Kind) *web.Response {
	v, err := projects.LoadView(r)
	if err != nil {
		return web.Fail(err)
	}
	p, env, user := v.Project.ID, v.Filter.Environment, userOf(v, k)
	overview, err := telemetry.RequestsOverview(r, k, p, env, user, v.Range)
	if err != nil {
		return web.Fail(err)
	}
	series, err := telemetry.RequestsSeries(r, k, p, env, user, v.Range, nil)
	if err != nil {
		return web.Fail(err)
	}
	routes, err := telemetry.Routes(r, k, p, env, user, v.Filter.Query, v.Range, v.Filter.Sort)
	if err != nil {
		return web.Fail(err)
	}
	if err := withUsers(r, v, k); err != nil {
		return web.Fail(err)
	}
	v.Props["kind"] = k.Name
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

// ShowOf is one route, or one command.
func ShowOf(r *web.Request, k telemetry.Kind) *web.Response {
	v, err := projects.LoadView(r)
	if err != nil {
		return web.Fail(err)
	}
	q, err := r.Query[RouteQuery]()
	if err != nil {
		return web.Fail(err)
	}
	route := telemetry.Route{Method: limit(q.Method, 16), Name: limit(q.Name, 500)}
	p, env, user := v.Project.ID, v.Filter.Environment, userOf(v, k)
	stats, err := telemetry.RouteStats(r, k, p, env, user, v.Range, route)
	if err != nil {
		return web.Fail(err)
	}
	series, err := telemetry.RequestsSeries(r, k, p, env, user, v.Range, &route)
	if err != nil {
		return web.Fail(err)
	}
	spans, err := telemetry.RouteSpanGroups(r, k, p, env, v.Range, route)
	if err != nil {
		return web.Fail(err)
	}
	// A route's requests, filtered; a command has its latest runs.
	transactions := []telemetry.SlowTransaction{}
	if k == telemetry.Commands {
		transactions, err = telemetry.RouteTransactions(r, k, p, env, user, v.Range, route)
		if err != nil {
			return web.Fail(err)
		}
	} else {
		f, err := r.Query[telemetry.RequestFilter]()
		if err != nil {
			return web.Fail(err)
		}
		f = f.Normalize()
		rows, counts, more, err := telemetry.RouteRequests(r, p, env, user, v.Filter.Query, v.Range, route, f, f.Threshold(stats))
		if err != nil {
			return web.Fail(err)
		}
		v.Props["requests"] = rows
		v.Props["requestCounts"] = counts
		v.Props["requestFilter"] = f
		v.Props["morePages"] = more
	}
	routeIssues, err := telemetry.RouteIssues(r, p, env, v.Range, route)
	if err != nil {
		return web.Fail(err)
	}
	if err := withUsers(r, v, k); err != nil {
		return web.Fail(err)
	}
	v.Props["kind"] = k.Name
	v.Props["route"] = route
	v.Props["stats"] = stats
	v.Props["series"] = series
	v.Props["spans"] = spans
	v.Props["transactions"] = transactions
	v.Props["issues"] = routeIssues
	return inertia.Render("performance/Route", v.Props)
}

func userOf(v projects.View, k telemetry.Kind) string {
	if k != telemetry.Requests {
		return ""
	}
	return v.Filter.User
}

func withUsers(r *web.Request, v projects.View, k telemetry.Kind) error {
	users := []telemetry.UserRow{}
	if k == telemetry.Requests {
		var err error
		if users, err = telemetry.Users(r, v.Project.ID, v.Filter.Environment, "", v.Range, "requests", 200, false); err != nil {
			return err
		}
	}
	v.Props["users"] = users
	return nil
}

func limit(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
