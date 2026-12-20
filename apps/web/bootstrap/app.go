package bootstrap

import (
	"context"
	"errors"
	"fmt"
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

	"app/actions"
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
			cfg.Mail.Mailer = actions.PanelMailerName
			if mailer, _ := actions.EnvMailer(env); mailer != "" {
				cfg.Mail.Mailer = mailer
			}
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

// register wires the mail of docs/architecture.md, "Mail": in environment
// mode the checks of CheckMailEnv and the smtp mailer, in panel mode the
// panel mailer, also under smtp for the mails queued before the switch.
func register(app *laravel.Registrar) error {
	env := app.Env()
	if err := CheckMailEnv(env); err != nil {
		return err
	}
	mailer, inferred := actions.EnvMailer(env)
	switch {
	case mailer == "":
		panel := actions.PanelMailer{}
		app.Mailer(actions.PanelMailerName, panel)
		app.Mailer("smtp", panel)
	case mailer == "smtp":
		if inferred {
			slog.Warn("MAIL_MAILER is empty but MAIL_HOST is set: sending through SMTP from the environment; set MAIL_MAILER=smtp")
		}
		app.Mailer("smtp", smtp.FromEnv(env))
	case mailer == "log" && env.String("APP_ENV", "") == "production":
		slog.Warn("MAIL_MAILER is log in production: emails, with their password reset and invitation links, are written to the log instead of being sent. Leave MAIL_MAILER empty to configure mail in /admin/mail, or set it to a provider.")
	}
	return nil
}

// CheckMailEnv refuses to start in environment mode without a sender (other
// than log) or with a plaintext SMTP connection to a remote server.
func CheckMailEnv(env *config.Env) error {
	mailer, _ := actions.EnvMailer(env)
	if mailer == "" || mailer == "log" {
		return nil
	}
	if env.String("MAIL_FROM_ADDRESS", "") == "" {
		return fmt.Errorf("MAIL_MAILER is %s but MAIL_FROM_ADDRESS is empty: set the sender, or leave MAIL_MAILER empty to configure mail in /admin/mail", mailer)
	}
	if mailer == "smtp" {
		return smtp.FromEnv(env).Check()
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
	if user.IsAdmin {
		needs, err := actions.MailNeedsSetup(r, mailerFromEnv(r), config.From(r).App.Env == config.Production)
		if err != nil {
			return nil, err
		}
		props["mailNeedsSetup"] = needs
	}
	if until := middleware.PasswordConfirmedUntil(r); !until.IsZero() {
		props["auth.passwordConfirmedUntil"] = until.UnixMilli()
	}
	return props, nil
}

// mailerFromEnv is the environment's mailer, "" in panel mode.
func mailerFromEnv(ctx context.Context) string {
	if m := config.From(ctx).Mail.Mailer; m != actions.PanelMailerName {
		return m
	}
	return ""
}
