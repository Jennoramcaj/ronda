package services

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"app/support/webhook"
	"app/telemetry"
)

type Services struct {
	// IngestURL is the public URL of the ingest service, the base of every DSN.
	IngestURL string
	// MCPURL is the public URL of the MCP server, shown in the commands that
	// connect a client to it (RONDA_MCP_URL).
	MCPURL string
	// Webhooks posts alert webhooks, to public https addresses only unless
	// RONDA_WEBHOOK_ALLOW_PRIVATE or RONDA_WEBHOOK_ALLOW_HTTP say otherwise.
	Webhooks *webhook.Client
	// LogSearches bounds the log text searches running at once:
	// RONDA_LOG_SEARCHES in this process, RONDA_LOG_SEARCHES_PER_USER per user.
	LogSearches *telemetry.SearchSlots
}

func New(env *config.Env, app *laravel.App) Services {
	return Services{
		IngestURL:   env.String("RONDA_INGEST_URL", "http://127.0.0.1:8090"),
		MCPURL:      env.String("RONDA_MCP_URL", "http://127.0.0.1:8095"),
		Webhooks:    webhook.New(env.Bool("RONDA_WEBHOOK_ALLOW_PRIVATE", false), env.Bool("RONDA_WEBHOOK_ALLOW_HTTP", false), nil),
		LogSearches: telemetry.NewSearchSlots(env.Int("RONDA_LOG_SEARCHES", 4), env.Int("RONDA_LOG_SEARCHES_PER_USER", 2)),
	}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
