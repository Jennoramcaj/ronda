package services

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/config"
)

type Services struct {
	// IngestURL is the public URL of the ingest service, the base of every DSN.
	IngestURL string
}

func New(env *config.Env, app *laravel.App) Services {
	return Services{
		IngestURL: env.String("RONDA_INGEST_URL", "http://127.0.0.1:8090"),
	}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
