// Package home sends the user to the last organization and project they
// visited, or to the onboarding step they're at.
package home

import (
	"slices"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
)

func Show(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	organizations, err := models.OrganizationsOf(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	if len(organizations) == 0 {
		if user.IsAdmin {
			return web.RedirectRoute("organizations.create")
		}
		return inertia.Render("Home")
	}

	org := organizations[0]
	last, _ := r.Session().Value[string](middleware.LastOrganizationKey)
	if i := slices.IndexFunc(organizations, func(o models.OrganizationSummary) bool { return o.Slug == last }); i >= 0 {
		org = organizations[i]
	}
	projects, err := models.ProjectsOf(r, org.ID)
	if err != nil {
		return web.Fail(err)
	}
	if org.Slug == last {
		lastProject, _ := r.Session().Value[string](middleware.LastProjectKey)
		if slices.ContainsFunc(projects, func(p models.ProjectSummary) bool { return p.Slug == lastProject }) {
			return web.RedirectRoute("projects.show", "organization", org.Slug, "project", lastProject)
		}
	}
	if len(projects) == 0 && org.Role.AtLeast(models.Admin) {
		return web.RedirectRoute("projects.create", "organization", org.Slug)
	}
	return web.RedirectRoute("projects.index", "organization", org.Slug)
}
