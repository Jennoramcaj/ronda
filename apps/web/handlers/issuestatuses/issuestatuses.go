// Package issuestatuses resolves, ignores and reopens issues, one or many at once.
package issuestatuses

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

type Change struct {
	IDs    []int64            `json:"ids"`
	Status models.IssueStatus `json:"status"`
}

func (f *Change) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.IDs, rule.Required, rule.Max(100)),
		rule.Field(&f.Status, rule.Required, rule.In(models.IssueStatuses...)),
	)
}

// Update sets the status of the issues of the request, all in the project of
// the URL: an id from anywhere else changes nothing and answers 404.
func Update(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.TriageIssues(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[Change]()
	if err != nil {
		return web.Fail(err)
	}
	if res := issues.Throttle(r); res != nil {
		return res
	}
	err = actions.SetIssueStatus(r, &project, form.IDs, form.Status, actions.Actor{UserID: models.CurrentUser(r).ID})
	if errors.Is(err, actions.ErrIssueNotInProject) {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(err)
	}
	return web.Back()
}
