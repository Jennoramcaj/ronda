// Package commands shows the console commands of a project, run by hand or
// by the scheduler: the requests pages for telemetry.Commands.
package commands

import (
	"go.laravel.com/web"

	"app/handlers/requests"
	"app/telemetry"
)

func Index(r *web.Request) *web.Response { return requests.IndexOf(r, telemetry.Commands) }

func Show(r *web.Request) *web.Response { return requests.ShowOf(r, telemetry.Commands) }
