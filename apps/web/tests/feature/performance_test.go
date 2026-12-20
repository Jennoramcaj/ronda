package feature_test

import (
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/models"
	"app/telemetry"
	"app/tests"
)

// perfWorld is a project with Laravel transactions over the last day, in the
// future: the aggregates read them in real time, since no refresh ever
// materialized that far (the test's rows are never committed anyway).
type perfWorld struct {
	client  *laraveltest.Client
	as      *laraveltest.Client
	project models.Project
	base    string
	traces  []storedTrace
}

func newPerfWorld(t *testing.T) perfWorld {
	t.Helper()
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	client.TravelTo(client.Now().AddDate(1, 0, 0).Truncate(time.Hour).Add(37 * time.Minute))
	now := client.Now()
	w := perfWorld{client: client, as: client.ActingAs(&user), project: p, base: "/orgs/acme/projects/shop"}
	for _, s := range []struct {
		fixture string
		ago     time.Duration
		rate    string
		env     string
	}{
		{"n-plus-one", 5 * time.Minute, "1", "production"},
		{"n-plus-one", 3 * time.Hour, "1", "production"},
		{"n-plus-one", 20 * time.Hour, "1", "production"},
		{"queries", 10 * time.Minute, "0.5", "production"},
		{"queries", 7 * time.Hour, "0.5", "production"},
		{"cache", 30 * time.Minute, "1", "production"},
		{"cache-keys", 2 * time.Hour, "1", "production"},
		{"http-client", time.Hour, "0.25", "production"},
		{"http-client-ids", 50 * time.Minute, "0.25", "production"},
		{"slow-query", 15 * time.Hour, "1", "production"},
		{"queries", 40 * time.Minute, "1", "staging"},
		{"n-plus-one", 26 * time.Hour, "1", "production"}, // before the 24h range
	} {
		w.traces = append(w.traces, storeTrace(t, client, p.ID, s.fixture, now.Add(-s.ago), s.env, s.rate))
	}
	return w
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// within checks a percentile from a sketch against the raw values: between
// the values around rank q, give or take the sketch's 1% error at most.
func within(t *testing.T, what string, got *float64, values []float64, q float64) {
	t.Helper()
	if got == nil || len(values) == 0 {
		t.Errorf("%s = %v from %d values", what, got, len(values))
		return
	}
	slices.Sort(values)
	n := float64(len(values))
	lo := values[int(math.Floor(q*(n-1)))]
	hi := values[min(len(values)-1, int(math.Ceil(q*n)))]
	if *got < lo*0.99 || *got > hi*1.01 {
		t.Errorf("%s = %v, want between %v and %v", what, *got, lo, hi)
	}
}

func rawFloat(t *testing.T, client *laraveltest.Client, sql string, args ...any) float64 {
	t.Helper()
	v, err := db.SelectOne[float64](client.Context(), sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func rawValues(t *testing.T, client *laraveltest.Client, sql string, args ...any) []float64 {
	t.Helper()
	v, err := db.Select[float64](client.Context(), sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func TestPerformanceViewsMatchTheRawRows(t *testing.T) {
	w := newPerfWorld(t)
	c, p := w.client, w.project.ID
	env := url.Values{"period": {"24h"}, "environment": {"production"}}

	page := w.as.Get(w.base + "/requests?" + env.Encode()).AssertOK().AssertInertia("performance/Requests")
	r := page.Prop[telemetry.Range]("range")
	if r.Period != "24h" || !r.Start.Equal(c.Now().UTC().Truncate(time.Hour).Add(-23*time.Hour)) {
		t.Fatalf("range = %+v", r)
	}
	raw := ` from transactions where project_id = ? and op = 'http.server' and environment = 'production' and ts >= ? and ts < ?`
	overview := page.Prop[telemetry.Stats]("overview")
	near(t, "requests", overview.Count, rawFloat(t, c, `select sum(1 / sample_rate)`+raw, p, r.Start, r.End))
	near(t, "total time", overview.TotalTime, rawFloat(t, c, `select sum(duration_ms / sample_rate)`+raw, p, r.Start, r.End))
	durations := rawValues(t, c, `select duration_ms`+raw, p, r.Start, r.End)
	within(t, "p50", overview.P50, durations, 0.5)
	within(t, "p95", overview.P95, durations, 0.95)
	series := page.Prop[[]telemetry.StatPoint]("series")
	if len(series) != r.Buckets() {
		t.Errorf("%d chart buckets, want %d", len(series), r.Buckets())
	}
	var charted, ok2xx float64
	for _, pt := range series {
		charted += pt.Count
		ok2xx += pt.Status2xx
	}
	near(t, "charted requests", charted, overview.Count)
	near(t, "2xx", ok2xx, rawFloat(t, c, `select sum(1 / sample_rate)`+raw+` and http_status between 200 and 299`, p, r.Start, r.End))

	for _, route := range page.Prop[[]telemetry.RouteRow]("routes") {
		where := raw + ` and http_method = ? and name = ?`
		args := []any{p, r.Start, r.End, route.Method, route.Name}
		near(t, route.Name+" requests", route.Count, rawFloat(t, c, `select sum(1 / sample_rate)`+where, args...))
		near(t, route.Name+" total time", route.TotalTime, rawFloat(t, c, `select sum(duration_ms / sample_rate)`+where, args...))
		within(t, route.Name+" p95", route.P95, rawValues(t, c, `select duration_ms`+where, args...), 0.95)
	}

	spans := ` from spans where project_id = ? and environment = 'production' and ts >= ? and ts < ?`
	queries := w.as.Get(w.base + "/queries?" + env.Encode()).AssertOK().Prop[[]telemetry.SpanGroup]("queries")
	if len(queries) == 0 {
		t.Fatal("no queries")
	}
	for _, q := range queries {
		where := spans + ` and group_hash = ?::bigint`
		args := []any{p, r.Start, r.End, q.GroupHash}
		near(t, q.Description+" calls", q.Count, rawFloat(t, c, `select sum(1 / sample_rate)`+where, args...))
		near(t, q.Description+" total time", q.TotalTime, rawFloat(t, c, `select sum(duration_ms / sample_rate)`+where, args...))
		near(t, q.Description+" routes", float64(q.Routes), rawFloat(t, c, `select count(distinct segment_name)`+where, args...))
		within(t, q.Description+" p95", q.P95, rawValues(t, c, `select duration_ms`+where, args...), 0.95)
	}

	repeats := w.as.Get(w.base + "/n-plus-one?" + env.Encode()).AssertOK().Prop[[]telemetry.RepeatRow]("repeats")
	if len(repeats) != 1 {
		t.Fatalf("N+1 rows: %+v", repeats)
	}
	n := repeats[0]
	if n.SegmentName != "GET /scenarios/n-plus-one" || n.Occurrences != 3 || n.MaxRepeats != 12 || n.AvgRepeats != 12 {
		t.Errorf("N+1 = %+v, want 3 occurrences of 12 repeats", n)
	}
	near(t, "N+1 total time", n.TotalTime, rawFloat(t, c, `select sum(total_duration_ms / sample_rate) from query_repeats
		where project_id = ? and ts >= ? and ts < ? and repeats >= 5 and environment = 'production'`, p, r.Start, r.End))

	hosts := w.as.Get(w.base + "/outgoing-http?" + env.Encode()).AssertOK().Prop[[]telemetry.Host]("hosts")
	http := spans + ` and op = 'http.client'`
	if len(hosts) != 1 || hosts[0].Host != "127.0.0.1:8001" || len(hosts[0].Endpoints) == 0 {
		t.Fatalf("hosts = %+v", hosts)
	}
	near(t, "outgoing calls", hosts[0].Count, rawFloat(t, c, `select sum(1 / sample_rate)`+http, p, r.Start, r.End))
	var endpoints float64
	for _, e := range hosts[0].Endpoints {
		endpoints += e.Count
	}
	near(t, "endpoint calls", endpoints, hosts[0].Count)
	within(t, "outgoing p95", hosts[0].P95, rawValues(t, c, `select duration_ms`+http, p, r.Start, r.End), 0.95)

	cache := w.as.Get(w.base + "/cache?" + env.Encode()).AssertOK()
	total := cache.Prop[telemetry.CacheKey]("total")
	keys := cache.Prop[[]telemetry.CacheKey]("keys")
	if total.HitRate == nil || len(keys) == 0 {
		t.Fatalf("cache: %+v %+v", total, keys)
	}
	near(t, "hit rate", *total.HitRate, rawFloat(t, c, `select count(*) filter (where cache_hit)::float8 / count(cache_hit)`+spans, p, r.Start, r.End))
	near(t, "reads", total.Reads, rawFloat(t, c, `select sum(1 / sample_rate)`+spans+` and op = 'cache.get'`, p, r.Start, r.End))
	for i := 1; i < len(keys); i++ {
		if keys[i-1].HitRate != nil && keys[i].HitRate != nil && *keys[i-1].HitRate > *keys[i].HitRate {
			t.Errorf("keys not by hit rate: %+v", keys)
		}
	}
}

func TestPerformanceDetails(t *testing.T) {
	w := newPerfWorld(t)
	c, p := w.client, w.project.ID
	// The same path with another method is another route, also for its spans.
	post := storeTrace(t, c, p, "n-plus-one", c.Now().Add(-time.Hour), "production", "1")
	for _, sql := range []string{
		`update transactions set http_method = 'POST' where project_id = ? and segment_id = ?`,
		`update spans set segment_name = 'POST /scenarios/n-plus-one' where project_id = ? and segment_id = ?`,
		`update query_repeats set segment_name = 'POST /scenarios/n-plus-one' where project_id = ? and segment_id = ?`,
	} {
		if _, err := db.Exec(c.Context(), sql, p, post.SegmentID); err != nil {
			t.Fatal(err)
		}
	}
	route := url.Values{"period": {"24h"}, "method": {"GET"}, "name": {"/scenarios/n-plus-one"}}
	page := w.as.Get(w.base + "/requests/route?" + route.Encode()).AssertOK().AssertInertia("performance/Route")
	stats := page.Prop[telemetry.Stats]("stats")
	r := page.Prop[telemetry.Range]("range")
	near(t, "route requests", stats.Count, rawFloat(t, c, `select count(*) from transactions where project_id = ? and http_method = 'GET' and name = '/scenarios/n-plus-one' and ts >= ? and ts < ?`, p, r.Start, r.End))
	// The route's requests: newest first, with their URL, counted by status class.
	reqs := page.Prop[[]telemetry.RequestRow]("requests")
	if len(reqs) != 3 || !reqs[0].TS.After(reqs[1].TS) || !reqs[1].TS.After(reqs[2].TS) || !strings.HasSuffix(reqs[0].URL, "/scenarios/n-plus-one") || reqs[0].Method != "GET" {
		t.Errorf("requests = %+v", reqs)
	}
	page.AssertProp("requestCounts", telemetry.RequestCounts{OK: 3}).AssertProp("morePages", false)
	// One slow request: only it is over the route's average.
	if _, err := db.Exec(c.Context(), `update transactions set duration_ms = 5000 where project_id = ? and trace_id = ?::uuid`, p, reqs[1].TraceID); err != nil {
		t.Fatal(err)
	}
	overAvg := w.as.Get(w.base+"/requests/route?"+route.Encode()+"&slower=avg").AssertOK().
		AssertProp("requestFilter.slower", "avg").Prop[[]telemetry.RequestRow]("requests")
	if len(overAvg) != 1 || overAvg[0].TraceID != reqs[1].TraceID {
		t.Errorf("requests over the average = %+v, want the slow one only", overAvg)
	}
	w.as.Get(w.base+"/requests/route?"+route.Encode()+"&status=5xx").AssertOK().
		AssertProp("requests", []telemetry.RequestRow{}).AssertProp("requestCounts.ok", 3)
	w.as.Get(w.base+"/requests/route?"+route.Encode()+"&query=nowhere").AssertOK().AssertProp("requests", []telemetry.RequestRow{})
	// Outside the whitelists, the defaults.
	w.as.Get(w.base+"/requests/route?"+route.Encode()+"&slower=max&status=2xx&page=-4").AssertOK().
		AssertProp("requestFilter", telemetry.RequestFilter{Page: 1}).AssertProp("requests.2.trace_id", reqs[2].TraceID)
	spans := page.Prop[telemetry.RouteSpans]("spans")
	i := slices.IndexFunc(spans.Queries, func(g telemetry.SpanGroup) bool { return g.Count == 36 })
	if i < 0 || len(spans.Queries) != 4 {
		t.Fatalf("route queries = %+v, want 4 with the N+1 at 3 × 12 calls", spans.Queries)
	}
	for j := 1; j < len(spans.Queries); j++ {
		if spans.Queries[j-1].TotalTime < spans.Queries[j].TotalTime {
			t.Errorf("route queries not by total time: %+v", spans.Queries)
		}
	}

	group := spans.Queries[i].GroupHash
	query := w.as.Get(w.base + "/queries/" + group + "?period=24h").AssertOK().AssertInertia("performance/Query")
	if got := query.Prop[telemetry.Stats]("stats"); got.Count != 48 {
		t.Errorf("query calls = %v, want 48: 3 × 12 by GET, 12 by POST", got.Count)
	}
	routes := query.Prop[[]telemetry.GroupRoute]("routes")
	if len(routes) != 2 || routes[0].SegmentName != "GET /scenarios/n-plus-one" || routes[1].SegmentName != "POST /scenarios/n-plus-one" {
		t.Errorf("routes = %+v", routes)
	}
	if got := query.Prop[[]telemetry.RepeatRow]("repeats"); len(got) != 2 || got[0].Occurrences != 3 || got[1].Occurrences != 1 || got[0].TraceID == "" {
		t.Errorf("repeats = %+v", got)
	}
	slow := query.Prop[[]telemetry.SlowSpan]("slowest")
	if len(slow) != 20 || slow[0].DurationMS < slow[19].DurationMS || slow[0].TraceID == "" || !strings.HasSuffix(slow[0].SegmentName, " /scenarios/n-plus-one") {
		t.Errorf("slowest runs = %d, %+v", len(slow), slow[:min(len(slow), 2)])
	}
	if g := query.Prop[telemetry.SpanGroup]("group"); g.Connection == nil || *g.Connection != "sandbox" {
		t.Errorf("query group connection = %v, want the fixture's db.name", g.Connection)
	}

	// The list: most called first by default, and filtered by connection, the charts with it.
	list := w.as.Get(w.base+"/queries?period=24h").AssertOK().AssertProp("connections", []string{"sandbox"})
	all := list.Prop[[]telemetry.SpanGroup]("queries")
	for j := 1; j < len(all); j++ {
		if all[j-1].Count < all[j].Count {
			t.Errorf("queries not most called first: %+v", all)
		}
	}
	same := w.as.Get(w.base + "/queries?period=24h&connection=sandbox").AssertOK().Prop[[]telemetry.SpanGroup]("queries")
	if len(same) != len(all) {
		t.Errorf("connection sandbox: %d queries, want all %d", len(same), len(all))
	}
	w.as.Get(w.base+"/queries?period=24h&connection=other").AssertOK().
		AssertProp("queries", []telemetry.SpanGroup{}).AssertProp("overview.count", 0)
	w.as.Get(w.base + "/queries/12345?period=24h").AssertNotFound()
	w.as.Get(w.base + "/queries/x").AssertNotFound()

	// A threshold over the repeats hides the N+1, now and in the past.
	c.AssertDatabaseHas("projects", db.Values{"id": p, "n_plus_one_threshold": 5})
	if _, err := db.Exec(c.Context(), `update projects set n_plus_one_threshold = 13 where id = ?`, p); err != nil {
		t.Fatal(err)
	}
	if got := w.as.Get(w.base + "/n-plus-one?period=30d").AssertOK().Prop[[]telemetry.RepeatRow]("repeats"); len(got) != 0 {
		t.Errorf("threshold 13: %+v", got)
	}
}

// TestRangeBoundaries: the 6 hour range reads the minutes from its first
// bucket, and the hourly ranges include the partial hour.
func TestRangeBoundaries(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	p := project(t, client, &org, "Shop")
	client.TravelTo(client.Now().AddDate(1, 0, 0).Truncate(time.Hour).Add(37*time.Minute + 30*time.Second))
	now := client.Now()
	six := telemetry.NewRange("6h", now)
	storeTrace(t, client, p.ID, "queries", six.Start, "", "1")                   // first instant of the range
	storeTrace(t, client, p.ID, "queries", six.Start.Add(-time.Second), "", "1") // just before
	storeTrace(t, client, p.ID, "queries", now.Add(-time.Minute), "", "1")       // the partial hour

	as := client.ActingAs(&user)
	count := func(period string) float64 {
		return as.Get("/orgs/acme/projects/shop/requests?period=" + period).AssertOK().Prop[telemetry.Stats]("overview").Count
	}
	if got := count("6h"); got != 2 {
		t.Errorf("6h: %v requests, want 2", got)
	}
	for _, period := range []string{"24h", "7d", "30d"} {
		if got := count(period); got != 3 {
			t.Errorf("%s: %v requests, want 3", period, got)
		}
	}
	if got := count("1h"); got != 1 {
		t.Errorf("1h: %v requests, want 1", got)
	}
	if got := as.Get("/orgs/acme/projects/shop/requests?period=1y").AssertOK().Prop[telemetry.Range]("range"); got.Period != "24h" {
		t.Errorf("unknown period: %+v", got)
	}
}

// TestPerformanceTabsAndOtherProjects: tabs follow the data, and another
// project's route or trace shows nothing.
func TestPerformanceTabsAndOtherProjects(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	user := member(t, client, &org, models.Member)
	shop := project(t, client, &org, "Shop")
	project(t, client, &org, "Api")
	as := client.ActingAs(&user)

	tabs := as.Get("/orgs/acme/projects/shop").AssertOK().Prop[telemetry.Tabs]("tabs")
	if tabs != (telemetry.Tabs{}) {
		t.Errorf("tabs without data: %+v", tabs)
	}
	trace := storeTrace(t, client, shop.ID, "n-plus-one", client.Now(), "", "1")
	tabs = as.Get("/orgs/acme/projects/shop").AssertOK().Prop[telemetry.Tabs]("tabs")
	if want := (telemetry.Tabs{Requests: true, Queries: true, NPlusOne: true}); tabs != want {
		t.Errorf("tabs = %+v, want %+v", tabs, want)
	}

	other := as.Get("/orgs/acme/projects/api/requests/route?name=/scenarios/n-plus-one&method=GET").AssertOK()
	if got := other.Prop[telemetry.Stats]("stats"); got.Count != 0 {
		t.Errorf("another project's route: %+v", got)
	}
	if got := other.Prop[[]telemetry.RequestRow]("requests"); len(got) != 0 {
		t.Errorf("another project's requests: %+v", got)
	}
	group := trace.Tx.Repeats[0].GroupHash
	as.Get(fmt.Sprintf("/orgs/acme/projects/api/queries/%d", group)).AssertNotFound()
}

// The requests that matched no route are one route, ANY Unmatched Route,
// whose page lists them with their URL; a matched route stays its own.
func TestUnmatchedRoute(t *testing.T) {
	w := newPerfWorld(t)
	c, p, now := w.client, w.project.ID, w.client.Now()
	storeTrace(t, c, p, "missing-route", now.Add(-time.Hour), "production", "1")
	storeTrace(t, c, p, "missing-route", now.Add(-2*time.Hour), "production", "1")
	post := storeTrace(t, c, p, "method-not-allowed", now.Add(-3*time.Hour), "production", "1")
	if _, err := db.Exec(c.Context(), `update transactions set http_method = 'POST' where project_id = ? and segment_id = ?`, p, post.SegmentID); err != nil {
		t.Fatal(err)
	}

	routes := w.as.Get(w.base + "/requests?period=24h").AssertOK().Prop[[]telemetry.RouteRow]("routes")
	var unmatched []telemetry.RouteRow
	for _, r := range routes {
		if r.Name == telemetry.UnmatchedRoute {
			unmatched = append(unmatched, r)
		}
	}
	if len(unmatched) != 1 || unmatched[0].Method != "ANY" || unmatched[0].Count != 3 || unmatched[0].Status4xx != 3 {
		t.Fatalf("unmatched rows = %+v, want one ANY row with 3 requests, all 4xx", unmatched)
	}
	if !slices.ContainsFunc(routes, func(r telemetry.RouteRow) bool { return r.Method == "GET" && r.Name == "/scenarios/n-plus-one" }) {
		t.Errorf("routes = %+v, the matched route is missing", routes)
	}

	for _, method := range []string{"ANY", "GET", ""} {
		route := url.Values{"period": {"24h"}, "method": {method}, "name": {telemetry.UnmatchedRoute}}
		page := w.as.Get(w.base + "/requests/route?" + route.Encode()).AssertOK().AssertInertia("performance/Route")
		if stats := page.Prop[telemetry.Stats]("stats"); stats.Count != 3 {
			t.Errorf("method %q: stats count %v, want 3", method, stats.Count)
		}
		reqs := page.Prop[[]telemetry.RequestRow]("requests")
		if len(reqs) != 3 || !strings.Contains(reqs[0].URL, "/missing/42/page") || reqs[2].Method != "POST" || !strings.HasSuffix(reqs[2].URL, "/scenarios/post-only") ||
			reqs[2].HTTPStatus == nil || *reqs[2].HTTPStatus != 405 {
			t.Errorf("method %q: requests = %+v", method, reqs)
		}
		page.AssertProp("requestCounts", telemetry.RequestCounts{ClientErr: 3})
	}
}
