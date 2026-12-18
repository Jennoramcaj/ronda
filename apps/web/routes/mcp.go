package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/mcp"
)

// Bare is the routes outside the web group, without session or CSRF: the
// health check and the MCP server.
func Bare(route *routing.Router, cfg *config.Config) {
	Health(route, cfg)
	MCP(route, cfg)
}

// MCP is the MCP server's endpoint (docs/architecture.md, "MCP server"), on
// the dashboard's domain, behind an API key: no session, no cookie. The SDK
// handler limits the body (mcp.MaxBody, 413).
func MCP(route *routing.Router, _ *config.Config) {
	route.Handle("POST /mcp", mcp.Handler()).Middleware(mcp.Authenticate{})
}
