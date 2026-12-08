package routes

import (
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/home"
	"app/handlers/othersessions"
	"app/handlers/passwordconfirmations"
	"app/handlers/passwordresets"
	"app/handlers/passwords"
	"app/handlers/recoverycodes"
	"app/handlers/registrations"
	"app/handlers/resetlinks"
	"app/handlers/sessions"
	"app/handlers/settings"
	"app/handlers/twofactor"
	"app/handlers/twofactorchallenges"
	"app/middleware"
)

func Web(route *routing.Router, cfg *config.Config) {
	route.Middleware(auth.RedirectIfAuthenticated{}).Group(func(route *routing.Router) {
		route.Get("/register", registrations.Create).Name("register")
		route.Post("/register", registrations.Store)
		route.Get("/login", sessions.Create).Name("login")
		route.Post("/login", sessions.Store)
		route.Get("/two-factor-challenge", twofactorchallenges.Create).Name("two-factor.challenge")
		route.Post("/two-factor-challenge", twofactorchallenges.Store)
		route.Get("/forgot-password", resetlinks.Create).Name("password.request")
		route.Post("/forgot-password", resetlinks.Store)
		route.Get("/reset-password/{token}", passwordresets.Create).Name("password.reset")
		route.Post("/reset-password", passwordresets.Store)
	})

	route.Middleware(auth.Authenticate{}, middleware.RequireTwoFactor{}).Group(func(route *routing.Router) {
		route.Get("/", home.Show).Name("home")
		route.Post("/logout", sessions.Destroy).Name("logout").Without(middleware.RequireTwoFactor{})

		route.Get("/confirm-password", passwordconfirmations.Create).Name("password.confirm")
		route.Post("/confirm-password", passwordconfirmations.Store)

		route.Get("/settings", settings.Edit).Name("settings.edit")
		route.Put("/settings/profile", settings.Update)
		route.Put("/settings/password", passwords.Update)
		route.Delete("/settings/sessions", othersessions.Destroy)

		twoFactor := route.Without(middleware.RequireTwoFactor{})
		twoFactor.Get("/settings/two-factor", twofactor.Show).Name("two-factor.show")
		twoFactor.Post("/settings/two-factor", twofactor.Store)
		twoFactor.Put("/settings/two-factor", twofactor.Update)

		sensitive := route.Middleware(middleware.RequirePassword{})
		sensitive.Delete("/settings/two-factor", twofactor.Destroy)
		sensitive.Post("/settings/two-factor/recovery-codes", recoverycodes.Store)
	})

	route.Fallback(func(*web.Request) *web.Response {
		return web.Abort(http.StatusNotFound)
	})
}
