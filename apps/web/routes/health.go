package routes

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/support/version"
)

// Health registers /healthz, outside the web middleware (no session, no
// CSRF): it answers 200 with the version when the database answers, 503
// otherwise. The framework's /up only says the process started.
func Health(route *routing.Router, _ *config.Config) {
	route.Get("/healthz", func(r *web.Request) *web.Response {
		if _, err := db.SelectOne[int](r, "select 1"); err != nil {
			return web.JSON(map[string]string{"status": "database unavailable", "version": version.Version}).WithStatus(http.StatusServiceUnavailable)
		}
		return web.JSON(map[string]string{"status": "ok", "version": version.Version})
	})
}
