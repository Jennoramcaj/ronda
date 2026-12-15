package feature_test

import (
	"fmt"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
	"app/telemetry"
	"app/tests"
)

func TestProjectPageWaitsForTheFirstEvent(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	project(t, client, &org, "Shop")

	client.ActingAs(&user).Get("/orgs/acme/projects/shop").AssertOK().
		AssertInertia("projects/Show").AssertProp("started", false).AssertPropMissing("issues")
}

func TestIssueListPage(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	now := client.Now()
	// At the start of the hour, so it is in the sparkline's last bucket whatever the time.
	newest := storeEvent(t, client, p.ID, "php/unhandled", now.Truncate(time.Hour), "production")
	storeEvent(t, client, p.ID, "vue/component", now.Add(-2*time.Hour), "")
	resolved := storeEvent(t, client, p.ID, "php/captured", now.Add(-time.Hour), "staging")
	db.Exec(client.Context(), `update issues set status = 'resolved' where id = ?`, resolved.IssueID)
	as := client.ActingAs(&user)

	page := as.Get("/orgs/acme/projects/shop").AssertOK().AssertProp("started", true).
		AssertProp("filters", telemetry.IssueFilter{Status: "unresolved", Period: "all", Sort: "last_seen"}).
		AssertProp("issues.data.0.title", unhandledTitle).
		AssertProp("issues.data.0.environments", []string{"production"}).
		AssertProp("issues.data.1.title", vueTitle).
		AssertPropMissing("issues.data.2").
		AssertPropMissing("issues.data.0.fingerprint").
		AssertProp("environments", []string{"", "production", "staging"}).
		AssertDeferred("sparklines").AssertPropMissing("sparklines").
		AssertProp("currentProject.unresolved", 2)
	page.LoadDeferredProps().AssertProp(fmt.Sprintf("sparklines.%d.23.n", newest.IssueID), 1)

	// Filters come from the query string; values outside the whitelists fall back to the defaults.
	as.Get("/orgs/acme/projects/shop?status=resolved").AssertOK().AssertProp("issues.data.0.title", capturedTitle)
	as.Get("/orgs/acme/projects/shop?environment=(none)").AssertOK().
		AssertProp("issues.data.0.title", vueTitle).AssertPropMissing("issues.data.1")
	as.Get("/orgs/acme/projects/shop?status=deleted&sort=title&period=1y&cursor=garbage").AssertOK().
		AssertProp("filters", telemetry.IssueFilter{Status: "unresolved", Period: "all", Sort: "last_seen"}).
		AssertProp("issues.data.0.title", unhandledTitle)
	as.Get("/orgs/acme/projects/shop?query=100%25_").AssertOK().AssertPropMissing("issues.data.0")

}

func TestIssueListCountsTheUsersOfEachIssue(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	now := client.Now()
	// The same user twice counts once; an event without a user counts for nobody.
	withUser := storeEvent(t, client, p.ID, "php/user", now.Add(-time.Minute), "production")
	storeEvent(t, client, p.ID, "php/user", now, "production")
	without := storeEvent(t, client, p.ID, "php/unhandled", now, "production")

	client.ActingAs(&user).Get("/orgs/acme/projects/shop").AssertOK().
		AssertDeferred("users").AssertPropMissing("users").
		LoadDeferredProps().
		AssertProp(fmt.Sprintf("users.%d", withUser.IssueID), 1).
		AssertProp(fmt.Sprintf("users.%d", without.IssueID), 0)
}

func TestIssueStatusChanges(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	other := project(t, client, &org, "Other")
	now := client.Now()
	a := storeEvent(t, client, p.ID, "php/unhandled", now, "")
	b := storeEvent(t, client, p.ID, "php/captured", now, "")
	foreign := storeEvent(t, client, other.ID, "php/unhandled", now, "")
	as := client.ActingAs(&user).WithHeader("Referer", "http://example.com/orgs/acme/projects/shop?status=all")
	ids := func(list ...int64) map[string]any { return map[string]any{"ids": list, "status": "resolved"} }

	// An issue of another project in the batch: nothing changes.
	as.PutJSON("/orgs/acme/projects/shop/issues", ids(a.IssueID, foreign.IssueID)).AssertNotFound()
	client.AssertDatabaseCount("issue_history", 0)
	client.AssertDatabaseMissing("issues", db.Values{"status": "resolved"})

	as.Put("/orgs/acme/projects/shop/issues", form("ids[]", fmt.Sprint(a.IssueID), "ids[]", fmt.Sprint(b.IssueID), "status", "resolved")).
		AssertRedirect("/orgs/acme/projects/shop?status=all")
	client.AssertDatabaseHas("issues", db.Values{"id": a.IssueID, "status": "resolved"})
	client.AssertDatabaseMissing("issues", db.Values{"id": a.IssueID, "resolved_at": nil})
	client.AssertDatabaseHas("issue_history", db.Values{"issue_id": b.IssueID, "user_id": user.ID, "action": "resolved"})

	// Again: no change, no history.
	as.PutJSON("/orgs/acme/projects/shop/issues", ids(a.IssueID)).AssertRedirect("/orgs/acme/projects/shop?status=all")
	client.AssertDatabaseCount("issue_history", 2)

	as.PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": []int64{a.IssueID}, "status": "ignored"})
	client.AssertDatabaseHas("issues", db.Values{"id": a.IssueID, "status": "ignored", "resolved_at": nil})
	as.PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": []int64{a.IssueID}, "status": "unresolved"})
	client.AssertDatabaseHas("issue_history", db.Values{"issue_id": a.IssueID, "action": "reopened"})

	as.PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": []int64{}, "status": "resolved"}).AssertInvalid("ids")
	as.PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": []int64{a.IssueID}, "status": "deleted"}).AssertInvalid("status")
	// The issues of the URL's project only, even through another project of the same organization.
	client.ActingAs(&user).PutJSON("/orgs/acme/projects/other/issues", ids(a.IssueID)).AssertNotFound()
	client.AssertDatabaseHas("issues", db.Values{"id": foreign.IssueID, "status": "unresolved"})
}

func TestOrganizationPageCountsIssuesAndEvents(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	project(t, client, &org, "Quiet")
	storeEvent(t, client, p.ID, "php/unhandled", client.Now().Add(-time.Hour), "")
	storeEvent(t, client, p.ID, "php/unhandled", client.Now().Add(-48*time.Hour), "")

	client.ActingAs(&user).Get("/orgs/acme/projects").AssertOK().AssertDeferred("stats").LoadDeferredProps().
		AssertProp("stats", []telemetry.ProjectStats{{ProjectID: p.ID, Unresolved: 1, Events24h: 1}, {ProjectID: p.ID + 1, Unresolved: 0, Events24h: 0}})
}
