package projects

import (
	"time"

	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
	"app/telemetry"
)

// View is what every performance view of a project shares: the project, the
// environment and period of the query string, the range they read, and the
// props the layout of the tabs needs.
type View struct {
	Project models.Project
	Filter  telemetry.PerformanceFilter
	Range   telemetry.Range
	Props   inertia.Props
}

// LoadView finds the route's project in the current organization and reads
// the shared filter; values outside the whitelists become the defaults.
func LoadView(r *web.Request) (View, error) {
	org, _ := middleware.CurrentOrganization(r)
	project, err := Find(r, org)
	if err != nil {
		return View{}, err
	}
	filter, err := r.Query[telemetry.PerformanceFilter]()
	if err != nil {
		return View{}, err
	}
	filter = filter.Normalize()
	now := date.Now(r)
	environments, err := telemetry.PerformanceEnvironments(r, project.ID, now)
	if err != nil {
		return View{}, err
	}
	lim, err := AggregateLimits(r)
	if err != nil {
		return View{}, err
	}
	rng := telemetry.NewRange(filter.Period, now)
	if custom, ok := telemetry.CustomRange(filter.Period, filter.From, filter.To, now, lim); ok {
		rng = custom
	} else {
		filter.From, filter.To = "", ""
	}
	return View{Project: project, Filter: filter, Range: rng, Props: inertia.Props{
		"project":      project,
		"filters":      filter,
		"range":        rng,
		"environments": environments,
	}}, nil
}

// AggregateLimits bound the custom ranges of the views that read the
// aggregates: the hourly ones' retention, and the per-minute ones'.
func AggregateLimits(r *web.Request) (telemetry.RangeLimits, error) {
	ret, err := actions.CurrentRetention(r)
	return telemetry.RangeLimits{Oldest: Days(ret.Hour), Minutes: Days(ret.Minute)}, err
}

// Days is a retention in days as a duration.
func Days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }
