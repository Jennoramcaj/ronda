// Package jobs shows the queued jobs of a project: the job classes with
// their measures, and one class with its last jobs and their attempts.
package jobs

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
	list, err := telemetry.Jobs(r, v.Project.ID, v.Filter.Environment, v.Filter.Query, v.Range, v.Filter.Sort)
	if err != nil {
		return web.Fail(err)
	}
	overview, series, err := telemetry.JobsOverview(r, v.Project.ID, v.Filter.Environment, v.Range)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["jobs"] = list
	v.Props["overview"] = overview
	v.Props["series"] = series
	v.Props["sorts"] = telemetry.JobSorts
	return inertia.Render("jobs/Index", v.Props)
}

// JobQuery names a job class in the query string: another project's class has no data here.
type JobQuery struct {
	Name  string `json:"name"`
	Queue string `json:"queue"`
}

func Show(r *web.Request) *web.Response {
	v, err := projects.LoadView(r)
	if err != nil {
		return web.Fail(err)
	}
	q, err := r.Query[JobQuery]()
	if err != nil {
		return web.Fail(err)
	}
	job := telemetry.Job{Name: limit(q.Name, 500), Queue: limit(q.Queue, 200)}
	p, env := v.Project.ID, v.Filter.Environment
	stats, err := telemetry.JobStats(r, p, env, v.Range, job)
	if err != nil {
		return web.Fail(err)
	}
	series, err := telemetry.JobSeries(r, p, env, v.Range, job)
	if err != nil {
		return web.Fail(err)
	}
	recent, err := telemetry.RecentJobs(r, p, env, v.Range, job)
	if err != nil {
		return web.Fail(err)
	}
	if recent == nil {
		recent = []telemetry.RecentJob{}
	}
	v.Props["job"] = job
	v.Props["stats"] = stats
	v.Props["series"] = series
	v.Props["recent"] = recent
	return inertia.Render("jobs/Show", v.Props)
}

func limit(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
