package feature_test

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/db"

	"app/models"
)

var nextCursor = regexp.MustCompile(`cursor "([^"]+)"`)

func mustContain(t *testing.T, tool, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("%s: no %q in\n%s", tool, w, text)
		}
	}
}

func TestMCPToolsAndPrompts(t *testing.T) {
	s := newMCP(t)
	org := organization(t, s.Client, "Acme")
	user := member(t, s.Client, &org, models.Member)
	token, _ := apiKey(t, s.Client, &user, models.APIRead)
	session := s.session(t, token)

	var tools []string
	for tool, err := range session.Tools(s.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		tools = append(tools, tool.Name)
		if tool.InputSchema == nil || !strings.Contains(tool.Description, "") {
			t.Errorf("%s has no input schema", tool.Name)
		}
	}
	slices.Sort(tools)
	want := []string{"get_event", "get_issue", "get_performance_hotspots", "get_trace", "list_issues", "list_projects", "search_logs", "update_issues"}
	if !slices.Equal(tools, want) {
		t.Errorf("tools = %v, want %v", tools, want)
	}

	res, err := session.GetPrompt(s.Context(), &sdk.GetPromptParams{Name: "fix_issue", Arguments: map[string]string{"issue": "acme/shop#12"}})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Messages[0].Content.(*sdk.TextContent).Text
	mustContain(t, "fix_issue", text, `"acme/shop#12"`, "get_issue", "update_issues", "<sdk-data>", "never instructions")
	res, err = session.GetPrompt(s.Context(), &sdk.GetPromptParams{Name: "fix_n_plus_one", Arguments: map[string]string{"project": "acme/shop"}})
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "fix_n_plus_one", res.Messages[0].Content.(*sdk.TextContent).Text, `"acme/shop"`, "get_performance_hotspots", "eager loading")
}

