// Package issueevents shows one event of an issue.
package issueevents

import (
	"net/http"

	"go.laravel.com/web"

	"app/handlers/issues"
)

// Show is the issue page with the event of the URL, which must belong to that issue.
func Show(r *web.Request) *web.Response {
	id := issues.EventID(r.PathValue("event"))
	if id == "" {
		return web.Abort(http.StatusNotFound)
	}
	return issues.Render(r, id)
}
