// Package traces shows a trace: in phase 2B only its id and transactions, a
// placeholder for the waterfall of 2C.
package traces

import (
	"net/http"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/handlers/issues"
	"app/handlers/projects"
	"app/middleware"
	"app/telemetry"
)

// Show is a trace of the project: one without transactions here is 404,
// whether it is missing or another project's.
func Show(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	project, err := projects.Find(r, org)
	if err != nil {
		return web.Fail(err)
	}
	id := issues.EventID(r.PathValue("trace"))
	if id == "" {
		return web.Abort(http.StatusNotFound)
	}
	transactions, err := telemetry.TraceTransactions(r, project.ID, id)
	if err != nil {
		return web.Fail(err)
	}
	if len(transactions) == 0 {
		return web.Abort(http.StatusNotFound)
	}
	return inertia.Render("performance/Trace", inertia.Props{"project": project, "traceId": id, "transactions": transactions})
}
