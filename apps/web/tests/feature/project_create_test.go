package feature_test

import (
	"testing"

	"go.laravel.com/db"

	"app/tests"
)

func TestProjectCreatePrintsADSNAndReusesTheProject(t *testing.T) {
	client := tests.New(t)

	client.Command("ronda:project:create --org=Acme --project=Shop --platform=laravel --ingest-url=https://ingest.example.com").
		AssertSuccessful().
		AssertOutputContains("@ingest.example.com/")
	client.Command("ronda:project:create --org=Acme --project=Shop --platform=laravel").AssertSuccessful()

	client.AssertDatabaseCount("organizations", 1)
	client.AssertDatabaseHas("projects", db.Values{"slug": "shop", "platform": "laravel"})
	client.AssertDatabaseCount("projects", 1)
	client.AssertDatabaseCount("project_keys", 2)
}

func TestProjectCreateRejectsUnknownPlatforms(t *testing.T) {
	client := tests.New(t)

	client.Command("ronda:project:create --org=Acme --project=Shop --platform=cobol").AssertFailed()
	client.AssertDatabaseCount("projects", 0)
}
