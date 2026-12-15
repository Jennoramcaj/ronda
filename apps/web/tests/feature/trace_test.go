package feature_test

import (
	"fmt"
	"net/url"
	"slices"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/models"
	"app/telemetry"
	"app/tests"
)

// joinTrace moves a stored transaction and its spans into another trace.
func joinTrace(t *testing.T, client *laraveltest.Client, s storedTrace, traceID string) {
	t.Helper()
	for _, table := range []string{"transactions", "spans"} {
		if _, err := db.Exec(client.Context(), `update `+table+` set trace_id = ?::uuid where segment_id = ?`, traceID, s.SegmentID); err != nil {
			t.Fatal(err)
		}
	}
}

// A trace that crosses into another organization shows nothing of it, not
// even its spans in the counts; one that exists only there is 404.
func TestTraceStaysInsideItsOrganization(t *testing.T) {
	client := tests.New(t)
	acme := organization(t, client, "Acme")
	beta := organization(t, client, "Beta")
	user := member(t, client, &acme, models.Member)
	outsider := member(t, client, &beta, models.Owner)
	shop := project(t, client, &acme, "Shop")
	web := project(t, client, &acme, "Web")
	api := project(t, client, &beta, "Api")
	now := client.Now()

	front := storeTrace(t, client, web.ID, "http-client", now, "production", "1")
	back := storeTrace(t, client, shop.ID, "queries", now, "production", "1")
	foreign := storeTrace(t, client, api.ID, "n-plus-one", now, "production", "1")
	joinTrace(t, client, back, front.TraceID)
	joinTrace(t, client, foreign, front.TraceID)
	id := front.TraceID

	trace := client.ActingAs(&user).Get("/orgs/acme/traces/" + id).AssertOK().AssertInertia("traces/Show").Prop[telemetry.TraceView]("trace")
	names := []string{}
	for _, p := range trace.Projects {
		names = append(names, p.Name)
	}
	slices.Sort(names)
	if fmt.Sprint(names) != "[Shop Web]" || trace.Spans != len(front.Tx.Spans)+len(back.Tx.Spans) {
		t.Errorf("acme sees %v and %d spans, want [Shop Web] and %d", names, trace.Spans, len(front.Tx.Spans)+len(back.Tx.Spans))
	}
	for _, r := range trace.Rows {
		if r.ProjectID == api.ID {
			t.Fatalf("a row of beta's project: %+v", r)
		}
	}
	other := client.ActingAs(&outsider).Get("/orgs/beta/traces/" + id).AssertOK().Prop[telemetry.TraceView]("trace")
	if len(other.Projects) != 1 || other.Projects[0].ID != api.ID || other.Spans != len(foreign.Tx.Spans) {
		t.Errorf("beta sees %+v and %d spans", other.Projects, other.Spans)
	}

	// Only in beta: 404 for acme, like a missing one.
	only := storeTrace(t, client, api.ID, "cache", now, "production", "1")
	client.ActingAs(&user).Get("/orgs/acme/traces/" + only.TraceID).AssertNotFound()
	client.ActingAs(&user).Get("/orgs/acme/traces/00000000000000000000000000000000").AssertNotFound()
	client.ActingAs(&user).Get("/orgs/acme/traces/not-a-trace").AssertNotFound()
	client.ActingAs(&user).Get("/orgs/beta/traces/" + id).AssertNotFound()

	// The time hint: ± 1 hour around it.
	at := func(ts time.Time) string { return url.Values{"ts": {fmt.Sprint(ts.Unix())}}.Encode() }
	client.ActingAs(&user).Get("/orgs/acme/traces/" + id + "?" + at(now.Add(-30*time.Minute))).AssertOK()
	client.ActingAs(&user).Get("/orgs/acme/traces/" + id + "?" + at(now.Add(-3*time.Hour))).AssertNotFound()
	client.ActingAs(&user).Get("/orgs/acme/traces/" + id + "?ts=nonsense").AssertOK()
}

// An event links to its trace when the trace has a transaction, and a route
// lists the issues of its events.
func TestTraceLinksFromEventsAndRoutes(t *testing.T) {
	client := tests.New(t)
	acme := organization(t, client, "Acme")
	user := member(t, client, &acme, models.Member)
	shop := project(t, client, &acme, "Shop")
	as := client.ActingAs(&user)

	stored := storeEvent(t, client, shop.ID, "php/unhandled", client.Now(), "production")
	issue := fmt.Sprintf("/orgs/acme/projects/shop/issues/%d", stored.IssueID)
	if got := as.Get(issue).AssertOK().Prop[any]("traceUrl"); got != nil {
		t.Errorf("a trace without transactions: traceUrl %v", got)
	}

	tx := storeTrace(t, client, shop.ID, "unhandled-exception", client.Now(), "production", "1")
	traceID, err := db.SelectOne[string](client.Context(), `select replace(trace_id::text, '-', '') from events where project_id = ?`, shop.ID)
	if err != nil {
		t.Fatal(err)
	}
	joinTrace(t, client, tx, traceID)
	link := as.Get(issue).AssertOK().Prop[string]("traceUrl")
	// Inside the issue's project, so the page keeps the project's navigation.
	if want := fmt.Sprintf("/orgs/acme/projects/shop/traces/%s?ts=", traceID); len(link) < len(want) || link[:len(want)] != want {
		t.Errorf("traceUrl %q, want %s<ts>", link, want)
	}
	trace := as.Get(link).AssertOK().AssertProp("currentProject.slug", "shop").Prop[telemetry.TraceView]("trace")
	if trace.Errors != 1 {
		t.Errorf("the trace of the event shows %d errors, want 1", trace.Errors)
	}

	route := url.Values{"period": {"24h"}, "method": {"GET"}, "name": {"/scenarios/unhandled-exception"}}
	issues := as.Get("/orgs/acme/projects/shop/requests/route?" + route.Encode()).AssertOK().Prop[[]telemetry.RouteIssue]("issues")
	if len(issues) != 1 || issues[0].IssueID != stored.IssueID || issues[0].Events != 1 {
		t.Errorf("issues on the route: %+v", issues)
	}
}
