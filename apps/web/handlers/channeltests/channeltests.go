// Package channeltests sends a test notification to an alert channel.
package channeltests

import (
	"errors"
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/alertchannels"
	"app/middleware"
	"app/models"
)

var limit = rate.PerMinute(5)

// Store sends the test at once and says how it went.
func Store(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageAlerts(org)); err != nil {
		return web.Fail(err)
	}
	channel, err := alertchannels.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	// Each test holds this request, and a connection, for up to 5 s
	// (docs/security-review.md, outbound 3).
	key := fmt.Sprintf("channel-tests:%d", models.CurrentUser(r).ID)
	if _, err := rate.Attempt(r, key, limit); err != nil {
		if _, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			inertia.Flash(r, "status", "Too many test notifications: try again in a minute.")
			return web.RedirectRoute("alerts.index", "organization", org)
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
	return web.RedirectRoute("alerts.index", "organization", org)
}
