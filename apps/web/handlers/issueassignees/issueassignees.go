// Package issueassignees gives an issue to a member of the organization.
package issueassignees

import (
	"errors"

	"go.laravel.com/auth"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/issues"
	"app/handlers/projects"
	"app/middleware"
	"app/models"
)

type Assignment struct {
	AssigneeID *int64 `json:"assignee_id"`
}

func (f *Assignment) Rules() validation.Rules { return validation.For(f) }

// Update assigns the issue, or takes it back when assignee_id is empty.
func Update(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.TriageIssues(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	issue, err := issues.Find(r, &project)
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[Assignment]()
	if err != nil {
		return web.Fail(err)
	}
	err = actions.AssignIssue(r, org, &issue, form.AssigneeID, models.CurrentUser(r).ID)
	if errors.Is(err, actions.ErrNotMember) {
		return web.Invalid("assignee_id", "Assign the issue to a member of this organization.")
	}
	if err != nil {
		return web.Fail(err)
	}
	return web.Back()
}
