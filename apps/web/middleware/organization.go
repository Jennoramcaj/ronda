package middleware

import (
	"context"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
	"app/telemetry"
)

type organizationKey struct{}

type currentOrganization struct {
	org  models.Organization
	role models.Role
}

// Organization finds the {organization} of the route and lets only its
// members through: everyone else gets a 404, as models.ViewOrganization
// decides. Handlers read it with CurrentOrganization and check their own
// ability on it.
type Organization struct{}

func (Organization) Handle(r *web.Request, next web.Next) *web.Response {
	org, err := model.FromRoute[models.Organization](r, "organization")
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r, models.ViewOrganization(&org)); err != nil {
		return web.Fail(err)
	}
	role, err := models.RoleIn(r, org.ID, models.CurrentUser(r).ID)
	if err != nil {
		return web.Fail(err)
	}
	projects, err := models.ProjectsOf(r, org.ID)
	if err != nil {
		return web.Fail(err)
	}

	r.Session().Put(LastOrganizationKey, org.Slug)
	inertia.Share(r, "organization", models.OrganizationSummary{ID: org.ID, Name: org.Name, Slug: org.Slug, Role: role})
	inertia.Share(r, "projects", projects)
	// On a project's routes, the layout draws its tabs: only the views it has data for.
	if slug := r.PathValue("project"); slug != "" {
		for _, p := range projects {
			if p.Slug != slug {
				continue
			}
			tabs, err := telemetry.ProjectTabs(r, p.ID, p.NPlusOneThreshold)
			if err != nil {
				return web.Fail(err)
			}
			unresolved, err := telemetry.UnresolvedIssues(r, p.ID)
			if err != nil {
				return web.Fail(err)
			}
			inertia.Share(r, "currentProject", CurrentProject{ProjectSummary: p, Tabs: tabs, Unresolved: unresolved})
		}
	}
	return next(r.WithContext(context.WithValue(r.Context(), organizationKey{}, currentOrganization{org, role})))
}

// CurrentProject is the project of the route, as the layout shows it.
type CurrentProject struct {
	models.ProjectSummary
	Tabs       telemetry.Tabs `json:"tabs"`
	Unresolved int64          `json:"unresolved"`
}

// LastOrganizationKey and LastProjectKey hold, in the session, the slugs
// of the last organization and project the user visited.
const (
	LastOrganizationKey = "last.organization"
	LastProjectKey      = "last.project"
)

// CurrentOrganization is the organization that middleware Organization
// found for this request, with the user's role in it.
func CurrentOrganization(ctx context.Context) (*models.Organization, models.Role) {
	current := ctx.Value(organizationKey{}).(currentOrganization)
	return &current.org, current.role
}
