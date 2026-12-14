package feature_test

import (
	"errors"
	"fmt"
	"regexp"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/actions"
	"app/handlers/apikeys"
	"app/models"
	"app/tests"
)

func apiKey(t *testing.T, client *laraveltest.Client, user *models.User, permission models.APIPermission, orgs ...int64) (string, models.APIKey) {
	t.Helper()
	token, key, err := actions.CreateAPIKey(client.Context(), user, actions.NewAPIKey{
		Name: "Laptop", Permission: permission, Organizations: orgs, Days: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	return token, key
}

var keyShape = regexp.MustCompile(`^ronda_[0-9A-Za-z]{43}$`)

func TestAnAPIKeyIsShownOnceAndStoredAsItsHash(t *testing.T) {
	client := tests.New(t)
	client.FreezeSecond()
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)

	// Creating a key needs the password confirmed recently.
	client.ActingAs(&user).Post("/settings/api-keys", form("name", "Laptop", "permission", "read", "expires_in_days", "90")).
		AssertRedirect("/").AssertFlash("confirmPassword", true)
	client.AssertDatabaseMissing("api_keys", db.Values{"user_id": user.ID})

	as := confirmed(client, &user)
	as.Post("/settings/api-keys", form("name", "Laptop", "permission", "read", "expires_in_days", "7")).AssertInvalid("expires_in_days")
	as.Post("/settings/api-keys", form("name", "Laptop", "permission", "admin", "expires_in_days", "30")).AssertInvalid("permission")
	res := as.Post("/settings/api-keys", form("name", "Laptop", "permission", "read_write", "expires_in_days", "90")).
		AssertRedirect("/settings/api-keys")
	created := res.Flash[apikeys.Created]("apiKey")
	if !keyShape.MatchString(created.Token) || created.Name != "Laptop" {
		t.Fatalf("created = %+v", created)
	}
	client.AssertDatabaseHas("api_keys", db.Values{
		"user_id": user.ID, "name": "Laptop", "permission": "read_write", "all_organizations": true,
		"token_hash": actions.HashAPIKey(created.Token), "expires_at": client.Now().Add(90 * 24 * time.Hour),
	})
	var stored int
	if err := db.SelectOneInto(client.Context(), &stored, `select count(*) from api_keys where token_hash = ? or name = ?`, created.Token, created.Token); err != nil || stored != 0 {
		t.Fatalf("the token itself is in the database: %d, %v", stored, err)
	}

	// The page never shows it again, and lists the key without its hash.
	page := as.Get("/settings/api-keys").AssertOK().AssertFlashMissing("apiKey")
	keys := page.Prop[[]map[string]any]("keys")
	if len(keys) != 1 || keys[0]["token_hash"] != nil || keys[0]["name"] != "Laptop" {
		t.Fatalf("keys = %v", keys)
	}
}

func TestAnAPIKeyListsOnlyTheUsersOrganizations(t *testing.T) {
	client := tests.New(t)
	acme := organization(t, client, "Acme")
	beta := organization(t, client, "Beta")
	user := member(t, client, &acme, models.Member)
	as := confirmed(client, &user)

	as.Post("/settings/api-keys", form("name", "K", "permission", "read", "expires_in_days", "30", "organizations[]", fmt.Sprint(beta.ID))).
		AssertInvalid("organizations")
	as.Post("/settings/api-keys", form("name", "K", "permission", "read", "expires_in_days", "30", "organizations[]", fmt.Sprint(acme.ID))).
		AssertValid()
	client.AssertDatabaseHas("api_keys", db.Values{"user_id": user.ID, "all_organizations": false})
	client.AssertDatabaseHas("api_key_organizations", db.Values{"organization_id": acme.ID})
	client.AssertDatabaseMissing("api_key_organizations", db.Values{"organization_id": beta.ID})
}

func TestAUserHasAtMostTwentyActiveAPIKeys(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	var first models.APIKey
	for i := range actions.MaxActiveAPIKeys {
		_, key := apiKey(t, client, &user, models.APIRead)
		if i == 0 {
			first = key
		}
	}
	as := confirmed(client, &user)
	newKey := form("name", "One more", "permission", "read", "expires_in_days", "30")
	as.Post("/settings/api-keys", newKey).AssertInvalid("name")

	// A revoked key leaves room, and so does an expired one.
	as.Delete(fmt.Sprintf("/settings/api-keys/%d", first.ID)).AssertRedirect("/settings/api-keys")
	as.Post("/settings/api-keys", newKey).AssertValid()
	as.Post("/settings/api-keys", newKey).AssertInvalid("name")
	client.Travel(31 * 24 * time.Hour)
	as = confirmed(client, &user)
	as.Post("/settings/api-keys", newKey).AssertValid()
}

func TestRevokingAnAPIKeyStopsItAtOnce(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	other := member(t, client, &org, models.Owner)
	token, key := apiKey(t, client, &user, models.APIRead)

	access, err := actions.AuthenticateAPIKey(client.Context(), token)
	if err != nil || access.User.ID != user.ID || len(access.Organizations) != 1 {
		t.Fatalf("access = %+v, %v", access, err)
	}
	// Someone else's key is not found, even for an owner of the organization.
	client.ActingAs(&other).Delete(fmt.Sprintf("/settings/api-keys/%d", key.ID)).AssertNotFound()
	client.ActingAs(&user).Delete(fmt.Sprintf("/settings/api-keys/%d", key.ID)).AssertRedirect("/settings/api-keys").
		AssertFlash("status", "Key revoked.")
	if _, err := actions.AuthenticateAPIKey(client.Context(), token); !errors.Is(err, actions.ErrInvalidAPIKey) {
		t.Fatalf("a revoked key authenticates: %v", err)
	}
	client.ActingAs(&user).Delete(fmt.Sprintf("/settings/api-keys/%d", key.ID)).AssertNotFound()

	// An expired key, like a revoked one.
	expiring, _ := apiKey(t, client, &user, models.APIRead)
	client.Travel(30*24*time.Hour + time.Second)
	if _, err := actions.AuthenticateAPIKey(client.Context(), expiring); !errors.Is(err, actions.ErrInvalidAPIKey) {
		t.Fatalf("an expired key authenticates: %v", err)
	}
}

func TestTheInstanceAdminSeesAndRevokesEveryAPIKey(t *testing.T) {
	client := tests.New(t)
	admin := instanceAdmin(t, client)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	token, key := apiKey(t, client, &user, models.APIReadWrite, org.ID)

	page := client.ActingAs(&admin).Get("/admin/api-keys").AssertOK()
	keys := page.Prop[[]actions.APIKeyRow]("keys")
	if len(keys) != 1 || keys[0].UserEmail != user.Email || keys[0].Organizations.V[0] != "Acme" || keys[0].TokenHash != "" {
		t.Fatalf("keys = %+v", keys)
	}
	client.ActingAs(&admin).Delete(fmt.Sprintf("/admin/api-keys/%d", key.ID)).AssertRedirect("/admin/api-keys").AssertFlash("status", "Key revoked.")
	if _, err := actions.AuthenticateAPIKey(client.Context(), token); !errors.Is(err, actions.ErrInvalidAPIKey) {
		t.Fatalf("a revoked key authenticates: %v", err)
	}
}

func TestTheWorkerKeepsThirtyDaysOfAPICalls(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	_, key := apiKey(t, client, &user, models.APIRead)
	if err := actions.LogAPIKeyCall(client.Context(), key.ID, "list_projects", 0, "ok", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	client.Travel(29 * 24 * time.Hour)
	if err := actions.LogAPIKeyCall(client.Context(), key.ID, "list_issues", 0, "ok", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	client.Travel(2 * 24 * time.Hour)
	if err := client.Tick("api.prune"); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseMissing("api_key_calls", db.Values{"tool": "list_projects"})
	client.AssertDatabaseHas("api_key_calls", db.Values{"tool": "list_issues"})
}
