// Package issuemerges merges issues of a project into the oldest one.
package issuemerges

import (
	"errors"
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/projects"
	"app/middleware"
	"app/models"
)

type Merge struct {
	IDs []int64 `json:"ids"`
}

func (f *Merge) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.IDs, rule.Required, rule.Min(2), rule.Max(100)))
}

// Store merges the issues of the request, all in the project of the URL, into
// the oldest by first_seen: an id from anywhere else, or of an issue merged
// meanwhile, changes nothing and answers 404.
func Store(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.MergeIssues(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	form, err := r.Validate[Merge]()
	if err != nil {
		return web.Fail(err)
	}
	target, err := actions.MergeIssues(r, &project, form.IDs, models.CurrentUser(r).ID)
	if errors.Is(err, actions.ErrIssueNotInProject) {
		return web.Abort(http.StatusNotFound)
	}
	if errors.Is(err, actions.ErrMergeTooFew) {
		return web.Invalid("ids", "Choose two issues or more.")
	}
	if err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Issues merged.")
	return web.RedirectRoute("issues.show", "organization", org, "project", &project, "issue", &target)
}
