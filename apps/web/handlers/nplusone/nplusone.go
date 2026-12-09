// Package nplusone lists the N+1 queries of a project.
package nplusone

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
	repeats, err := telemetry.Repeats(r, v.Project.ID, v.Filter.Environment, v.Range, v.Project.NPlusOneThreshold, nil, v.Filter.Sort)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["repeats"] = repeats
	v.Props["sorts"] = telemetry.RepeatSorts
	return inertia.Render("performance/NPlusOne", v.Props)
}