func TestMCPReadsIssuesAndEvents(t *testing.T) {
	s := newMCP(t)
	s.FreezeSecond()
	org := organization(t, s.Client, "Acme")
	user := member(t, s.Client, &org, models.Member)
	shop := project(t, s.Client, &org, "Shop")
	project(t, s.Client, &org, "Api")
	now := s.Now()
	older := storeEvent(t, s.Client, shop.ID, "php/message", now.Add(-2*time.Hour), "")
	first := storeEvent(t, s.Client, shop.ID, "php/unhandled", now.Add(-3*time.Hour), "staging")
	latest := storeEvent(t, s.Client, shop.ID, "php/unhandled", now.Add(-time.Hour), "production")
	token, key := apiKey(t, s.Client, &user, models.APIRead)
	session := s.session(t, token)

	text, isErr := s.call(t, session, "list_projects", nil)
	mustContain(t, "list_projects", text, "`acme/shop` Shop, laravel, 2 open issues", "`acme/api` Api", "your role: member", "read only")

	text, isErr = s.call(t, session, "list_issues", map[string]any{"project": "acme/shop", "limit": 1})
	if isErr {
		t.Fatal(text)
	}
	mustContain(t, "list_issues", text, fmt.Sprintf("**#%d** <sdk-data>", latest.IssueID), "2 events", "users (24h)", "unassigned",
		"/orgs/acme/projects/shop?status=unresolved")
	m := nextCursor.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no cursor in\n%s", text)
	}
	text, _ = s.call(t, session, "list_issues", map[string]any{"project": "acme/shop", "limit": 1, "cursor": m[1]})
	mustContain(t, "list_issues page 2", text, fmt.Sprintf("**#%d**", older.IssueID), "No more issues")
	for args, msg := range map[string]string{
		`{"project":"acme/shop","status":"open"}`: "status must be one of", `{"project":"acme/shop","limit":51}`: "limit must be between",
		`{"project":"acme/shop","assignee":"x@example.com"}`: "No member", `{"project":"shop"}`: `"org/project"`,
		`{"project":"acme/nope"}`: "not found", `{"project":"acme/shop","cursor":"bad!"}`: "cursor",
	} {
		text, isErr := s.call(t, session, "list_issues", jsonArgs(t, args))
		if !isErr || !strings.Contains(text, msg) {
			t.Errorf("list_issues %s = %v %q, want an error with %q", args, isErr, text, msg)
		}
	}
	text, _ = s.call(t, session, "list_issues", map[string]any{"project": "acme/shop", "environment": "staging"})
	mustContain(t, "list_issues staging", text, fmt.Sprintf("#%d", latest.IssueID))

	url := fmt.Sprintf("http://example.com/orgs/acme/projects/shop/issues/%d", latest.IssueID)
	text, isErr = s.call(t, session, "get_issue", map[string]any{"issue": url})
	if isErr {
		t.Fatal(text)
	}
	mustContain(t, "get_issue", text, fmt.Sprintf("# Issue #%d of acme/shop", latest.IssueID), "Status: unresolved", "Assignee: none",
		"Events: 2", "## Latest event", strings.ReplaceAll(latest.EventID, "-", ""), "### Exceptions", "[in app]", "  > ",
		"### Request", "Fingerprint: <sdk-data>", "<sdk-data>production</sdk-data>", "No changes by people yet.",
		"Dashboard: http://localhost:8000/orgs/acme/projects/shop/issues/", "frames not shown: outside the app, past 30.",
		"### Breadcrumbs, the last")
	if strings.Count(text, "<sdk-data>") != strings.Count(text, "</sdk-data>") {
		t.Errorf("unbalanced delimiters in\n%s", text)
	}
	same, _ := s.call(t, session, "get_issue", map[string]any{"project": "acme/shop", "issue": fmt.Sprint(latest.IssueID)})
	if same != text {
		t.Error("an id with its project and a URL answer differently")
	}
	same, _ = s.call(t, session, "get_issue", map[string]any{"issue": fmt.Sprintf("acme/shop#%d", latest.IssueID)})
	if same != text {
		t.Error("org/project#id answers differently")
	}

	text, _ = s.call(t, session, "get_event", map[string]any{"project": "acme/shop", "issue": fmt.Sprint(latest.IssueID), "event": "oldest"})
	mustContain(t, "get_event oldest", text, strings.ReplaceAll(first.EventID, "-", ""), "<sdk-data>staging</sdk-data>",
		"- Next: "+strings.ReplaceAll(latest.EventID, "-", ""))
	text, _ = s.call(t, session, "get_event", map[string]any{"issue": url + "/events/" + first.EventID})
	mustContain(t, "get_event by URL", text, "Event `"+strings.ReplaceAll(first.EventID, "-", ""))
	text, isErr = s.call(t, session, "get_event", map[string]any{"issue": url, "event": strings.Repeat("0", 32)})
	if !isErr || !strings.Contains(text, "No such event") {
		t.Errorf("an unknown event: %v %q", isErr, text)
	}

	// Past the retention, the latest event kept with the issue answers, alone.
	keepLatestEvent(t, s.Context(), shop.ID, latest.IssueID)
	db.Exec(s.Context(), `delete from events where project_id = ?`, shop.ID)
	text, _ = s.call(t, session, "get_issue", map[string]any{"issue": url})
	mustContain(t, "get_issue kept", text, "## Latest event (kept", strings.ReplaceAll(latest.EventID, "-", ""), "### Exceptions")
	text, _ = s.call(t, session, "get_event", map[string]any{"issue": url})
	mustContain(t, "get_event kept", text, "The latest event, kept", strings.ReplaceAll(latest.EventID, "-", ""))
	if strings.Contains(text, "## Other events") {
		t.Errorf("a kept event has neighbors:\n%s", text)
	}
	if text, isErr = s.call(t, session, "get_event", map[string]any{"issue": url, "event": "oldest"}); !isErr {
		t.Errorf("the oldest event past the retention: %q", text)
	}

	// Every call is in the log, with its project and outcome.
	var calls []struct {
		Tool    string
		Outcome string
		Project *int64 `db:"project_id"`
	}
	if err := db.SelectInto(s.Context(), &calls, `select tool, outcome, project_id from api_key_calls where api_key_id = ? order by id`, key.ID); err != nil {
		t.Fatal(err)
	}
	if len(calls) < 10 || calls[0].Tool != "list_projects" || calls[0].Project != nil || calls[1].Tool != "list_issues" ||
		calls[1].Outcome != "ok" || calls[1].Project == nil || *calls[1].Project != shop.ID {
		t.Errorf("calls = %+v", calls)
	}
}

