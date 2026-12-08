// Package channelsecrets replaces the signing secret of a generic webhook.
package channelsecrets

import (
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/alertchannels"
	"app/middleware"
	"app/models"
)

// Store gives the channel a new secret, shown once; the old one stops signing at once.
func Store(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	if err := auth.Authorize(r, models.ManageAlerts(org)); err != nil {
		return web.Fail(err)
	}
	channel, err := alertchannels.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	cfg := channel.Settings()
	if channel.Type != models.WebhookChannel || cfg.Format != models.GenericFormat {
		return web.Abort(http.StatusNotFound)
	}
	cfg.Secret = alertchannels.NewSecret()
	if err := model.Update(r, &channel, db.Values{"config": cfg}); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "webhookSecret", cfg.Secret)
	return web.RedirectRoute("alerts.index", "organization", org)
}
