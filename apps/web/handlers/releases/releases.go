// Package releases shows the health of a project's releases: their
// sessions, crash-free rates and the issues born or regressed in them.
package releases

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
	list, err := telemetry.Releases(r, v.Project.ID, v.Filter.Environment, v.Filter.Query, v.Range, v.Filter.Sort)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["releases"] = list
	v.Props["sorts"] = telemetry.ReleaseSorts
	return inertia.Render("releases/Index", v.Props)
}

// ReleaseQuery names a release in the query string: release names carry @,
// + and / (app@2.0.0+12), and another project's release has no data here.
type ReleaseQuery struct {
	Name string `json:"name"`
}

func Show(r *web.Request) *web.Response {
	v, err := projects.LoadView(r)
	if err != nil {
		return web.Fail(err)
	}
	q, err := r.Query[ReleaseQuery]()
	if err != nil {
		return web.Fail(err)
	}
	release := q.Name
	if len(release) > 200 {
		release = release[:200]
	}
	p, env := v.Project.ID, v.Filter.Environment
	stats, err := telemetry.ReleaseStats(r, p, env, v.Range, release)
	if err != nil {
		return web.Fail(err)
	}
	series, err := telemetry.ReleaseSeries(r, p, env, v.Range, release)
	if err != nil {
		return web.Fail(err)
	}
	born, regressed, err := telemetry.ReleaseIssues(r, p, release)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["release"] = release
	v.Props["stats"] = stats
	v.Props["series"] = series
	v.Props["born"] = nonNil(born)
	v.Props["regressed"] = nonNil(regressed)
	return inertia.Render("releases/Show", v.Props)
}

func nonNil(issues []telemetry.ReleaseIssue) []telemetry.ReleaseIssue {
	if issues == nil {
		return []telemetry.ReleaseIssue{}
	}
	return issues
}
