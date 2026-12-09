package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&CreateProject{},
	&RunAlerts{},
	&StartWeb{},
	&StartWorker{},
	&Healthcheck{},
}
