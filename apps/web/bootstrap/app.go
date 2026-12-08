package bootstrap

import (
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/inertia"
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
)

func Options() laravel.Options {
	return laravel.Options{
		Routes: laravel.Routes{
			Web:      routes.Web,
			API:      routes.API,
			Channels: routes.Channels,
			Health:   "/up",
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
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
		Listeners: listeners.All,
		Jobs:      jobs.All,

		Services: laravel.BuildServices(services.New),
	}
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
