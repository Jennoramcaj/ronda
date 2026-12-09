// Package caches shows the cache operations of a project by key.
package caches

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
	total, keys, err := telemetry.CacheKeys(r, v.Project.ID, v.Filter.Environment, v.Range, v.Filter.Sort)
	if err != nil {
		return web.Fail(err)
	}
	v.Props["total"] = total
	v.Props["keys"] = keys
	v.Props["sorts"] = telemetry.CacheSorts
	return inertia.Render("performance/Cache", v.Props)
}
