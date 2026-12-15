package mcp

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/models"
	"app/telemetry"
)

type traceInput struct {
	Project string `json:"project,omitempty" jsonschema:"a project of the trace's organization, as org/project; not needed with a URL"`
	Trace   string `json:"trace" jsonschema:"the trace id (32 hex characters), or the URL of its dashboard page"`
}

type hotspotsInput struct {
	Project     string `json:"project" jsonschema:"the project, as org/project"`
	Period      string `json:"period,omitempty" jsonschema:"1h, 6h, 24h (the default), 7d or 30d"`
	Environment string `json:"environment,omitempty" jsonschema:"only this environment"`
}

// Limits of a trace and of the hotspots in a tool's answer.
const (
	maxTraceTransactions = 20
	maxSlowSpans         = 20
	maxTraceLogs         = 50
	maxHotspots          = 10
	maxDescription       = 500
)

var hotspotPeriods = []string{"1h", "6h", "24h", "7d", "30d"}

func addPerformanceTools(server *sdk.Server) {
	addTool(server, &sdk.Tool{
		Name: "get_trace",
		Description: "A trace across the projects of an organization: its transactions with durations, the 20 slowest spans, the N+1 groups (repeated queries with their count and normalized SQL), the errors linked to it and up to 50 of its logs." +
			untrusted,
	}, false, getTrace)
	addTool(server, &sdk.Tool{
		Name: "get_performance_hotspots",
		Description: "Where a project spends its time over a period: the slowest routes by p95, the queries by total time, the N+1 queries over the project's threshold and the slowest outgoing HTTP calls, each with an example trace for get_trace." +
			untrusted,
	}, false, hotspots)
}

var traceURL = regexp.MustCompile(`/orgs/([^/?#]+)/traces/([0-9a-fA-F-]{32,36})`)

