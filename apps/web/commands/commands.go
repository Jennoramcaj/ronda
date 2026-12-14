package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&CreateProject{},
	&MergeIssues{},
	&RunAlerts{},
	&StartWeb{},
	&StartWorker{},
	&Healthcheck{},
}
