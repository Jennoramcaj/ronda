package feature_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
	"app/telemetry"
	"app/tests"
)

func TestIssuePageShowsTheLatestEventAndNavigates(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	now := client.Now()
	first := storeEvent(t, client, p.ID, "php/user", now.Add(-3*time.Hour), "production")
	middle := storeEvent(t, client, p.ID, "php/user", now.Add(-2*time.Hour), "staging")
	last := storeEvent(t, client, p.ID, "php/user", now.Add(-time.Hour), "production")
	as := client.ActingAs(&user)
	url := fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", first.IssueID)

	page := as.Get(url).AssertOK().AssertInertia("issues/Show").
		AssertProp("issue.title", "DomainException: Sandbox exception with user").
		AssertProp("event.event_id", last.EventID).
		AssertProp("event.exceptions.0.handled", true).
		AssertProp("event.user.0", map[string]string{"key": "email", "value": "sandbox-user@example.com"}).
		AssertProp("neighbors.first", first.EventID).
		AssertProp("neighbors.previous", middle.EventID).
		AssertProp("neighbors.next", "").
		AssertProp("environments.0.environment", "production").
		AssertProp("environments.0.times_seen", 2).
		AssertProp("chartPeriod", "24h").
		AssertDeferred("chart", "affectedUsers").
		AssertPropMissing("issue.fingerprint").
		AssertPropMissing("event.payload").
		AssertPropMissing("event.modules")
	day := page.LoadDeferredProps().AssertProp("affectedUsers", 1).AssertProp("chart.22.n", 1).Prop[[]telemetry.Point]("chart")
	if len(day) != 24 || total(day) != 3 {
		t.Errorf("24 hours: %d buckets, %d events, want 24 and 3", len(day), total(day))
	}

	as.Get(url+"/events/"+middle.EventID).AssertOK().
		AssertProp("event.event_id", middle.EventID).
		AssertProp("neighbors.previous", first.EventID).
		AssertProp("neighbors.next", last.EventID)
	// The id without dashes, as SDKs write it, is the same event.
	as.Get(url+"/events/"+strings.ReplaceAll(middle.EventID, "-", "")).AssertOK().AssertProp("event.event_id", middle.EventID)

	month := as.Get(url+"?chart=30d").AssertOK().AssertProp("chartPeriod", "30d").LoadDeferredProps().Prop[[]telemetry.Point]("chart")
	if len(month) != 30 || total(month) != 3 {
		t.Errorf("30 days: %d buckets, %d events, want 30 and 3", len(month), total(month))
	}
	as.Get(url+"?chart=1y").AssertOK().AssertProp("chartPeriod", "24h")
}

func TestIssuePageFindsEverythingThroughItsParents(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	shop := project(t, client, &org, "Shop")
	project(t, client, &org, "Admin")
	now := client.Now()
	a := storeEvent(t, client, shop.ID, "php/unhandled", now, "")
	b := storeEvent(t, client, shop.ID, "php/captured", now, "")
	as := client.ActingAs(&user)

	// An issue of Shop through the URL of another project.
	as.Get(fmt.Sprintf("/orgs/acme/projects/admin/issues/%d", a.IssueID)).AssertNotFound()
	// An event of another issue, a missing event, and ids that are not uuids.
	base := fmt.Sprintf("/orgs/acme/projects/shop/issues/%d/events/", a.IssueID)
	as.Get(base + b.EventID).AssertNotFound()
	as.Get(base + "00000000-0000-0000-0000-000000000000").AssertNotFound()
	as.Get(base + "nope").AssertNotFound()
	as.Get(base + "'%20or%201=1").AssertNotFound()
	as.Get("/orgs/acme/projects/shop/issues/abc").AssertNotFound()
	as.Get("/orgs/acme/projects/shop/issues/99999999").AssertNotFound()
}

func TestIssueWithoutEventsStillShows(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	a := storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "")
	db.Exec(client.Context(), `delete from events where project_id = ?`, p.ID)

	client.ActingAs(&user).Get(fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", a.IssueID)).AssertOK().
		AssertProp("event", nil).AssertProp("neighbors", nil)
}

func TestIssueAssignmentAndHistory(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	user := member(t, client, &org, models.Member)
	beta := organization(t, client, "Beta")
	stranger := member(t, client, &beta, models.Owner)
	p := project(t, client, &org, "Shop")
	a := storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "")
	url := fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", a.IssueID)
	as := client.ActingAs(&user).WithHeader("Referer", "http://example.com"+url)

	as.PutJSON(url+"/assignee", map[string]any{"assignee_id": stranger.ID}).AssertInvalid("assignee_id")
	as.PutJSON(url+"/assignee", map[string]any{"assignee_id": 99999999}).AssertInvalid("assignee_id")
	client.AssertDatabaseHas("issues", db.Values{"id": a.IssueID, "assignee_id": nil})

	as.Put(url+"/assignee", form("assignee_id", fmt.Sprint(owner.ID))).AssertRedirect(url)
	client.AssertDatabaseHas("issues", db.Values{"id": a.IssueID, "assignee_id": owner.ID})
	as.Put(url+"/assignee", form("assignee_id", "")).AssertRedirect(url)
	client.AssertDatabaseHas("issues", db.Values{"id": a.IssueID, "assignee_id": nil})
	as.PutJSON("/orgs/acme/projects/shop/issues", map[string]any{"ids": []int64{a.IssueID}, "status": "resolved"})

	page := as.Get(url).AssertOK()
	page.AssertProp("history.0.action", "assigned").AssertProp("history.0.data.assignee_name", owner.Name).
		AssertProp("history.0.user_name", user.Name).
		AssertProp("history.1.data.assignee_id", nil).
		AssertProp("history.2.action", "resolved").
		AssertProp("issue.status", "resolved").
		AssertPropMissing("history.0.user_email")

	// Someone who leaves the organization gives back their issues.
	as.Put(url+"/assignee", form("assignee_id", fmt.Sprint(user.ID)))
	client.AssertDatabaseHas("issues", db.Values{"id": a.IssueID, "assignee_id": user.ID})
	confirmed(client.NewBrowser(), &owner).Delete(fmt.Sprintf("/orgs/acme/members/%d", user.ID))
	client.AssertDatabaseHas("issues", db.Values{"id": a.IssueID, "assignee_id": nil})
}

func total(points []telemetry.Point) (n int64) {
	for _, p := range points {
		n += p.N
	}
	return n
}
