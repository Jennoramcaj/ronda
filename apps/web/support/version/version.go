// Package version is the release of the build, set at link time:
//
//	go build -ldflags "-X app/support/version.Version=1a2b3c4"
package version

// Version is the tag or commit of the build, or "dev".
var Version = "dev"
