package routes

import (
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/admin"
	"app/handlers/alertchannels"
	"app/handlers/alertmutes"
	"app/handlers/alertrules"
	"app/handlers/apikeys"
	"app/handlers/caches"
	"app/handlers/channelsecrets"
	"app/handlers/channeltests"
	"app/handlers/commands"
	"app/handlers/dashboard"
	"app/handlers/emailchanges"
	"app/handlers/home"
	"app/handlers/invitationlinks"
	"app/handlers/invitations"
	"app/handlers/invitationtokens"
	"app/handlers/issueassignees"
	"app/handlers/issueevents"
	"app/handlers/issuemerges"
	"app/handlers/issues"
	"app/handlers/issuestatuses"
	"app/handlers/jobs"
	"app/handlers/logs"
	"app/handlers/members"
	"app/handlers/memberships"
	"app/handlers/monitors"
	"app/handlers/notificationsettings"
	"app/handlers/nplusone"
	"app/handlers/organizations"
	"app/handlers/othersessions"
	"app/handlers/outgoinghttp"
	"app/handlers/passwordconfirmations"
	"app/handlers/passwordresets"
	"app/handlers/passwords"
	"app/handlers/projectkeys"
	"app/handlers/projects"
	"app/handlers/projectwebhooks"
	"app/handlers/projectwebhooktests"
	"app/handlers/queries"
	"app/handlers/recoverycodes"
	"app/handlers/registrations"
	"app/handlers/releases"
	"app/handlers/requests"
	"app/handlers/resetlinks"
	"app/handlers/sessions"
	"app/handlers/settings"
	"app/handlers/traces"
	"app/handlers/twofactor"
	"app/handlers/twofactorchallenges"
	"app/handlers/usage"
	"app/handlers/users"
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

	route.Middleware(auth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/", home.Show).Name("home")
		route.Post("/logout", sessions.Destroy).Name("logout")

		route.Get("/confirm-password", passwordconfirmations.Create).Name("password.confirm")
		route.Post("/confirm-password", passwordconfirmations.Store)

		route.Get("/settings", settings.Edit).Name("settings.edit")
		route.Put("/settings/profile", settings.Update)
		route.Put("/settings/password", passwords.Update)
		route.Delete("/settings/sessions", othersessions.Destroy)
		route.Put("/settings/notifications", alertmutes.Update)
		route.Put("/settings/notification-settings", notificationsettings.Update)
		route.Put("/settings/email", emailchanges.Store).Middleware(middleware.RequirePassword{})
		route.Get("/email-changes/{token}", emailchanges.Show).Name("email-changes.show")

		route.Get("/settings/two-factor", twofactor.Show).Name("two-factor.show")
		route.Get("/settings/api-keys", apikeys.Index).Name("api-keys.index")
		route.Post("/settings/api-keys", apikeys.Store).Middleware(middleware.RequirePassword{})
		route.Delete("/settings/api-keys/{key}", apikeys.Destroy)

		sensitive := route.Middleware(middleware.RequirePassword{})
		// Turning two-factor on, as off: with a stolen session it would hand the
		// account's second factor to the thief (docs/security-review.md, auth 3).
		sensitive.Post("/settings/two-factor", twofactor.Store)
		sensitive.Put("/settings/two-factor", twofactor.Update)
		sensitive.Delete("/settings/two-factor", twofactor.Destroy)
		sensitive.Post("/settings/two-factor/recovery-codes", recoverycodes.Store)

		admins := route.Prefix("/admin").Middleware(middleware.InstanceAdmin{})
		admins.Get("/", func(*web.Request) *web.Response { return web.RedirectRoute("admin.retention") }).Name("admin")
		admins.Get("/retention", admin.Retention).Name("admin.retention")
		admins.Put("/retention", admin.UpdateRetention)
		admins.Get("/storage", admin.Storage).Name("admin.storage")
		admins.Get("/users", admin.Users).Name("admin.users")
		admins.Get("/api-keys", admin.APIKeys).Name("admin.api-keys")
		admins.Delete("/api-keys/{key}", admin.RevokeAPIKey)
		admins.Get("/mail", admin.Mail).Name("admin.mail")
		admins.Put("/mail", admin.UpdateMail)
		admins.Post("/mail/test", admin.TestMail)

		route.Get("/organizations/create", organizations.Create).Name("organizations.create")
		route.Post("/organizations", organizations.Store)

		org := route.Prefix("/orgs/{organization}").Middleware(middleware.Organization{})
		org.Get("/", organizations.Show).Name("organizations.show")
		org.Get("/settings", organizations.Edit).Name("organizations.edit")
		org.Put("/", organizations.Update)
		org.Delete("/membership", memberships.Destroy)

		org.Get("/members", members.Index).Name("members.index")
		org.Put("/members/{user}", members.Update).Middleware(middleware.RequirePassword{})
		org.Delete("/members/{user}", members.Destroy).Middleware(middleware.RequirePassword{})
		org.Post("/invitations", invitations.Store)
		org.Delete("/invitations/{invitation}", invitations.Destroy)
		org.Post("/invitations/{invitation}/token", invitationtokens.Store)

		org.Get("/traces/{trace}", traces.Show).Name("traces.show")

		org.Get("/alerts", alertchannels.Index).Name("alerts.index")
		org.Post("/alerts/channels", alertchannels.Store)
		org.Put("/alerts/channels/{channel}", alertchannels.Update)
		org.Delete("/alerts/channels/{channel}", alertchannels.Destroy)
		org.Post("/alerts/channels/{channel}/secret", channelsecrets.Store)
		org.Post("/alerts/channels/{channel}/tests", channeltests.Store)

		org.Get("/projects", projects.Index).Name("projects.index")
		org.Get("/projects/create", projects.Create).Name("projects.create")
		org.Post("/projects", projects.Store)
		org.Get("/projects/{project}", projects.Show).Name("projects.show")
		org.Get("/projects/{project}/settings", projects.Edit).Name("projects.edit")
		org.Get("/projects/{project}/traces/{trace}", traces.ShowInProject).Name("projects.traces.show")
		org.Get("/projects/{project}/settings/usage", usage.Index).Name("usage.index")
		org.Put("/projects/{project}", projects.Update)
		org.Delete("/projects/{project}", projects.Destroy).Middleware(middleware.RequirePassword{})
		org.Put("/projects/{project}/issues", issuestatuses.Update)
		org.Put("/projects/{project}/issues/assignee", issueassignees.Update)
		org.Post("/projects/{project}/issues/merge", issuemerges.Store)
		org.Get("/projects/{project}/issues/{issue}", issues.Show).Name("issues.show")
		org.Get("/projects/{project}/issues/{issue}/events/{event}", issueevents.Show).Name("issues.events.show")
		org.Put("/projects/{project}/issues/{issue}/assignee", issueassignees.Update)
		org.Get("/projects/{project}/dashboard", dashboard.Index).Name("dashboard.index")
		org.Get("/projects/{project}/users", users.Index).Name("users.index")
		org.Get("/projects/{project}/requests", requests.Index).Name("requests.index")
		org.Get("/projects/{project}/requests/route", requests.Show).Name("requests.show")
		org.Get("/projects/{project}/queries", queries.Index).Name("queries.index")
		org.Get("/projects/{project}/queries/{group}", queries.Show).Name("queries.show")
		org.Get("/projects/{project}/n-plus-one", nplusone.Index).Name("nplusone.index")
		org.Get("/projects/{project}/outgoing-http", outgoinghttp.Index).Name("outgoinghttp.index")
		org.Get("/projects/{project}/cache", caches.Index).Name("caches.index")
		org.Get("/projects/{project}/releases", releases.Index).Name("releases.index")
		org.Get("/projects/{project}/releases/release", releases.Show).Name("releases.show")
		org.Get("/projects/{project}/jobs", jobs.Index).Name("jobs.index")
		org.Get("/projects/{project}/jobs/job", jobs.Show).Name("jobs.show")
		org.Get("/projects/{project}/commands", commands.Index).Name("commands.index")
		org.Get("/projects/{project}/commands/command", commands.Show).Name("commands.show")
		org.Get("/projects/{project}/scheduler", monitors.Index).Name("monitors.index")
		org.Get("/projects/{project}/scheduler/{monitor}", monitors.Show).Name("monitors.show")
		org.Put("/projects/{project}/scheduler/{monitor}", monitors.Update)
		org.Delete("/projects/{project}/scheduler/{monitor}", monitors.Destroy)
		org.Get("/projects/{project}/logs", logs.Index).Name("logs.index")
		org.Get("/projects/{project}/settings/notifications", projectwebhooks.Index).Name("projectwebhooks.index")
		org.Post("/projects/{project}/settings/notifications", projectwebhooks.Store)
		org.Put("/projects/{project}/settings/notifications/{webhook}", projectwebhooks.Update)
		org.Delete("/projects/{project}/settings/notifications/{webhook}", projectwebhooks.Destroy)
		org.Post("/projects/{project}/settings/notifications/{webhook}/tests", projectwebhooktests.Store)
		org.Get("/projects/{project}/alerts", alertrules.Index).Name("alertrules.index")
		org.Post("/projects/{project}/alerts", alertrules.Store)
		org.Put("/projects/{project}/alerts/{rule}", alertrules.Update)
		org.Delete("/projects/{project}/alerts/{rule}", alertrules.Destroy)
		org.Post("/projects/{project}/keys", projectkeys.Store)
		org.Delete("/projects/{project}/keys/{key}", projectkeys.Destroy).Middleware(middleware.RequirePassword{})
	})

	route.Get("/invitations/{token}", invitationlinks.Show).Name("invitations.show")
	route.Post("/invitations/{token}", invitationlinks.Store)

	route.Fallback(func(*web.Request) *web.Response {
		return web.Abort(http.StatusNotFound)
	})
}
