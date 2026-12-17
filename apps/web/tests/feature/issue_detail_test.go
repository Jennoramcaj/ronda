package feature_test

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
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
		AssertProp("event.versions.0", map[string]string{"key": "Laravel", "value": "13.45.0"}).
		AssertDeferred("chart", "affectedUsers", "occurrences").
		AssertPropMissing("issue.fingerprint").
		AssertPropMissing("event.payload").
		AssertPropMissing("event.modules")
	day := page.LoadDeferredProps().AssertProp("affectedUsers", 1).AssertProp("chart.22.n", 1).
		// Occurrences: newest first, a request with its route and user, never the payload.
		AssertProp("occurrences.0.event_id", last.EventID).
		AssertProp("occurrences.0.kind", "request").
		AssertProp("occurrences.0.method", "GET").
		AssertProp("occurrences.0.source", "/scenarios/user-context").
		AssertProp("occurrences.0.user", "sandbox-user").
		AssertProp("occurrences.2.event_id", first.EventID).
		AssertPropMissing("occurrences.3").
		AssertPropMissing("occurrences.0.payload").
		Prop[[]telemetry.Point]("chart")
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

func TestIssueOccurrencesNameTheirJobOrCommand(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	job := storeEvent(t, client, p.ID, "php/job", client.Now(), "production")
	scheduler := storeEvent(t, client, p.ID, "php/scheduler", client.Now(), "production")
	as := client.ActingAs(&user)

	as.Get(fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", job.IssueID)).AssertOK().LoadDeferredProps().
		AssertProp("occurrences.0.kind", "job").
		AssertProp("occurrences.0.source", `App\Jobs\FlakyDigest`).
		AssertProp("occurrences.0.method", "")
	as.Get(fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", scheduler.IssueID)).AssertOK().LoadDeferredProps().
		AssertProp("occurrences.0.kind", "command").
		AssertProp("occurrences.0.source", "schedule:run")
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
		AssertProp("event", nil).AssertProp("eventKept", false).AssertProp("neighbors", nil)
}

func TestIssuePastTheRetentionShowsItsKeptEvent(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	a := storeEvent(t, client, p.ID, "php/unhandled", client.Now().Add(-time.Hour), "")
	keepLatestEvent(t, client.Context(), p.ID, a.IssueID)
	db.Exec(client.Context(), `delete from events where project_id = ?`, p.ID)
	page := fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", a.IssueID)
	as := client.ActingAs(&user)

	res := as.Get(page).AssertOK().AssertProp("eventKept", true).AssertProp("neighbors", nil).AssertProp("traceUrl", nil)
	if got := res.Prop[string]("event.event_id"); strings.ReplaceAll(got, "-", "") != strings.ReplaceAll(a.EventID, "-", "") {
		t.Errorf("kept event = %q, want %q", got, a.EventID)
	}
	if len(res.Prop[[]any]("event.exceptions")) == 0 {
		t.Error("the kept event has no exceptions")
	}
	// A selection on the chart shows its own events: none, not the kept one.
	from, to := client.Now().Add(-30*time.Minute).UTC().Format(time.RFC3339), client.Now().UTC().Format(time.RFC3339)
	as.Get(fmt.Sprintf("%s?chart=24h&from=%s&to=%s", page, from, to)).AssertOK().
		AssertProp("event", nil).AssertProp("eventKept", false)
}

// keepLatestEvent copies the issue's latest event into issue_last_events, as
// ingest does in the batch that stores it.
func keepLatestEvent(t *testing.T, ctx context.Context, projectID, issueID int64) {
	t.Helper()
	if _, err := db.Exec(ctx, `
		insert into issue_last_events (issue_id, project_id, event_id, ts, received_at, level, platform,
		                               environment, release, trace_id, payload)
		select i.id, e.project_id, e.event_id, e.ts, e.received_at, e.level, e.platform, e.environment, e.release, e.trace_id, e.payload
		from issues i join events e on e.project_id = i.project_id and e.fingerprint = i.fingerprint
		where i.project_id = ? and i.id = ? order by e.ts desc limit 1`, projectID, issueID); err != nil {
		t.Fatal(err)
	}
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

// jsonKeys are the JSON names of a struct's fields.
func jsonKeys(v any) []string {
	var keys []string
	t := reflect.TypeOf(v)
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case f.Anonymous && name == "": // embedded: its fields are the parent's
			keys = append(keys, jsonKeys(reflect.New(f.Type).Elem().Interface())...)
		case name != "-":
			keys = append(keys, name)
		}
	}
	slices.Sort(keys)
	return keys
}

func keysOf(m map[string]any) []string {
	keys := slices.Collect(maps.Keys(m))
	slices.Sort(keys)
	return keys
}

// The pages carry the event only as an EventView, and no secrets: no key,
// DSN, email, fingerprint or payload column.
func TestIssuePagesCarryOnlyTheirViews(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	colleague := member(t, client, &org, models.Admin)
	p := project(t, client, &org, "Shop")
	a := storeEvent(t, client, p.ID, "php/user", client.Now(), "production")
	as := client.ActingAs(&user)

	page := as.Get(fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", a.IssueID)).AssertOK()
	if got, want := keysOf(page.Prop[map[string]any]("event")), jsonKeys(telemetry.EventView{}); !slices.Equal(got, want) {
		t.Errorf("event keys:\n got %v\nwant %v", got, want)
	}
	if got, want := keysOf(page.Prop[map[string]any]("issue")), jsonKeys(models.Issue{}); !slices.Equal(got, want) {
		t.Errorf("issue keys:\n got %v\nwant %v", got, want)
	}
	if got := keysOf(page.Prop[map[string]any]("members.0")); !slices.Equal(got, []string{"id", "name"}) {
		t.Errorf("member keys: %v", got)
	}
	if got := keysOf(page.Prop[map[string]any]("project")); !slices.Equal(got, []string{"allowed_origins", "errors_per_minute", "id", "logs_per_minute", "n_plus_one_threshold", "name", "platform", "slug", "transactions_per_minute"}) {
		t.Errorf("project keys: %v", got)
	}

	list := as.Get("/orgs/acme/projects/shop").AssertOK().AssertPropMissing("dsn")
	if got, want := keysOf(list.Prop[map[string]any]("issues.data.0")), jsonKeys(telemetry.IssueRow{}); !slices.Equal(got, want) {
		t.Errorf("issue row keys:\n got %v\nwant %v", got, want)
	}
	for _, body := range []string{page.Body, list.Body} {
		for _, secret := range []string{a.Fingerprint, colleague.Email, `"payload"`, "public_key"} {
			if strings.Contains(body, secret) {
				t.Errorf("a page contains %q", secret)
			}
		}
	}
}
