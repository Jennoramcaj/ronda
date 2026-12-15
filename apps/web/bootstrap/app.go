package bootstrap

import (
	"errors"
	"log/slog"
	"net/http"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/inertia"
	lmiddleware "go.laravel.com/middleware"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/commands"
	"app/database/migrations"
	"app/database/schema"
	"app/database/seeders"
	"app/jobs"
	"app/listeners"
	"app/middleware"
	"app/models"
	"app/resources"
	"app/routes"
	"app/services"
	"app/support/smtp"
	"app/support/version"
)

// trustedProxies are the networks whose X-Forwarded-* headers are trusted
// (RONDA_TRUSTED_PROXIES): Configure reads the environment, and Middleware,
// which gets only the configuration, applies them.
var trustedProxies []string

func Options() laravel.Options {
	return laravel.Options{
		Routes: laravel.Routes{
			Web:      routes.Web,
			API:      routes.API,
			Channels: routes.Channels,
			Bare:     routes.Bare,
			Health:   "/up",
		},
		Configure: func(cfg *config.Config, env *config.Env) {
			trustedProxies = env.List("RONDA_TRUSTED_PROXIES")
		},
		Errors: web.Errors{Render: renderError},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			m.Proxies = trustedProxies
			headers := middleware.SecurityHeaders{}
			if cfg.App.Env == config.Local {
				headers.ViteDevServer = "http://localhost:5173"
			}
			m.Global.Append(headers, middleware.SameOriginReferer{})

			m.Web.Append(auth.Session[models.User]{})

			m.Web.Append(inertia.Middleware{
				Share:          share,
				ErrorPage:      "Error",
				EncryptHistory: true,
			})
		},
		Views:    resources.Views,
		Password: rule.Password.Min(12),

		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Seeders:    seeders.All,

		Commands:  commands.All,
		Schedule:  commands.Schedule,
		Ticks:     commands.Ticks,
		Listeners: listeners.All,
		Jobs:      jobs.All,

		Services: laravel.BuildServices(services.New),
		Register: register,
	}
}

// register adds the smtp mailer (docs/architecture.md, "Mail"), refusing to
// start with a plaintext connection to a remote server, and warns when
// production would write mail, reset and invitation links included, to the log.
func register(app *laravel.Registrar) error {
	env := app.Env()
	mailer := env.String("MAIL_MAILER", "log")
	if mailer == "smtp" {
		transport := smtp.FromEnv(env)
		if err := transport.Check(); err != nil {
			return err
		}
		app.Mailer("smtp", transport)
	}
	if mailer == "log" && env.String("APP_ENV", "") == "production" {
		slog.Warn("MAIL_MAILER is log in production: emails, with their password reset and invitation links, are written to the log instead of being sent. Set MAIL_MAILER=smtp.")
	}
	return nil
}

// renderError sends an expired Inertia form back to its page with a message,
// instead of the generic 403 page that a CSRF mismatch gets since v0.3.0.
func renderError(r *web.Request, err error) *web.Response {
	if errors.Is(err, lmiddleware.ErrCSRFTokenMismatch) && r.Header.Get("X-Inertia") != "" {
		inertia.Flash(r, "status", "The page expired. Please try again.")
		return web.Back().WithStatus(http.StatusSeeOther)
	}
	return nil
}

func share(r *web.Request) (inertia.Props, error) {
	props := inertia.Props{
		"name":      config.From(r).App.Name,
		"status":    r.Session().Get("status"),
		"auth.user": nil,
	}
	user := models.CurrentUser(r)
	if user == nil {
		return props, nil
	}
	// Only to signed-in users: the dashboard is public.
	props["version"] = version.Version
	props["auth.user"] = map[string]any{
		"id":        user.ID,
		"name":      user.Name,
		"email":     user.Email,
		"isAdmin":   user.IsAdmin,
		"twoFactor": user.HasTwoFactor(),
	}
	organizations, err := models.OrganizationsOf(r, user.ID)
	if err != nil {
		return nil, err
	}
	props["organizations"] = organizations
	if until := middleware.PasswordConfirmedUntil(r); !until.IsZero() {
		props["auth.passwordConfirmedUntil"] = until.UnixMilli()
	}
	return props, nil
}
