package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/mcp"
)

// MCP is the only routes of the MCP server's application (ronda:mcp): the
// endpoint behind an API key, and the health check. The SDK handler limits
// the body (mcp.MaxBody, 413).
func MCP(route *routing.Router, cfg *config.Config) {
	route.Handle("POST /mcp", mcp.Handler()).Middleware(mcp.Authenticate{})
	Health(route, cfg)
}
