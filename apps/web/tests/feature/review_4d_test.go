package feature_test

import (
	"fmt"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/mailtest"

	"app/models"
	"app/tests"
)

// docs/security-review.md, 4D: L1, L2, I1.

func TestIssueChangesAreLimitedPerUser(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	issue := manyIssues(t, client, p.ID, 1)[0]
	as := client.ActingAs(&user).WithHeader("Referer", "http://example.com/orgs/acme/projects/shop")
	status := func(s string) {
		as.PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": []int64{issue}, "status": s})
	}

	for i := range 30 {
		status([]string{"resolved", "unresolved"}[i%2])
	}
	as.PutJSON("/orgs/acme/projects/shop/issues/assignee", map[string]any{"ids": []int64{issue}, "assignee_id": user.ID}).
		AssertRedirect("/orgs/acme/projects/shop").AssertFlash("status", "Too many changes to issues: try again in a minute.")
	status("resolved")
	client.AssertDatabaseHas("issues", db.Values{"id": issue, "status": "unresolved", "assignee_id": nil})
	client.AssertDatabaseCount("issue_activity", 30)
}

func TestInvitationsAreLimitedPerUser(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	for i := range 20 {
		invite(t, client, &owner, fmt.Sprintf("person%d@example.com", i), "member")
	}
	client.ActingAs(&owner).Post("/orgs/acme/invitations", form("email", "one-more@example.com", "role", "member")).
		AssertInvalid("email")
	client.AssertDatabaseMissing("invitations", db.Values{"email": "one-more@example.com"})
}

func TestOnlyUsersActivityCarriesData(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	p := project(t, client, &org, "Shop")
	issue := manyIssues(t, client, p.ID, 1)[0]
	// What ingest may write: its own kinds, without data.
	if _, err := db.Exec(client.Context(), `insert into issue_activity (issue_id, kind) values (?, 'new'), (?, 'regressed')`, issue, issue); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(client.Context(), `insert into issue_activity (issue_id, kind) values (?, 'resolved')`, issue); err == nil {
		t.Error("a status change without data, as ingest could write it, was accepted")
	}
}
