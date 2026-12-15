package routes

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Health registers /healthz, outside the web middleware (no session, no
// CSRF): it answers 200 when the database answers, 503 otherwise, without the
// version, since it is public (the dashboard shows it to signed-in users).
// The framework's /up only says the process started.
func Health(route *routing.Router, _ *config.Config) {
	route.Get("/healthz", func(r *web.Request) *web.Response {
		if _, err := db.SelectOne[int](r, "select 1"); err != nil {
			return web.JSON(map[string]string{"status": "database unavailable"}).WithStatus(http.StatusServiceUnavailable)
		}
		return web.JSON(map[string]string{"status": "ok"})
	})
}
