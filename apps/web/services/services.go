package services

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"app/support/webhook"
)

type Services struct {
	// IngestURL is the public URL of the ingest service, the base of every DSN.
	IngestURL string
	// Webhooks posts alert webhooks, to public https addresses only unless
	// RONDA_WEBHOOK_ALLOW_PRIVATE or RONDA_WEBHOOK_ALLOW_HTTP say otherwise.
	Webhooks *webhook.Client
}

func New(env *config.Env, app *laravel.App) Services {
	return Services{
		IngestURL: env.String("RONDA_INGEST_URL", "http://127.0.0.1:8090"),
		Webhooks:  webhook.New(env.Bool("RONDA_WEBHOOK_ALLOW_PRIVATE", false), env.Bool("RONDA_WEBHOOK_ALLOW_HTTP", false), nil),
	}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