func getTrace(c *call, in traceInput) (string, error) {
	var org models.Organization
	var hint *time.Time
	id := eventID(strings.TrimSpace(in.Trace))
	if m := traceURL.FindStringSubmatch(in.Trace); id == "" && m != nil {
		var ok bool
		if org, _, ok = c.orgOf(m[1]); !ok {
			return "", failf("Organization %q not found among those of this key: list_projects shows them.", clip(m[1], 100))
		}
		id = eventID(m[2])
		if u, err := url.Parse(strings.TrimSpace(in.Trace)); err == nil {
			if ts, err := strconv.ParseInt(u.Query().Get("ts"), 10, 64); err == nil && ts > 0 && ts < 1e11 {
				t := time.Unix(ts, 0).UTC()
				hint = &t
			}
		}
	} else {
		if id == "" {
			return "", failf("Give the trace as its id (32 hex characters) or as the URL of its dashboard page.")
		}
		s, err := c.project(in.Project)
		if err != nil {
			return "", err
		}
		org = s.Org
	}
	from, to := telemetry.TraceWindow(hint, date.Now(c.ctx))
	data, err := telemetry.LoadTrace(c.ctx, org.ID, id, from, to)
	if db.IsNotFound(err) {
		return "", failf("Trace %s not found in %s between %s and %s: spans are kept for days, and a link's ?ts= helps.", id, org.Slug, when(from), when(to))
	}
	if err != nil {
		return "", err
	}
	view := telemetry.BuildTrace(id, data)
	end := view.Start.Add(time.Duration(view.DurationMS * float64(time.Millisecond)))
	logs, err := telemetry.TraceLogs(c.ctx, org.ID, id, view.Start.Add(-time.Minute), end.Add(5*time.Minute), maxTraceLogs)
	if err != nil {
		return "", err
	}
	slugs := map[int64]string{}
	for _, p := range view.Projects {
		slugs[p.ID] = p.Slug
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Trace %s in %s\n\nDashboard: %s\n\n", id, org.Slug, c.link("/orgs/%s/traces/%s?ts=%d", org.Slug, id, view.Start.Unix()))
	fmt.Fprintf(&b, "Started %s, lasted %s; %d spans, %d errors; projects:", when(view.Start), ms(view.DurationMS), view.Spans, view.Errors)
	for _, p := range view.Projects {
		fmt.Fprintf(&b, " `%s/%s`", org.Slug, p.Slug)
	}
	b.WriteString("\n")
	if view.Missing > 0 || view.SpansDropped > 0 {
		fmt.Fprintf(&b, "Incomplete: %d spans not read or past the waterfall's limit, %d dropped before storing.\n", view.Missing, view.SpansDropped)
	}

	fmt.Fprintf(&b, "\n## Transactions\n\n")
	for i, t := range view.Transactions {
		if i == maxTraceTransactions {
			fmt.Fprintf(&b, "(%d more.)\n", len(view.Transactions)-maxTraceTransactions)
			break
		}
		status := t.Status
		if t.HTTPStatus != nil {
			status = strconv.FormatInt(*t.HTTPStatus, 10)
		}
		fmt.Fprintf(&b, "- %s %s · %s · %s · `%s/%s` · %s\n", ms(t.DurationMS), sdkText(strings.TrimSpace(t.HTTPMethod+" "+t.Name)),
			sdkText(t.Op), sdkText(status), org.Slug, slugs[t.ProjectID], when(t.TS))
	}

	var spans, repeats []telemetry.WaterfallRow
	errorsSeen := map[string]telemetry.TraceError{}
	walk(view.Rows, func(r telemetry.WaterfallRow) {
		switch {
		case r.Repeat > 0:
			repeats = append(repeats, r)
		case r.Kind == "span":
			spans = append(spans, r)
		}
		for _, e := range r.Errors {
			errorsSeen[e.EventID] = e
		}
	})
	slices.SortStableFunc(spans, func(a, b telemetry.WaterfallRow) int { return cmp.Compare(b.DurationMS, a.DurationMS) })
	fmt.Fprintf(&b, "\n## Slowest spans\n\n")
	if len(spans) == 0 {
		b.WriteString("No spans.\n")
	}
	for i, r := range spans {
		if i == maxSlowSpans {
			fmt.Fprintf(&b, "(%d more spans.)\n", len(spans)-maxSlowSpans)
			break
		}
		fmt.Fprintf(&b, "- %s · %s%s\n", ms(r.DurationMS), sdkText(r.Op), described(r.Description))
	}

	fmt.Fprintf(&b, "\n## N+1 groups (3 or more consecutive runs of one query or call)\n\n")
	if len(repeats) == 0 {
		b.WriteString("None.\n")
	}
	for _, r := range repeats {
		var total float64
		for _, m := range r.Members {
			total += m.DurationMS
		}
		fmt.Fprintf(&b, "- %d × %s · %s in all · %s\n", r.Repeat, sdkText(r.Op), ms(total), sdkText(clip(r.Description, maxDescription)))
	}

	fmt.Fprintf(&b, "\n## Errors\n\n")
	if len(errorsSeen) == 0 {
		b.WriteString("None.\n")
	}
	errs := slices.SortedFunc(func(yield func(telemetry.TraceError) bool) {
		for _, e := range errorsSeen {
			if !yield(e) {
				return
			}
		}
	}, func(a, b telemetry.TraceError) int { return a.TS.Compare(b.TS) })
	for _, e := range errs {
		fmt.Fprintf(&b, "- %s · %s · %s", when(e.TS), sdkText(e.Level), sdkText(e.Title))
		if e.IssueID != nil {
			fmt.Fprintf(&b, " · issue #%d of `%s/%s`: %s", *e.IssueID, org.Slug, slugs[e.ProjectID],
				c.link("/orgs/%s/projects/%s/issues/%d", org.Slug, slugs[e.ProjectID], *e.IssueID))
		}
		b.WriteString("\n")
	}

	fmt.Fprintf(&b, "\n## Logs\n\n")
	if len(logs) == 0 {
		b.WriteString("None.\n")
	}
	for _, l := range logs {
		writeLog(&b, l)
	}
	if len(logs) == maxTraceLogs {
		fmt.Fprintf(&b, "(The first %d: search_logs with this trace id reads more.)\n", maxTraceLogs)
	}
	return b.String(), nil
}

// walk visits the rows of a waterfall and the members of its "× N" rows.
func walk(rows []telemetry.WaterfallRow, visit func(telemetry.WaterfallRow)) {
	for _, r := range rows {
		visit(r)
		walk(r.Members, visit)
	}
}

// hotspotTimeout bounds each query of get_performance_hotspots, in one
// read-only transaction: a 30-day period reads raw spans for its examples
// (docs/security-review.md, 4E).
const hotspotTimeout = 5 * time.Second

func hotspots(c *call, in hotspotsInput) (text string, err error) {
	err = telemetry.ReadOnly(c.ctx, hotspotTimeout, func(ctx context.Context) error {
		read := *c
		read.ctx = ctx
		text, err = readHotspots(&read, in)
		c.projectID = read.projectID
		return err
	})
	return text, err
}

func readHotspots(c *call, in hotspotsInput) (string, error) {
	s, err := c.project(in.Project)
	if err != nil {
		return "", err
	}
	period := cmp.Or(in.Period, "24h")
	if err := oneOf("period", period, hotspotPeriods); err != nil {
		return "", err
	}
	env := clip(in.Environment, 200)
	rng := telemetry.NewRange(period, date.Now(c.ctx))
	pid := s.Project.ID
	query := "?period=" + period
	if env != "" {
		query += "&environment=" + url.QueryEscape(env)
	}
	trace := func(id string, ts time.Time) string {
		if id == "" {
			return ""
		}
		id = strings.ReplaceAll(id, "-", "")
		return fmt.Sprintf("example trace `%s`: %s", id, c.link("/orgs/%s/traces/%s?ts=%d", s.Org.Slug, id, ts.Unix()))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Performance hotspots of %s, last %s", s.name(), period)
	if env != "" {
		fmt.Fprintf(&b, ", environment %s", sdkText(env))
	}
	b.WriteString("\n")

	routes, err := telemetry.Routes(c.ctx, telemetry.Requests, pid, env, "", "", rng, "p95")
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "\n## Slowest routes by p95\n\nDashboard: %s\n\n", c.link("%s/requests%s&sort=p95", s.path(), query))
	if len(routes) == 0 {
		b.WriteString("No requests.\n")
	}
	for i, r := range routes[:min(len(routes), maxHotspots)] {
		sample, err := telemetry.RouteTransactions(c.ctx, telemetry.Requests, pid, env, "", rng, r.Route)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%d. %s · p95 %s · avg %s · %.0f requests · %.1f%% errors", i+1, sdkText(r.SegmentName()),
			optMS(r.P95), optMS(r.Avg), r.Count, r.ErrorRate*100)
		if len(sample) > 0 {
			fmt.Fprintf(&b, " · slowest %s, %s", ms(sample[0].DurationMS), trace(sample[0].TraceID, sample[0].TS))
		}
		b.WriteString("\n")
	}

	queries, err := telemetry.Queries(c.ctx, pid, env, "", "", rng, "total_time")
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "\n## Queries by total time\n\nDashboard: %s\n\n", c.link("%s/queries%s", s.path(), query))
	if len(queries) == 0 {
		b.WriteString("No queries.\n")
	}
	for i, q := range queries[:min(len(queries), maxHotspots)] {
		fmt.Fprintf(&b, "%d. %s total · %.0f calls · avg %s · p95 %s · %s", i+1, ms(q.TotalTime), q.Count, optMS(q.Avg), optMS(q.P95),
			sdkText(clip(q.Description, maxDescription)))
		if err := writeSlowest(c, &b, pid, env, rng, q.GroupHash, trace); err != nil {
			return "", err
		}
		b.WriteString("\n")
	}

	repeats, err := telemetry.Repeats(c.ctx, pid, env, rng, s.Project.NPlusOneThreshold, nil, "total_time")
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "\n## N+1 queries (%d or more runs in one transaction)\n\nDashboard: %s\n\n", s.Project.NPlusOneThreshold, c.link("%s/n-plus-one%s", s.path(), query))
	if len(repeats) == 0 {
		b.WriteString("None over the threshold.\n")
	}
	for i, r := range repeats[:min(len(repeats), maxHotspots)] {
		fmt.Fprintf(&b, "%d. %s in %s · %.0f transactions · %.1f runs each on average, up to %d · %s in all · %s\n", i+1,
			sdkText(clip(r.Description, maxDescription)), sdkText(r.SegmentName), r.Occurrences, r.AvgRepeats, r.MaxRepeats,
			ms(r.TotalTime), trace(r.TraceID, r.TraceTS))
	}

	hosts, err := telemetry.OutgoingHosts(c.ctx, pid, env, rng)
	if err != nil {
		return "", err
	}
	var calls []telemetry.SpanGroup
	for _, h := range hosts {
		calls = append(calls, h.Endpoints...)
	}
	slices.SortStableFunc(calls, func(a, b telemetry.SpanGroup) int {
		return cmp.Compare(value(b.P95, b.Avg), value(a.P95, a.Avg))
	})
	fmt.Fprintf(&b, "\n## Slowest outgoing HTTP calls by p95\n\nDashboard: %s\n\n", c.link("%s/outgoing-http%s", s.path(), query))
	if len(calls) == 0 {
		b.WriteString("No outgoing calls.\n")
	}
	for i, h := range calls[:min(len(calls), maxHotspots)] {
		fmt.Fprintf(&b, "%d. %s · p95 %s · avg %s · %.0f calls", i+1, sdkText(clip(h.Description, maxDescription)), optMS(h.P95), optMS(h.Avg), h.Count)
		if err := writeSlowest(c, &b, pid, env, rng, h.GroupHash, trace); err != nil {
			return "", err
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}

// writeSlowest adds the slowest run of a span group, with its trace.
func writeSlowest(c *call, b *strings.Builder, pid int64, env string, rng telemetry.Range, group string, trace func(string, time.Time) string) error {
	hash, err := strconv.ParseInt(group, 10, 64)
	if err != nil {
		return nil
	}
	slowest, err := telemetry.SlowestSpans(c.ctx, pid, env, rng, hash)
	if err != nil || len(slowest) == 0 {
		return err
	}
	fmt.Fprintf(b, " · slowest %s, %s", ms(slowest[0].DurationMS), trace(slowest[0].TraceID, slowest[0].TS))
	return nil
}

// described is " · " and a span's description, or nothing without one.
func described(d string) string {
	if d == "" {
		return ""
	}
	return " · " + sdkText(clip(d, maxDescription))
}

func optMS(v *float64) string {
	if v == nil {
		return "-"
	}
	return ms(*v)
}

func value(vs ...*float64) float64 {
	for _, v := range vs {
		if v != nil {
			return *v
		}
	}
	return 0
}
