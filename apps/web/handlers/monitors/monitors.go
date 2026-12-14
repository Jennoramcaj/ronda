// Package monitors shows the scheduled tasks of a project, watched through
// their check-ins, and lets admins and owners mute or delete one.
package monitors

import (
	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/projects"
	"app/middleware"
	"app/models"
	"app/telemetry"
)

// Row is a monitor of the list: its schedule in words and how long its last
// run took.
type Row struct {
	models.Monitor
	Schedule       string   `json:"schedule"`
	LastDurationMS *float64 `json:"last_duration_ms"`
}

func Index(r *web.Request) *web.Response {
	org, role := middleware.CurrentOrganization(r)
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	monitors, err := model.Query[models.Monitor]().WhereEq("project_id", project.ID).OrderBy("slug").OrderBy("environment").Get(r)
	if err != nil {
		return web.Fail(err)
	}
	durations, err := telemetry.LastRunDurations(r, project.ID, date.Now(r))
	if err != nil {
		return web.Fail(err)
	}
	rows := make([]Row, len(monitors))
	for i, m := range monitors {
		rows[i] = Row{Monitor: m, Schedule: actions.DescribeSchedule(m)}
		if d, ok := durations[m.ID]; ok {
			rows[i].LastDurationMS = &d
		}
	}
	return inertia.Render("monitors/Index", inertia.Props{
		"project": project, "monitors": rows, "canManage": role.AtLeast(models.Admin),
	})
}

func Show(r *web.Request) *web.Response {
	org, role := middleware.CurrentOrganization(r)
	project, m, err := find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	runs, err := actions.MonitorRuns(r, m, date.Now(r))
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("monitors/Show", inertia.Props{
		"project": project, "monitor": Row{Monitor: m, Schedule: actions.DescribeSchedule(m)},
		"runs": runs, "canManage": role.AtLeast(models.Admin),
	})
}

// Mute turns a monitor's alerts off or on: it keeps changing state.
type Mute struct {
	Muted bool `json:"muted"`
}

func Update(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageProjects(org)); err != nil {
		return web.Fail(err)
	}
	_, m, err := find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[Mute]()
	if err != nil {
		return web.Fail(err)
	}
	if err := actions.MuteMonitor(r, &m, form.Muted); err != nil {
		return web.Fail(err)
	}
	if form.Muted {
		inertia.Flash(r, "status", "Monitor muted: it sends no alerts.")
	} else {
		inertia.Flash(r, "status", "Monitor unmuted.")
	}
	return web.Back()
}

// Destroy deletes a monitor and its state; its check-ins stay until the
// retention. The SDK's next check-in creates it again.
func Destroy(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageProjects(org)); err != nil {
		return web.Fail(err)
	}
	project, m, err := find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	if err := actions.DeleteMonitor(r, &m); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Monitor deleted.")
	return web.RedirectRoute("monitors.index", "organization", org, "project", &project)
}

// find is the route's monitor, through its project: another project's is not found.
func find(r *web.Request, org *models.Organization) (models.Project, models.Monitor, error) {
	project, err := projects.Find(r, org)
	if err != nil {
		return project, models.Monitor{}, err
	}
	m, err := model.Query[models.Monitor]().WhereEq("project_id", project.ID).FromRoute(r, "monitor")
	return project, m, err
}
