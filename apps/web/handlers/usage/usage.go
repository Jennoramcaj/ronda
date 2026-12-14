// Package usage shows what a project's SDKs sent: the items stored and the
// ones dropped, by the SDKs or by ingest, with the reasons.
package usage

import (
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/handlers/projects"
	"app/middleware"
	"app/telemetry"
)

// Index is the usage of a project over ?period= (24h, 7d or 30d), for every
// member, with ingest's drops of the last 24 hours that need the user first.
func Index(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	now := date.Now(r)
	rng := telemetry.UsageRange(r.URL.Query().Get("period"), now)
	usage, err := telemetry.ProjectUsage(r, project.ID, rng)
	if err != nil {
		return web.Fail(err)
	}
	warnings, err := telemetry.RecentServerDrops(r, project.ID, now)
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("projects/Usage", inertia.Props{
		"project":  project,
		"range":    rng,
		"usage":    usage,
		"warnings": warnings,
	})
}
