// Package traces shows a trace across the projects of an organization: the
// waterfall of its transactions and spans, with the errors linked to it.
package traces

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/handlers/issues"
	"app/middleware"
	"app/telemetry"
)

// Show is the trace of the route in the organization's projects, searched
// around ?ts= (unix seconds) or, without it, in the last 7 days. A trace
// with no transaction in the organization is 404, wherever else it exists.
func Show(r *web.Request) *web.Response {
	org, _ := middleware.CurrentOrganization(r)
	id := strings.ReplaceAll(issues.EventID(r.PathValue("trace")), "-", "")
	if id == "" {
		return web.Abort(http.StatusNotFound)
	}
	from, to := telemetry.TraceWindow(Hint(r.URL.Query().Get("ts")), date.Now(r))
	data, err := telemetry.LoadTrace(r, org.ID, id, from, to)
	if db.IsNotFound(err) {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("traces/Show", inertia.Props{"trace": telemetry.BuildTrace(id, data)})
}

// Hint reads the time of a trace link, unix seconds; anything else is none.
func Hint(s string) *time.Time {
	ts, err := strconv.ParseInt(s, 10, 64)
	if err != nil || ts <= 0 || ts > 1e11 {
		return nil
	}
	t := time.Unix(ts, 0).UTC()
	return &t
}
