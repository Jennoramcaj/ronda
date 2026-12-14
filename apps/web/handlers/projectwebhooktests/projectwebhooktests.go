// Package projectwebhooktests sends a test notification to a project webhook.
package projectwebhooktests

import (
	"errors"
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/projects"
	"app/handlers/projectwebhooks"
	"app/middleware"
	"app/models"
)

// limit is the organization channels' limit, with the same key: tests of
// both kinds count together.
var limit = rate.PerMinute(5)

func Store(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageAlerts(org)); err != nil {
		return web.Fail(err)
	}
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	channel, err := projectwebhooks.Find(r, &project)
	if err != nil {
		return web.Fail(err)
	}
	back := web.RedirectRoute("projectwebhooks.index", "organization", org, "project", project.Slug)
	if _, err := rate.Attempt(r, fmt.Sprintf("channel-tests:%d", models.CurrentUser(r).ID), limit); err != nil {
		if _, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			inertia.Flash(r, "status", "Too many test notifications: try again in a minute.")
			return back
		}
		return web.Fail(err)
	}
	d, err := actions.SendTestNotification(r, &channel)
	if err != nil {
		return web.Fail(err)
	}
	switch {
	case d.Status == models.DeliverySent:
		inertia.Flash(r, "status", "Test notification sent.")
	case d.LastError != nil:
		inertia.Flash(r, "status", "The test notification failed: "+*d.LastError)
	default:
		inertia.Flash(r, "status", "The test notification is on its way.")
	}
	return back
}
