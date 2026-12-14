// Package outgoinghttp lists the outgoing HTTP requests of a project by host and endpoint.
package outgoinghttp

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
	hosts, err := telemetry.OutgoingHosts(r, v.Project.ID, v.Filter.Environment, v.Range)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["hosts"] = hosts
	return inertia.Render("performance/OutgoingHTTP", v.Props)
}
