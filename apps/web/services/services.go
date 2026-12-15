package services

import (
	"context"
	"crypto/rand"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"ronda/telemetry/ratelimit"

	"app/support/webhook"
	"app/telemetry"
)

type Services struct {
	// IngestURL is the public URL of the ingest service, the base of every DSN.
	IngestURL string
	// Webhooks posts alert webhooks, to public https addresses only unless
	// RONDA_WEBHOOK_ALLOW_PRIVATE or RONDA_WEBHOOK_ALLOW_HTTP say otherwise.
	Webhooks *webhook.Client
	// LogSearches bounds the log text searches running at once:
	// RONDA_LOG_SEARCHES in this process, RONDA_LOG_SEARCHES_PER_USER per user.
	LogSearches *telemetry.SearchSlots
	// SetupToken is what the first registration needs in production, where
	// the dashboard is public: random for each process, written to web's log
	// when someone opens /register (registrations.Create). Empty elsewhere.
	SetupToken string
	// APIKeyFailures counts the requests of the MCP server without a valid
	// key, per IP, in memory (mcp.Authenticate).
	APIKeyFailures *ratelimit.Limiter
}

func New(env *config.Env, app *laravel.App) Services {
	return Services{
		IngestURL:   env.String("RONDA_INGEST_URL", "http://127.0.0.1:8090"),
		Webhooks:    webhook.New(env.Bool("RONDA_WEBHOOK_ALLOW_PRIVATE", false), env.Bool("RONDA_WEBHOOK_ALLOW_HTTP", false), nil),
		LogSearches: telemetry.NewSearchSlots(env.Int("RONDA_LOG_SEARCHES", 4), env.Int("RONDA_LOG_SEARCHES_PER_USER", 2)),
		SetupToken:  setupToken(env),
		// ponytail: 10,000 addresses; past them the limiter forgets the ones closest to refilled.
		APIKeyFailures: ratelimit.New(10_000),
	}
}

func setupToken(env *config.Env) string {
	if env.String("APP_ENV", "") != "production" {
		return ""
	}
	return rand.Text()
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
