package commands

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"app/mcp"
	"app/services"
	"app/support/version"
)

// ServeMCP runs the MCP server (docs/architecture.md, "Server MCP"): a second
// application, built from Options, with only POST /mcp and GET /healthz,
// served by its own http.Server, as Laravel Go's "Standard handlers" guide
// allows (the application is an http.Handler). It doesn't migrate: it
// starts once web has.
type ServeMCP struct {
	Options func() laravel.Options
}

func (*ServeMCP) Name() string        { return "ronda:mcp" }
func (*ServeMCP) Description() string { return "Serve the MCP server (POST /mcp, GET /healthz)" }

func (s *ServeMCP) Run(ctx context.Context, c *console.Console) error {
	app, err := laravel.New(s.Options())
	if err != nil {
		return err
	}
	defer app.Close()
	server := &http.Server{
		Addr:              services.From(ctx).MCPAddr,
		Handler:           mcp.Only(app),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      40 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	slog.InfoContext(ctx, "ronda starting", "process", "mcp", "version", version.Version, "addr", server.Addr)
	served := make(chan error, 1)
	go func() { served <- server.ListenAndServe() }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(stop); err != nil {
		return err
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
