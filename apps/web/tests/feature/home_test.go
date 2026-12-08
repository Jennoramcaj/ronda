package feature_test

import (
	"testing"

	"app/database/factories"
	"app/models"
	"app/tests"
)

func TestGuestsAreSentToTheLoginPage(t *testing.T) {
	client := tests.New(t)

	client.Get("/").AssertRedirect("/login")
}

func TestHomeStartsTheOnboarding(t *testing.T) {
	client := tests.New(t)
	admin := client.Create(factories.User, func(u *models.User) { u.IsAdmin = true })
	user := client.Create(factories.User)

	client.ActingAs(&admin).Get("/").AssertRedirect("/organizations/create")
	client.ActingAs(&user).Get("/").AssertOK().AssertInertia("Home")

	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	client.ActingAs(&owner).Get("/").AssertRedirect("/orgs/acme/projects/create")
}

func TestHomeReturnsToTheLastProject(t *testing.T) {
	client := tests.New(t)
	acme := organization(t, client, "Acme")
	beta := organization(t, client, "Beta")
	user := member(t, client, &acme, models.Member)
	member(t, client, &beta, models.Owner)
	addMember(t, client, &beta, &user, models.Member)
	project(t, client, &acme, "Shop")
	project(t, client, &beta, "Api")
	as := client.ActingAs(&user)

	as.Get("/").AssertRedirect("/orgs/acme/projects")
	as.Get("/orgs/beta/projects/api").AssertOK()
	as.Get("/").AssertRedirect("/orgs/beta/projects/api")
	as.Get("/orgs/acme/members").AssertOK()
	as.Get("/").AssertRedirect("/orgs/acme/projects")
}
