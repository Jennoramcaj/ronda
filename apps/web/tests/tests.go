package tests

import (
	"testing"

	"go.laravel.com/laraveltest"

	"app/bootstrap"
)

func New(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	return laraveltest.New(t, bootstrap.Options(), defaults(with)...)
}

func defaults(with []laraveltest.Option) []laraveltest.Option {
	return append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"APP_ENV": "testing",
			// The links the tests check, whatever .env says (CI has none).
			"APP_URL":              "http://localhost:8000",
			"APP_DEBUG":            "true",
			"BCRYPT_ROUNDS":        "4",
			"BROADCAST_CONNECTION": "discard",
			"CACHE_STORE":          "memory",
			"FEATURE_STORE":        "memory",
			"INERTIA_SSR":          "false",
			"MAIL_MAILER":          "log",
			"OTEL_SDK_DISABLED":    "true",
			"QUEUE_CONNECTION":     "sync",
			"SEARCH_ENGINE":        "database",
			"SESSION_DRIVER":       "memory",
			"SMS_SENDER":           "log",
			"WORKFLOW_STORE":       "memory",
		}),
		laraveltest.RefreshDatabase,
		laraveltest.SeedOnce("test_jobs"),
	}, with...)
}
