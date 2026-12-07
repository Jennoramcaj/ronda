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

func TestProjectCreateAddsAllowedOrigins(t *testing.T) {
	client := tests.New(t)

	client.Command("ronda:project:create --org=Acme --project=Web --platform=javascript --origins=https://shop.example.com").AssertSuccessful()
	client.Command("ronda:project:create --org=Acme --project=Web --platform=javascript --origins=https://shop.example.com,http://127.0.0.1:4173").AssertSuccessful()
	client.Command("ronda:project:create --org=Acme --project=Web --origins=https://shop.example.com/path").AssertFailed()

	origins, err := db.SelectOne[string](client.Context(), "select array_to_string(array(select unnest(allowed_origins) order by 1), ',') from projects")
	if err != nil {
		t.Fatal(err)
	}
	if origins != "http://127.0.0.1:4173,https://shop.example.com" {
		t.Errorf("allowed_origins = %s", origins)
	}
}

func TestProjectCreateRejectsUnknownPlatforms(t *testing.T) {
	client := tests.New(t)

	client.Command("ronda:project:create --org=Acme --project=Shop --platform=cobol").AssertFailed()
	client.AssertDatabaseCount("projects", 0)
}
