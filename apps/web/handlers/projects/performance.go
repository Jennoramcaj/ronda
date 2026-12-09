package projects

import (
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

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
	tabs, err := telemetry.ProjectTabs(r, project.ID, project.NPlusOneThreshold)
	if err != nil {
		return View{}, err
	}
	environments, err := telemetry.PerformanceEnvironments(r, project.ID, now)
	if err != nil {
		return View{}, err
	}
	rng := telemetry.NewRange(filter.Period, now)
	return View{Project: project, Filter: filter, Range: rng, Props: inertia.Props{
		"project":      project,
		"filters":      filter,
		"range":        rng,
		"tabs":         tabs,
		"environments": environments,
	}}, nil
}
