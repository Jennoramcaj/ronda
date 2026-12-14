package routes

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/mcp"
)

// MCP is the only routes of the MCP server's application (ronda:mcp): the
// endpoint behind an API key, and the health check. The SDK handler limits
// the body (mcp.MaxBody, 413). The health check is public: it says whether
// the database answers, not which version runs.
func MCP(route *routing.Router, cfg *config.Config) {
	route.Handle("POST /mcp", mcp.Handler()).Middleware(mcp.Authenticate{})
	route.Get("/healthz", func(r *web.Request) *web.Response {
		if _, err := db.SelectOne[int](r, "select 1"); err != nil {
			return web.JSON(map[string]string{"status": "database unavailable"}).WithStatus(http.StatusServiceUnavailable)
		}
		return web.JSON(map[string]string{"status": "ok"})
	})
}
