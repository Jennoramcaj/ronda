// Package dashboard shows a project at a glance: its requests, exceptions,
// slowest routes, jobs and users over a period.
package dashboard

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
	p, env, rng := v.Project.ID, v.Filter.Environment, v.Range
	overview, err := telemetry.RequestsOverview(r, telemetry.Requests, p, env, "", rng)
	if err != nil {
		return web.Fail(err)
	}
	series, err := telemetry.RequestsSeries(r, telemetry.Requests, p, env, "", rng, nil)
	if err != nil {
		return web.Fail(err)
	}
	routes, err := telemetry.Routes(r, telemetry.Requests, p, env, "", "", rng, "p95")
	if err != nil {
		return web.Fail(err)
	}
	issues, err := telemetry.TopIssues(r, p, env, rng, 5)
	if err != nil {
		return web.Fail(err)
	}
	jobs, jobSeries, err := telemetry.JobsOverview(r, p, env, rng)
	if err != nil {
		return web.Fail(err)
	}
	active, err := telemetry.Users(r, p, env, "", rng, "requests", 5, false)
	if err != nil {
		return web.Fail(err)
	}
	impacted, err := telemetry.Users(r, p, env, "", rng, "exceptions", 5, true)
	if err != nil {
		return web.Fail(err)
	}
	activity, users, err := telemetry.UserActivity(r, p, env, rng)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["overview"] = overview
	v.Props["series"] = series
	v.Props["routes"] = routes[:min(len(routes), 5)]
	v.Props["issues"] = issues
	v.Props["jobs"] = jobs
	v.Props["job_series"] = jobSeries
	v.Props["active_users"] = active
	v.Props["impacted_users"] = impacted
	v.Props["user_activity"] = activity
	v.Props["users"] = users
	return inertia.Render("projects/Dashboard", v.Props)
}
