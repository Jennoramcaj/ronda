package main

import (
	// Monitors are evaluated in their own time zone, and the distroless image
	// has no zoneinfo: the database is in the binary.
	_ "time/tzdata"

	laravel "go.laravel.com"

	"app/bootstrap"
)

func main() {
	laravel.Run(bootstrap.Options())
}
