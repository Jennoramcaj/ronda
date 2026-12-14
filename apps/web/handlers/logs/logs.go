// Package logs searches the structured logs of a project.
package logs

import (
	"errors"

	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/projects"
	"app/middleware"
	"app/models"
	"app/services"
	"app/telemetry"
)

// Index is a page of the search, newest first, with the histogram of the
// period. "Load older" asks for the next page with before_ts and before_id,
// and its logs append to the list; a search past its time limit is a
// message, not an error page.
func Index(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	filter, err := r.Query[telemetry.LogFilter]()
	if err != nil {
		return web.Fail(err)
	}
	filter = filter.Normalize()
	now := date.Now(r)
	rng := telemetry.NewRange(filter.Period, now)
	ret, err := actions.CurrentRetention(r)
	if err != nil {
		return web.Fail(err)
	}
	// The histogram reads the per-minute log counts: a range goes back as far
	// as both they and the logs do.
	lim := telemetry.RangeLimits{Oldest: projects.Days(min(ret.Logs, ret.Minute)), Minutes: projects.Days(ret.Minute)}
	if custom, ok := telemetry.CustomRange(filter.Period, filter.From, filter.To, now, lim); ok {
		rng = custom
	} else {
		filter.From, filter.To = "", ""
	}
	environments, err := telemetry.LogEnvironments(r, project.ID, now)
	if err != nil {
		return web.Fail(err)
	}
	histogram, err := telemetry.LogHistogram(r, project.ID, filter.Environment, filter.Levels(), rng)
	if err != nil {
		return web.Fail(err)
	}
	// A search by text or by attribute may read the whole period, since no index
	// serves either: a bounded number run at once, and one past them answers at
	// once, without a connection (docs/security-review.md, data 3).
	var page telemetry.LogPage
	busy, timedOut := false, false
	if filter.Query != "" || filter.Attribute != "" {
		release, ok := services.From(r).LogSearches.Acquire(models.CurrentUser(r).ID)
		if !ok {
			busy = true
		} else {
			defer release()
		}
	}
	if !busy {
		page, err = telemetry.SearchLogs(r, project.ID, filter, rng)
		timedOut = errors.Is(err, telemetry.ErrLogSearchTimeout)
		if err != nil && !timedOut {
			return web.Fail(err)
		}
	}
	if page.Logs == nil {
		page.Logs = []telemetry.LogRow{}
	}
	return inertia.Render("logs/Index", inertia.Props{
		"project":      project,
		"filters":      filter,
		"range":        rng,
		"periods":      telemetry.LogPeriods,
		"levels":       telemetry.LogLevels,
		"environments": environments,
		"histogram":    histogram,
		"logs":         inertia.Merge(page.Logs),
		"older":        page.Older,
		"timedOut":     timedOut,
		"busy":         busy,
	})
}
