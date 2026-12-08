package feature_test

import (
	"encoding/base32"
	"net/url"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/actions"
	"app/database/factories"
	"app/models"
	"app/totp"
)

// withTwoFactor turns on two-factor authentication for user and returns
// its secret and recovery codes.
func withTwoFactor(t *testing.T, client *laraveltest.Client, user *models.User) (string, []string) {
	t.Helper()
	ctx := client.Context()
	secret, err := actions.StartTwoFactor(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	*user = reload(t, client, user.ID)
	codes, ok, err := actions.ConfirmTwoFactor(ctx, user, codeAt(t, secret, client, -1))
	if err != nil || !ok {
		t.Fatalf("ConfirmTwoFactor = %v, %v", ok, err)
	}
	*user = reload(t, client, user.ID)
	return secret, codes
}

// codeAt is the TOTP code of secret steps away from the application's now.
func codeAt(t *testing.T, secret string, client *laraveltest.Client, steps int64) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	return totp.Code(key, totp.Counter(client.Now())+steps)
}

func reload(t *testing.T, client *laraveltest.Client, id int64) models.User {
	t.Helper()
	user, err := model.Find[models.User](client.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return user
}

// member creates a user with role in org; owners and admins get 2FA, as they must.
func member(t *testing.T, client *laraveltest.Client, org *models.Organization, role models.Role) models.User {
	t.Helper()
	user := client.Create(factories.User)
	if role == models.Owner || role == models.Admin {
		withTwoFactor(t, client, &user)
	}
	addMember(t, client, org, &user, role)
	return reload(t, client, user.ID)
}

func addMember(t *testing.T, client *laraveltest.Client, org *models.Organization, user *models.User, role models.Role) {
	t.Helper()
	if _, err := db.Exec(client.Context(), `insert into organization_user (organization_id, user_id, role, created_at, updated_at)
		values (?, ?, ?, now(), now())`, org.ID, user.ID, role); err != nil {
		t.Fatal(err)
	}
}

func organization(t *testing.T, client *laraveltest.Client, name string) models.Organization {
	t.Helper()
	org := models.Organization{Name: name, Slug: actions.Slug(name)}
	if err := model.Create(client.Context(), &org); err != nil {
		t.Fatal(err)
	}
	return org
}

func project(t *testing.T, client *laraveltest.Client, org *models.Organization, name string) models.Project {
	t.Helper()
	p, err := actions.CreateProject(client.Context(), org, name, models.Laravel)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func form(pairs ...string) url.Values {
	values := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		values.Add(pairs[i], pairs[i+1])
	}
	return values
}

const strongPassword = "correct horse battery"

func login(client *laraveltest.Client, email string) *laraveltest.Client {
	client.Post("/login", form("email", email, "password", "password"))
	return client
}
