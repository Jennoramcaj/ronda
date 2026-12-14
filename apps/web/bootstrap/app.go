package bootstrap

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"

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
			Bare:     routes.Health,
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

		Commands:  append(slices.Clone(commands.All), &commands.ServeMCP{Options: MCPOptions}),
		Schedule:  commands.Schedule,
		Ticks:     commands.Ticks,
		Listeners: listeners.All,
		Jobs:      jobs.All,

		Services: laravel.BuildServices(services.New),
		Register: register,
	}
}

// mcpProxies and mcpHost are the MCP server's trusted proxies
// (RONDA_MCP_TRUSTED_PROXIES) and the host it answers in production
// (RONDA_MCP_URL's).
var (
	mcpProxies []string
	mcpHost    string
)

// MCPOptions is the application of ronda:mcp (docs/architecture.md, "Server
// MCP"): the dashboard's database, services and actions, with only the MCP
// routes, no session, no Inertia, its own proxies and host, and nothing to
// run but requests.
func MCPOptions() laravel.Options {
	o := Options()
	o.Routes = laravel.Routes{Bare: routes.MCP}
	o.Configure = func(cfg *config.Config, env *config.Env) {
		mcpProxies = env.List("RONDA_MCP_TRUSTED_PROXIES")
		if u, err := url.Parse(env.String("RONDA_MCP_URL", "")); err == nil {
			mcpHost = u.Hostname()
		}
	}
	o.Middleware = func(m *laravel.Middleware, cfg *config.Config) {
		m.Proxies = mcpProxies
		if mcpHost != "" {
			m.Replace(lmiddleware.TrustHosts{Hosts: []string{mcpHost}})
		}
	}
	o.Commands, o.Schedule, o.Ticks, o.Register = nil, nil, nil, nil
	return o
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
	// mcp sends no mail (RONDA_SENDS_MAIL=false in the Compose): no warning there.
	if mailer == "log" && env.String("APP_ENV", "") == "production" && env.Bool("RONDA_SENDS_MAIL", true) {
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
		"version":   version.Version,
		"status":    r.Session().Get("status"),
		"auth.user": nil,
	}
	user := models.CurrentUser(r)
	if user == nil {
		return props, nil
	}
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