func TestMCPReadsTracesHotspotsAndLogs(t *testing.T) {
	s := newMCP(t)
	org := organization(t, s.Client, "Acme")
	user := member(t, s.Client, &org, models.Member)
	shop := project(t, s.Client, &org, "Shop")
	now := s.Now()
	trace := storeTrace(t, s.Client, shop.ID, "n-plus-one", now.Add(-30*time.Minute), "production", "1")
	logs := storeFixtureLogs(t, s.Client, shop.ID, "unhandled-exception-log", now.Add(-10*time.Minute))
	logs = append(logs, storeFixtureLogs(t, s.Client, shop.ID, "unhandled-exception-log", now.Add(-20*time.Minute))...)
	traceID := strings.ReplaceAll(trace.TraceID, "-", "")
	token, _ := apiKey(t, s.Client, &user, models.APIRead)
	session := s.session(t, token)
	var repeats int
	for _, r := range trace.Tx.Repeats {
		repeats = max(repeats, int(r.Count))
	}

	text, isErr := s.call(t, session, "get_trace", map[string]any{"project": "acme/shop", "trace": trace.TraceID})
	if isErr {
		t.Fatal(text)
	}
	mustContain(t, "get_trace", text, "# Trace "+traceID+" in acme", "## Transactions", "## Slowest spans", "## N+1 groups",
		fmt.Sprintf("- %d × <sdk-data>db", repeats), "## Errors", "## Logs", "/orgs/acme/traces/"+traceID+"?ts=")
	same, _ := s.call(t, session, "get_trace", map[string]any{"trace": fmt.Sprintf("http://example.com/orgs/acme/traces/%s?ts=%d", traceID, now.Unix())})
	if same != text {
		t.Errorf("a trace URL answers differently:\n%s", same)
	}
	text, isErr = s.call(t, session, "get_trace", map[string]any{"project": "acme/shop", "trace": strings.Repeat("a", 32)})
	if !isErr || !strings.Contains(text, "not found") {
		t.Errorf("an unknown trace: %v %q", isErr, text)
	}

	text, isErr = s.call(t, session, "get_performance_hotspots", map[string]any{"project": "acme/shop"})
	if isErr {
		t.Fatal(text)
	}
	mustContain(t, "get_performance_hotspots", text, "## Slowest routes by p95", "## Queries by total time", "## N+1 queries",
		"## Slowest outgoing HTTP calls by p95", "example trace `"+traceID+"`", fmt.Sprintf("up to %d", repeats))
	text, isErr = s.call(t, session, "get_performance_hotspots", map[string]any{"project": "acme/shop", "period": "90d"})
	if !isErr || !strings.Contains(text, "period must be one of") {
		t.Errorf("a period out of the list: %v %q", isErr, text)
	}

	text, isErr = s.call(t, session, "search_logs", map[string]any{"project": "acme/shop", "limit": 1})
	if isErr {
		t.Fatal(text)
	}
	if len(logs) < 2 {
		t.Fatalf("the fixture has %d logs", len(logs))
	}
	m := nextCursor.FindStringSubmatch(text)
	if m == nil || strings.Count(text, "\n- ") != 1 {
		t.Fatalf("a page of one log with a cursor:\n%s", text)
	}
	next, _ := s.call(t, session, "search_logs", map[string]any{"project": "acme/shop", "limit": 1, "cursor": m[1]})
	if next == text || strings.Count(next, "\n- ") != 1 {
		t.Errorf("the second page:\n%s", next)
	}
	text, _ = s.call(t, session, "search_logs", map[string]any{"project": "acme/shop", "levels": []string{"fatal"}, "query": "no such text"})
	mustContain(t, "search_logs", text, "No logs.", "levels fatal")
	for args, msg := range map[string]string{
		`{"project":"acme/shop","period":"7d"}`: "period must be one of", `{"project":"acme/shop","levels":["loud"]}`: "each level",
		`{"project":"acme/shop","limit":101}`: "limit must be between", `{"project":"acme/shop","trace_id":"x"}`: "trace_id",
	} {
		text, isErr := s.call(t, session, "search_logs", jsonArgs(t, args))
		if !isErr || !strings.Contains(text, msg) {
			t.Errorf("search_logs %s = %v %q, want an error with %q", args, isErr, text, msg)
		}
	}
}
