// Package channeltests sends a test notification to an alert channel.
package channeltests

import (
	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/alertchannels"
	"app/middleware"
	"app/models"
)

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
	d, err := actions.SendTestNotification(r, &channel)
	if err != nil {
		return web.Fail(err)
	}
	if d.Status == models.DeliverySent {
		inertia.Flash(r, "status", "Test notification sent.")
	} else {
		inertia.Flash(r, "status", "The test notification failed: "+*d.LastError)
	}
	return web.RedirectRoute("alerts.index", "organization", org)
}
