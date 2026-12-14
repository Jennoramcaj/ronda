package feature_test

import (
	"net/url"
	"testing"
	"time"

	"app/telemetry"
)

// A signed-in user's requests are filtered from the raw transactions, with
// the same measures as the aggregates; the users view and the dashboard list
// the user with its requests and exceptions.
func TestUserFilterUsersViewAndDashboard(t *testing.T) {
	w := newPerfWorld(t)
	c, p := w.client, w.project.ID
	now := c.Now()
	for _, ago := range []time.Duration{2 * time.Minute, 20 * time.Minute, 4 * time.Hour} {
		storeTrace(t, c, p, "user-context", now.Add(-ago), "production", "0.5")
	}
	storeEvent(t, c, p, "php/user", now.Add(-10*time.Minute), "production")

	q := url.Values{"period": {"24h"}, "user": {"42"}}
	page := w.as.Get(w.base + "/requests?" + q.Encode()).AssertOK().AssertInertia("performance/Requests")
	r := page.Prop[telemetry.Range]("range")
	raw := ` from transactions where project_id = ? and op = 'http.server' and "user"->>'id' = '42' and ts >= ? and ts < ?`
	overview := page.Prop[telemetry.Stats]("overview")
	near(t, "user requests", overview.Count, rawFloat(t, c, `select sum(1 / sample_rate)`+raw, p, r.Start, r.End))
	near(t, "user requests", overview.Count, 6)
	within(t, "user p95", overview.P95, rawValues(t, c, `select duration_ms`+raw, p, r.Start, r.End), 0.95)
	var charted float64
	for _, pt := range page.Prop[[]telemetry.StatPoint]("series") {
		charted += pt.Count
	}
	near(t, "charted user requests", charted, 6)
	routes := page.Prop[[]telemetry.RouteRow]("routes")
	if len(routes) != 1 || routes[0].Name != "/scenarios/user-context" || routes[0].StatusOK+routes[0].Status4xx+routes[0].Status5xx != routes[0].Count {
		t.Errorf("user routes = %+v", routes)
	}
	if users := page.Prop[[]telemetry.UserRow]("users"); len(users) != 1 || users[0].ID != "42" {
		t.Errorf("user options = %+v", users)
	}

	// The search narrows the routes; without a user, every route is there.
	page = w.as.Get(w.base + "/requests?period=24h&query=" + url.QueryEscape("user-ctx%")).AssertOK()
	if routes := page.Prop[[]telemetry.RouteRow]("routes"); len(routes) != 0 {
		t.Errorf("a %% is a literal: %+v", routes)
	}
	page = w.as.Get(w.base + "/requests?period=24h&query=USER-CONTEXT").AssertOK()
	if routes := page.Prop[[]telemetry.RouteRow]("routes"); len(routes) != 1 {
		t.Errorf("search routes = %+v", routes)
	}

	page = w.as.Get(w.base + "/users?period=24h").AssertOK().AssertInertia("users/Index")
	users := page.Prop[[]telemetry.UserRow]("users")
	if len(users) != 1 || users[0].ID != "42" || users[0].Name != "sandbox-user" || users[0].Email != "sandbox-user@example.com" ||
		users[0].Requests != 6 || users[0].Exceptions != 1 {
		t.Errorf("users = %+v", users)
	}
	if total := page.Prop[int64]("total"); total != 1 {
		t.Errorf("total users = %d", total)
	}
	var authenticated, guests float64
	for _, pt := range page.Prop[[]telemetry.UserPoint]("activity") {
		authenticated += pt.Authenticated
		guests += pt.Guests
	}
	near(t, "authenticated requests", authenticated, 6)
	near(t, "guest requests", guests, rawFloat(t, c, `select sum(1 / sample_rate) from transactions where project_id = ?
		and op = 'http.server' and "user" is null and ts >= ? and ts < ?`, p, r.Start, r.End))

	page = w.as.Get(w.base + "/dashboard?period=24h").AssertOK().AssertInertia("projects/Dashboard")
	if impacted := page.Prop[[]telemetry.UserRow]("impacted_users"); len(impacted) != 1 || impacted[0].Exceptions != 1 {
		t.Errorf("impacted users = %+v", impacted)
	}
	if issues := page.Prop[[]telemetry.TopIssue]("issues"); len(issues) != 1 || issues[0].Users != 1 {
		t.Errorf("issues = %+v", issues)
	}
	if routes := page.Prop[[]telemetry.RouteRow]("routes"); len(routes) == 0 || len(routes) > 5 {
		t.Errorf("%d dashboard routes", len(routes))
	}

	// A search that matches no one finds no one.
	other := w.as.Get("/orgs/acme/projects/shop/users?period=24h&query=nobody").AssertOK()
	if users := other.Prop[[]telemetry.UserRow]("users"); len(users) != 0 {
		t.Errorf("search nobody = %+v", users)
	}
}

func TestQueriesOverviewAndSearch(t *testing.T) {
	w := newPerfWorld(t)
	page := w.as.Get(w.base + "/queries?period=24h").AssertOK()
	all := page.Prop[[]telemetry.SpanGroup]("queries")
	overview := page.Prop[telemetry.Stats]("overview")
	var calls float64
	for _, g := range all {
		calls += g.Count
	}
	near(t, "query calls", overview.Count, calls)

	page = w.as.Get(w.base + "/queries?period=24h&query=" + url.QueryEscape(all[0].Description[:12])).AssertOK()
	found := page.Prop[[]telemetry.SpanGroup]("queries")
	if len(found) == 0 || len(found) >= len(all) && len(all) > 1 {
		t.Errorf("search %q: %d of %d", all[0].Description[:12], len(found), len(all))
	}
	for _, g := range found {
		if g.GroupHash == all[0].GroupHash {
			return
		}
	}
	t.Errorf("search lost %s", all[0].GroupHash)
}
