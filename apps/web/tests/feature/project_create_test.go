package feature_test

import (
	"testing"

	"go.laravel.com/db"

	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestProjectCreatePrintsADSNAndReusesTheProject(t *testing.T) {
	client := tests.New(t)
	client.Create(factories.User, func(u *models.User) { u.Email = "owner@example.com" })

	client.Command("ronda:project:create --org=Acme --owner=owner@example.com --project=Shop --platform=laravel --ingest-url=https://ingest.example.com").
		AssertSuccessful().
		AssertOutputContains("@ingest.example.com/")
	client.Command("ronda:project:create --org=Acme --project=Shop --platform=laravel").AssertSuccessful()

	client.AssertDatabaseCount("organizations", 1)
	client.AssertDatabaseHas("organization_user", db.Values{"role": "owner"})
	client.AssertDatabaseHas("projects", db.Values{"slug": "shop", "platform": "laravel"})
	client.AssertDatabaseCount("projects", 1)
	client.AssertDatabaseCount("project_keys", 2)
}

func TestProjectCreateNeedsAnOwnerForANewOrganization(t *testing.T) {
	client := tests.New(t)

	client.Command("ronda:project:create --org=Acme --project=Shop").AssertFailed()
	client.Command("ronda:project:create --org=Acme --owner=nobody@example.com --project=Shop").AssertFailed()
	client.AssertDatabaseCount("organizations", 0)
}

func TestProjectCreateAddsAllowedOrigins(t *testing.T) {
	client := tests.New(t)
	client.Create(factories.User, func(u *models.User) { u.Email = "owner@example.com" })

	client.Command("ronda:project:create --org=Acme --owner=owner@example.com --project=Web --platform=javascript --origins=https://shop.example.com").AssertSuccessful()
	client.Command("ronda:project:create --org=Acme --project=Web --platform=javascript --origins=https://shop.example.com,http://127.0.0.1:4173").AssertSuccessful()
	client.Command("ronda:project:create --org=Acme --project=Web --origins=https://shop.example.com/path").AssertFailed()

	origins, err := db.SelectOne[string](client.Context(), "select array_to_string(allowed_origins, ',') from projects")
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
