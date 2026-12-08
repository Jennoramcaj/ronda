// Package projects lists, creates, shows, configures and deletes projects.
package projects

import (
	"context"
	"slices"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
	"app/services"
)

func Index(r *web.Request) *web.Response {
	org, role := middleware.CurrentOrganization(r)
	projects, err := models.ProjectsOf(r, org.ID)
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("projects/Index", inertia.Props{
		"projectList": projects,
		"canManage":   role.AtLeast(models.Admin),
	})
}

type NewProject struct {
	Name     string          `json:"name"`
	Platform models.Platform `json:"platform"`
}

func (f *NewProject) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(100)),
		rule.Field(&f.Platform, rule.Required, rule.In(models.Platforms...)),
	)
}

func Create(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageProjects(org)); err != nil {
		return web.Fail(err)
	}
	return inertia.Render("projects/Create", inertia.Props{"platforms": models.Platforms})
}

// Store creates the project with its first key, then shows its DSN.
func Store(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageProjects(org)); err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[NewProject]()
	if err != nil {
		return web.Fail(err)
	}
	project, err := db.TransactionValue(r, func(ctx context.Context) (models.Project, error) {
		project, err := actions.CreateProject(ctx, org, form.Name, form.Platform)
		if err == nil {
			_, err = actions.CreateKey(ctx, &project, "Default")
		}
		return project, err
	})
	if err != nil {
		return web.Fail(err)
	}
	return web.RedirectRoute("projects.show", "organization", org, "project", &project)
}

// Show is the project's page: issues arrive in phase 1B-2, so until then it
// shows how to send events, and the DSN while none has arrived.
func Show(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	project, err := Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	r.Session().Put(middleware.LastProjectKey, project.Slug)

	received, err := db.SelectOne[bool](r, `select exists(select 1 from events where project_id = ?)`, project.ID)
	if err != nil {
		return web.Fail(err)
	}
	props := inertia.Props{"project": project, "receivedEvents": received}
	if !received {
		keys, err := keysOf(r, &project)
		if err != nil {
			return web.Fail(err)
		}
		if i := slices.IndexFunc(keys, func(k Key) bool { return k.RevokedAt == nil }); i >= 0 {
			props["dsn"] = keys[i].DSN
		}
	}
	return inertia.Render("projects/Show", props)
}

func Edit(r *web.Request) *web.Response {
	org, role := middleware.CurrentOrganization(r)
	project, err := Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	keys, err := keysOf(r, &project)
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("projects/Edit", inertia.Props{
		"project":   project,
		"keys":      keys,
		"canManage": role.AtLeast(models.Admin),
	})
}

type Settings struct {
	Name            string    `json:"name"`
	AllowedOrigins  []*string `json:"allowed_origins"`
	EventsPerMinute int64     `json:"events_per_minute"`
}

func (f *Settings) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(100)),
		rule.Field(&f.AllowedOrigins, rule.Max(50), rule.Each(rule.Max(255))),
		rule.Field(&f.EventsPerMinute, rule.Required, rule.Between(1, 1_000_000)),
	)
}

func Update(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageProjects(org)); err != nil {
		return web.Fail(err)
	}
	project, err := Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[Settings]()
	if err != nil {
		return web.Fail(err)
	}
	origins := make([]string, 0, len(form.AllowedOrigins))
	for _, o := range form.AllowedOrigins {
		if o == nil {
			continue
		}
		origin, err := actions.Origin(*o)
		if err != nil {
			return web.Invalid("allowed_origins", "Origins look like https://app.example.com: a scheme and a host, an optional port, no path.")
		}
		origins = append(origins, origin)
	}
	err = db.Transaction(r, func(ctx context.Context) error {
		if err := model.Update(ctx, &project, db.Values{"name": form.Name}); err != nil {
			return err
		}
		return actions.UpdateProjectSettings(ctx, &project, actions.ProjectSettings{
			AllowedOrigins:  origins,
			EventsPerMinute: form.EventsPerMinute,
		})
	})
	if err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Project saved.")
	return web.RedirectRoute("projects.edit", "organization", org, "project", &project)
}

// Destroy revokes the project's keys and queues the deletion of its data.
func Destroy(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageProjects(org)); err != nil {
		return web.Fail(err)
	}
	project, err := Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	if err := actions.RequestProjectDeletion(r, &project); err != nil {
		return web.Fail(err)
	}
	r.Session().Forget(middleware.LastProjectKey)
	inertia.Flash(r, "status", project.Name+" is being deleted.")
	return web.RedirectRoute("projects.index", "organization", org)
}

// Find is the {project} of the route, looked up inside org, unless it's being deleted.
func Find(r *web.Request, org *models.Organization) (models.Project, error) {
	return model.Query[models.Project]().
		WhereEq("organization_id", org.ID).
		WhereNull("deletion_requested_at").
		FromRoute(r, "project")
}

// Key is a DSN key as the settings page shows it.
type Key struct {
	models.ProjectKey
	DSN string `json:"dsn"`
}

func keysOf(r *web.Request, project *models.Project) ([]Key, error) {
	rows, err := model.Query[models.ProjectKey]().WhereEq("project_id", project.ID).OrderBy("id").Get(r)
	if err != nil {
		return nil, err
	}
	keys := make([]Key, len(rows))
	for i, k := range rows {
		dsn, err := actions.DSN(services.From(r).IngestURL, &k, project.ID)
		if err != nil {
			return nil, err
		}
		keys[i] = Key{ProjectKey: k, DSN: dsn}
	}
	return keys, nil
}
