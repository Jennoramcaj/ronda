// Package projects lists, creates, shows, configures and deletes projects.
package projects

import (
	"context"
	"slices"
	"strconv"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
	"app/services"
	"app/telemetry"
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
		"stats": inertia.Defer(func(ctx context.Context) ([]telemetry.ProjectStats, error) {
			ids := make([]int64, len(projects))
			for i, p := range projects {
				ids[i] = p.ID
			}
			return telemetry.ProjectsStats(ctx, ids, date.Now(ctx))
		}),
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

// Show is the project's page: its issues, or how to send the first event
// while none has arrived.
func Show(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	project, err := Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	r.Session().Put(middleware.LastProjectKey, project.Slug)

	started, err := db.SelectOne[bool](r, `select exists(select 1 from issues where project_id = ?)`, project.ID)
	if err != nil {
		return web.Fail(err)
	}
	tabs, err := telemetry.ProjectTabs(r, project.ID, project.NPlusOneThreshold)
	if err != nil {
		return web.Fail(err)
	}
	started = started || tabs != telemetry.Tabs{}
	props := inertia.Props{"project": project, "started": started, "tabs": tabs}
	if !started {
		keys, err := keysOf(r, &project)
		if err != nil {
			return web.Fail(err)
		}
		if i := slices.IndexFunc(keys, func(k Key) bool { return k.RevokedAt == nil }); i >= 0 {
			props["dsn"] = keys[i].DSN
		}
		return inertia.Render("projects/Show", props)
	}

	filter, err := r.Query[telemetry.IssueFilter]()
	if err != nil {
		return web.Fail(err)
	}
	filter = filter.Normalize()
	members, err := actions.Assignees(r, org)
	if err != nil {
		return web.Fail(err)
	}
	filter = assigneeFilter(filter, members, models.CurrentUser(r).ID)
	now, page := date.Now(r), r.Page(25)
	var rows *pagination.CursorPaginator[telemetry.IssueRow]
	list := func(ctx context.Context) (*pagination.CursorPaginator[telemetry.IssueRow], error) {
		var err error
		if rows == nil {
			rows, err = telemetry.Issues(ctx, project.ID, filter, now, page)
		}
		return rows, err
	}

	props["filters"] = filter
	props["members"] = members
	props["issues"] = inertia.Lazy(list)
	props["environments"] = inertia.Lazy(func(ctx context.Context) ([]string, error) {
		return telemetry.ProjectEnvironments(ctx, project.ID)
	})
	// The fingerprints of the page's issues, their own and the merged ones.
	pageFingerprints := func(ctx context.Context) ([]telemetry.IssueRow, map[int64][]telemetry.MergedFingerprint, []string, error) {
		rows, err := list(ctx)
		if err != nil {
			return nil, nil, nil, err
		}
		ids := make([]int64, 0, len(rows.Items()))
		for _, row := range rows.Items() {
			ids = append(ids, row.ID)
		}
		merged, err := telemetry.MergedFingerprints(ctx, project.ID, ids)
		if err != nil {
			return nil, nil, nil, err
		}
		var fingerprints []string
		for _, row := range rows.Items() {
			fingerprints = append(fingerprints, telemetry.IssueFingerprints(row.Fingerprint, merged[row.ID])...)
		}
		return rows.Items(), merged, fingerprints, nil
	}
	props["users"] = inertia.Defer(func(ctx context.Context) (map[int64]int64, error) {
		_, _, fingerprints, err := pageFingerprints(ctx)
		if err != nil {
			return nil, err
		}
		return telemetry.IssueUsers(ctx, project.ID, fingerprints)
	})
	props["sparklines"] = inertia.Defer(func(ctx context.Context) (map[int64][]telemetry.Point, error) {
		// An issue's line adds up its fingerprint and the merged ones.
		items, merged, fingerprints, err := pageFingerprints(ctx)
		if err != nil {
			return nil, err
		}
		series, err := telemetry.Sparklines(ctx, project.ID, fingerprints, now)
		if err != nil {
			return nil, err
		}
		out := make(map[int64][]telemetry.Point, len(items))
		for _, row := range items {
			var sum []telemetry.Point
			for _, f := range telemetry.IssueFingerprints(row.Fingerprint, merged[row.ID]) {
				if sum == nil {
					sum = append([]telemetry.Point(nil), series[f]...)
					continue
				}
				for i := range sum {
					sum[i].N += series[f][i].N
				}
			}
			out[row.ID] = sum
		}
		return out, nil
	})
	return inertia.Render("projects/Show", props)
}

// assigneeFilter resolves the assignee of the list's filter: "me" is the
// user, an id must be a member's, and anything else means anyone.
func assigneeFilter(f telemetry.IssueFilter, members []actions.Assignee, userID int64) telemetry.IssueFilter {
	switch f.Assignee {
	case "", "none":
		return f
	case "me":
		f.AssigneeID = userID
		return f
	}
	id, err := strconv.ParseInt(f.Assignee, 10, 64)
	if err == nil && slices.ContainsFunc(members, func(m actions.Assignee) bool { return m.ID == id }) {
		f.AssigneeID = id
		return f
	}
	f.Assignee = ""
	return f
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
	Name                  string    `json:"name"`
	AllowedOrigins        []*string `json:"allowed_origins"`
	ErrorsPerMinute       int64     `json:"errors_per_minute"`
	TransactionsPerMinute int64     `json:"transactions_per_minute"`
	LogsPerMinute         int64     `json:"logs_per_minute"`
	NPlusOneThreshold     int64     `json:"n_plus_one_threshold"`
}

func (f *Settings) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(100)),
		rule.Field(&f.AllowedOrigins, rule.Max(50), rule.Each(rule.Max(255))),
		rule.Field(&f.ErrorsPerMinute, rule.Required, rule.Between(1, 1_000_000)),
		rule.Field(&f.TransactionsPerMinute, rule.Required, rule.Between(1, 10_000_000)),
		rule.Field(&f.LogsPerMinute, rule.Required, rule.Between(1, 10_000_000)),
		rule.Field(&f.NPlusOneThreshold, rule.Required, rule.Between(2, 100)),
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
			AllowedOrigins:        origins,
			ErrorsPerMinute:       form.ErrorsPerMinute,
			TransactionsPerMinute: form.TransactionsPerMinute,
			LogsPerMinute:         form.LogsPerMinute,
			NPlusOneThreshold:     form.NPlusOneThreshold,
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
