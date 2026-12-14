// Package issueassignees gives issues to a member of the organization, one
// from its page or many from the list.
package issueassignees

import (
	"errors"
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/issues"
	"app/handlers/projects"
	"app/middleware"
	"app/models"
)

type Assignment struct {
	IDs        []int64 `json:"ids"`
	AssigneeID *int64  `json:"assignee_id"`
}

func (f *Assignment) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.IDs, rule.Max(100)))
}

// Update assigns the issue of the route, or the issues of the request, all
// in the project of the URL, or takes them back when assignee_id is empty.
// An id from anywhere else changes nothing and answers 404.
func Update(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.TriageIssues(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[Assignment]()
	if err != nil {
		return web.Fail(err)
	}
	ids := form.IDs
	if r.PathValue("issue") != "" {
		issue, err := issues.Find(r, &project)
		if err != nil {
			return web.Fail(err)
		}
		ids = []int64{issue.ID}
	}
	if len(ids) == 0 {
		return web.Invalid("ids", "Choose the issues to assign.")
	}
	if res := issues.Throttle(r); res != nil {
		return res
	}
	err = actions.AssignIssues(r, org, &project, ids, form.AssigneeID, actions.Actor{UserID: models.CurrentUser(r).ID})
	switch {
	case errors.Is(err, actions.ErrNotMember):
		return web.Invalid("assignee_id", "Assign the issue to a member of this organization.")
	case errors.Is(err, actions.ErrIssueNotInProject):
		return web.Abort(http.StatusNotFound)
	case err != nil:
		return web.Fail(err)
	}
	return web.Back()
}
