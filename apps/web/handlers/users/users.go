// Package users shows the signed-in users of a project, as the SDK reports them.
package users

import (
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/handlers/projects"
	"app/telemetry"
)

func Index(r *web.Request) *web.Response {
	v, err := projects.LoadView(r)
	if err != nil {
		return web.Fail(err)
	}
	p, env := v.Project.ID, v.Filter.Environment
	users, err := telemetry.Users(r, p, env, v.Filter.Query, v.Range, v.Filter.Sort, 200, false)
	if err != nil {
		return web.Fail(err)
	}
	activity, total, err := telemetry.UserActivity(r, p, env, v.Range)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["users"] = users
	v.Props["total"] = total
	v.Props["activity"] = activity
	v.Props["sorts"] = telemetry.UserSorts
	return inertia.Render("users/Index", v.Props)
}
