package mcp

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/pagination"
	"go.laravel.com/rate"

	"app/actions"
	"app/models"
	"app/telemetry"
)

type listIssuesInput struct {
	Project     string `json:"project" jsonschema:"the project, as org/project"`
	Status      string `json:"status,omitempty" jsonschema:"unresolved (the default), resolved, ignored or all"`
	Environment string `json:"environment,omitempty" jsonschema:"only issues seen in this environment"`
	Query       string `json:"query,omitempty" jsonschema:"text searched in the titles and culprits"`
	Assignee    string `json:"assignee,omitempty" jsonschema:"me, unassigned, or the email of a member"`
	Sort        string `json:"sort,omitempty" jsonschema:"last_seen (the default), first_seen or times_seen"`
	Period      string `json:"period,omitempty" jsonschema:"seen in the last 24h, 7d, 14d or 30d, or all (the default)"`
	Limit       int    `json:"limit,omitempty" jsonschema:"issues per page, 1 to 50 (default 25)"`
	Cursor      string `json:"cursor,omitempty" jsonschema:"the cursor of the next page, from the previous answer"`
}

type issueInput struct {
	Project string `json:"project,omitempty" jsonschema:"the project, as org/project; not needed with a URL"`
	Issue   string `json:"issue" jsonschema:"the issue's id, org/project#id, or the URL of its dashboard page"`
}

type eventInput struct {
	issueInput
	Event string `json:"event,omitempty" jsonschema:"latest (the default), oldest, or an event id"`
}

type updateIssuesInput struct {
	Project  string   `json:"project,omitempty" jsonschema:"the project, as org/project; not needed with URLs"`
	Issues   []string `json:"issues" jsonschema:"up to 20 issues of one project: ids, or URLs of their dashboard pages"`
	Status   string   `json:"status,omitempty" jsonschema:"resolved, ignored or unresolved"`
	Assignee string   `json:"assignee,omitempty" jsonschema:"me, none, or the email of a member of the organization"`
	Note     string   `json:"note,omitempty" jsonschema:"why, up to 1000 characters, shown in the issues' history (for example the commit of a fix)"`
}

const (
	maxPage       = 50
	defaultPage   = 25
	maxUpdate     = 20
	maxNote       = 1000
	historyLines  = 10
	listUsersSpan = 24 * time.Hour
)

func addIssueTools(server *sdk.Server) {
	addTool(server, &sdk.Tool{
		Name: "list_issues",
		Description: "Lists the issues (grouped errors) of a project, newest first by default, 1 to 50 a page with a cursor: id, title, culprit, level, events, users in the last 24 hours, last seen, assignee." +
			untrusted,
	}, false, listIssues)
	addTool(server, &sdk.Tool{
		Name: "get_issue",
		Description: "An issue: status, assignee, counts, first and last seen with their releases, environments, fingerprint, recent history, and its latest event with the exception chain, stack frames (in-app first, with source context), request, tags, breadcrumbs and trace id." +
			untrusted,
	}, false, getIssue)
	addTool(server, &sdk.Tool{
		Name: "get_event",
		Description: "One event of an issue (latest, oldest, or by id) in the same shape as get_issue's, with the ids of the previous and next events." +
			untrusted,
	}, false, getEvent)
	addTool(server, &sdk.Tool{
		Name: "update_issues",
		Description: "Changes up to 20 issues of one project as the key's user, like the dashboard: status (resolved, ignored, unresolved) and/or assignee (me, none, a member's email), with an optional note for their history. " +
			"Needs a key that may write. Answers what really changed; people and webhooks are notified as for a change in the dashboard.",
		Annotations: &sdk.ToolAnnotations{IdempotentHint: true, DestructiveHint: new(false)},
	}, true, updateIssues)
}

func listIssues(c *call, in listIssuesInput) (string, error) {
	s, err := c.project(in.Project)
	if err != nil {
		return "", err
	}
	f := telemetry.IssueFilter{Status: in.Status, Environment: in.Environment, Query: in.Query, Sort: in.Sort, Period: in.Period}
	if err := oneOf("status", f.Status, telemetry.Statuses); err != nil {
		return "", err
	}
	if err := oneOf("sort", f.Sort, telemetry.Sorts); err != nil {
		return "", err
	}
	if _, ok := telemetry.Periods[f.Period]; f.Period != "" && !ok {
		return "", failf("period must be one of 24h, 7d, 14d, 30d, all.")
	}
	switch in.Assignee {
	case "":
	case "me":
		f.AssigneeID = c.access.User.ID
	case "unassigned", "none":
		f.Assignee = "none"
	default:
		id, err := memberByEmail(c, s.Org.ID, in.Assignee)
		if err != nil {
			return "", err
		}
		f.AssigneeID = id
	}
	f = f.Normalize()
	size := in.Limit
	if size == 0 {
		size = defaultPage
	}
	if size < 1 || size > maxPage {
		return "", failf("limit must be between 1 and %d.", maxPage)
	}
	var cursor pagination.Cursor
	if in.Cursor != "" {
		if cursor, err = pagination.ParseCursor(in.Cursor); err != nil {
			return "", failf("The cursor is not one this tool gave: start again without it.")
		}
	}
	now := date.Now(c.ctx)
	page, err := telemetry.Issues(c.ctx, s.Project.ID, f, now, pagination.Page{Size: size, Cursor: cursor})
	if err != nil {
		return "", err
	}
	rows := page.Items()

	var b strings.Builder
	fmt.Fprintf(&b, "# Issues of %s: %s, by %s, period %s", s.name(), f.Status, f.Sort, f.Period)
	if f.Environment != "" {
		fmt.Fprintf(&b, ", environment %s", sdkText(f.Environment))
	}
	if f.Query != "" {
		fmt.Fprintf(&b, ", matching %s", sdkText(f.Query))
	}
	if in.Assignee != "" {
		fmt.Fprintf(&b, ", assignee %s", plain(in.Assignee))
	}
	fmt.Fprintf(&b, "\n\nDashboard: %s\n\n", c.link("%s?status=%s&sort=%s&period=%s", s.path(), f.Status, f.Sort, f.Period))
	if len(rows) == 0 {
		b.WriteString("No issues.\n")
		return b.String(), nil
	}

	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	merged, err := telemetry.MergedFingerprints(c.ctx, s.Project.ID, ids)
	if err != nil {
		return "", err
	}
	var fingerprints []string
	for _, r := range rows {
		fingerprints = append(fingerprints, telemetry.IssueFingerprints(r.Fingerprint, merged[r.ID])...)
	}
	users, err := telemetry.IssuesUsers(c.ctx, s.Project.ID, fingerprints, now.Add(-listUsersSpan))
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		assignee := "unassigned"
		if r.AssigneeName != nil {
			assignee = "assigned to " + plain(*r.AssigneeName)
		}
		fmt.Fprintf(&b, "- **#%d** %s\n  %s · %s · %d events · %d users (24h) · last seen %s · %s\n",
			r.ID, sdkText(r.Title), sdkText(r.Culprit), sdkText(r.Level), r.TimesSeen, users[r.ID], when(r.LastSeen), assignee)
	}
	if next := page.NextCursor(); !next.IsZero() {
		fmt.Fprintf(&b, "\nMore issues: call list_issues again with cursor %q.\n", next.String())
	} else {
		b.WriteString("\nNo more issues.\n")
	}
	return b.String(), nil
}

// oneOf checks an optional value against a whitelist.
func oneOf(name, value string, allowed []string) error {
	if value != "" && !slices.Contains(allowed, value) {
		return failf("%s must be one of %s.", name, strings.Join(allowed, ", "))
	}
	return nil
}

// memberByEmail is the id of the organization's member with that email.
func memberByEmail(c *call, orgID int64, email string) (int64, error) {
	ids, err := db.Select[int64](c.ctx, `select u.id from users u join organization_user ou on ou.user_id = u.id
		where ou.organization_id = ? and lower(u.email) = lower(?)`, orgID, strings.TrimSpace(email))
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, failf("No member of this organization has the email %q.", clip(plain(email), 200))
	}
	return ids[0], nil
}

func getIssue(c *call, in issueInput) (string, error) {
	s, issue, _, err := c.issue(in.Project, in.Issue)
	if err != nil {
		return "", err
	}
	fingerprints, err := issueFingerprints(c, s, &issue)
	if err != nil {
		return "", err
	}
	now := date.Now(c.ctx)
	users, err := telemetry.AffectedUsers(c.ctx, s.Project.ID, fingerprints, telemetry.IssueRange("30d", now))
	if err != nil {
		return "", err
	}
	environments, err := telemetry.IssueEnvironments(c.ctx, s.Project.ID, issue.ID)
	if err != nil {
		return "", err
	}
	names, err := userNames(c, issue.AssigneeID, issue.AssignedBy)
	if err != nil {
		return "", err
	}
	history, err := actions.IssueHistory(c.ctx, &issue)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Issue #%d of %s: %s\n\nDashboard: %s\n\n", issue.ID, s.name(), sdkText(issue.Title), c.link("%s/issues/%d", s.path(), issue.ID))
	fmt.Fprintf(&b, "- Status: %s", issue.Status)
	if issue.ResolvedAt != nil {
		fmt.Fprintf(&b, " (resolved %s)", when(*issue.ResolvedAt))
	}
	if issue.RegressedAt != nil {
		fmt.Fprintf(&b, ", regressed %s", when(*issue.RegressedAt))
	}
	b.WriteString("\n")
	switch {
	case issue.AssigneeID == nil:
		b.WriteString("- Assignee: none\n")
	case issue.AssignedBy != nil:
		fmt.Fprintf(&b, "- Assignee: %s (assigned by %s)\n", plain(names[*issue.AssigneeID]), plain(names[*issue.AssignedBy]))
	default:
		fmt.Fprintf(&b, "- Assignee: %s\n", plain(names[*issue.AssigneeID]))
	}
	fmt.Fprintf(&b, "- Level %s, platform %s, culprit %s\n", sdkText(issue.Level), sdkText(issue.Platform), sdkText(issue.Culprit))
	fmt.Fprintf(&b, "- Events: %d; users in the last 30 days: %d\n", issue.TimesSeen, users)
	fmt.Fprintf(&b, "- First seen %s%s; last seen %s%s\n", when(issue.FirstSeen), release(issue.FirstRelease), when(issue.LastSeen), release(issue.LastRelease))
	if len(environments) > 0 {
		b.WriteString("- Environments:")
		for i, e := range environments {
			if i == 10 {
				fmt.Fprintf(&b, " and %d more", len(environments)-10)
				break
			}
			fmt.Fprintf(&b, " %s (%d, last %s)", sdkText(environmentName(e.Environment)), e.TimesSeen, when(e.LastSeen))
		}
		b.WriteString("\n")
	}
	if parts := issue.FingerprintParts.V; len(parts) > 0 {
		fmt.Fprintf(&b, "- Fingerprint: %s\n", sdkText(clip(strings.Join(parts, " · "), 1000)))
	}
	if n := len(fingerprints) - 1; n > 0 {
		fmt.Fprintf(&b, "- %d issues merged into this one\n", n)
	}

	event, err := telemetry.LatestEvent(c.ctx, s.Project.ID, fingerprints, nil)
	kept := false
	if db.IsNotFound(err) {
		event, err = telemetry.KeptEvent(c.ctx, s.Project.ID, issue.ID)
		kept = err == nil
	}
	switch {
	case err == nil:
		if kept {
			b.WriteString("\n## Latest event (kept: the issue's other events are past the retention)\n\n")
		} else {
			b.WriteString("\n## Latest event\n\n")
		}
		writeEvent(&b, c, s, &issue, telemetry.NewEventView(event, issue.FingerprintParts.V))
	case db.IsNotFound(err):
		b.WriteString("\nNo events: they are past the retention.\n")
	default:
		return "", err
	}

	b.WriteString("\n## History\n\n")
	if len(history) == 0 {
		b.WriteString("No changes by people yet.\n")
	}
	if len(history) > historyLines {
		fmt.Fprintf(&b, "(The last %d of %d.)\n", historyLines, len(history))
		history = history[len(history)-historyLines:]
	}
	for _, h := range history {
		writeHistory(&b, h)
	}
	return b.String(), nil
}

func release(r *string) string {
	if r == nil || *r == "" {
		return ""
	}
	return " in release " + sdkText(*r)
}

func environmentName(e string) string {
	if e == "" {
		return "(none)"
	}
	return e
}

func issueFingerprints(c *call, s scope, issue *models.Issue) ([]string, error) {
	merged, err := telemetry.MergedFingerprints(c.ctx, s.Project.ID, []int64{issue.ID})
	if err != nil {
		return nil, err
	}
	return telemetry.IssueFingerprints(issue.Fingerprint, merged[issue.ID]), nil
}

// userNames are the names of users by id.
func userNames(c *call, ids ...*int64) (map[int64]string, error) {
	var wanted []int64
	for _, id := range ids {
		if id != nil {
			wanted = append(wanted, *id)
		}
	}
	names := map[int64]string{}
	if len(wanted) == 0 {
		return names, nil
	}
	rows, err := db.Select[struct {
		ID   int64
		Name string
	}](c.ctx, `select id, name from users where id in (?)`, db.In(wanted))
	for _, r := range rows {
		names[r.ID] = r.Name
	}
	return names, err
}

func writeHistory(b *strings.Builder, h models.IssueHistory) {
	who := "A removed user"
	if h.UserName != nil {
		who = plain(*h.UserName)
	}
	var data models.HistoryData
	if h.Data != nil {
		data = h.Data.V
	}
	var what string
	switch h.Action {
	case "assigned":
		if data.AssigneeName != nil {
			what = "assigned it to " + plain(*data.AssigneeName)
		} else {
			what = "unassigned it"
		}
	case "merged":
		what = "merged an issue into it"
		if data.MergedTitle != nil {
			what = "merged " + sdkText(*data.MergedTitle) + " into it"
		}
	case "reopened":
		what = "reopened it"
	default:
		what = "marked it " + h.Action
	}
	fmt.Fprintf(b, "- %s: %s %s", when(h.CreatedAt), who, what)
	if data.APIKey != nil {
		fmt.Fprintf(b, " via API key %q", plain(*data.APIKey))
	}
	if data.Note != nil {
		// A note may repeat what an SDK sent: it is data too.
		fmt.Fprintf(b, ", note: %s", sdkText(*data.Note))
	}
	b.WriteString("\n")
}

func getEvent(c *call, in eventInput) (string, error) {
	s, issue, fromURL, err := c.issue(in.Project, in.Issue)
	if err != nil {
		return "", err
	}
	fingerprints, err := issueFingerprints(c, s, &issue)
	if err != nil {
		return "", err
	}
	which := strings.TrimSpace(in.Event)
	if which == "" {
		which = fromURL
	}
	var event telemetry.Event
	switch which {
	case "", "latest":
		event, err = telemetry.LatestEvent(c.ctx, s.Project.ID, fingerprints, nil)
	case "oldest":
		event, err = telemetry.OldestEvent(c.ctx, s.Project.ID, fingerprints)
	default:
		id := eventID(which)
		if id == "" {
			return "", failf("event must be latest, oldest, or an event id (32 hex characters).")
		}
		event, err = telemetry.FindEvent(c.ctx, s.Project.ID, fingerprints, id)
	}
	// Every event past the retention: the latest one kept with the issue,
	// alone, so it has no neighbors.
	if db.IsNotFound(err) && (which == "" || which == "latest") {
		if event, err = telemetry.KeptEvent(c.ctx, s.Project.ID, issue.ID); err == nil {
			var b strings.Builder
			fmt.Fprintf(&b, "# Event of issue #%d of %s: %s\n\nThe latest event, kept: the issue's other events are past the retention.\n\n",
				issue.ID, s.name(), sdkText(issue.Title))
			writeEvent(&b, c, s, &issue, telemetry.NewEventView(event, issue.FingerprintParts.V))
			return b.String(), nil
		}
	}
	if db.IsNotFound(err) {
		return "", failf("No such event in issue %d: events past the retention are gone.", issue.ID)
	}
	if err != nil {
		return "", err
	}
	neighbors, err := telemetry.EventNeighbors(c.ctx, s.Project.ID, fingerprints, event, nil)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Event of issue #%d of %s: %s\n\n", issue.ID, s.name(), sdkText(issue.Title))
	writeEvent(&b, c, s, &issue, telemetry.NewEventView(event, issue.FingerprintParts.V))
	b.WriteString("\n## Other events\n\n")
	for _, n := range []struct{ label, id string }{
		{"Previous", neighbors.Previous}, {"Next", neighbors.Next}, {"Oldest", neighbors.First}, {"Latest", neighbors.Latest},
	} {
		if n.id == "" || n.id == event.EventID {
			continue
		}
		fmt.Fprintf(&b, "- %s: %s\n", n.label, strings.ReplaceAll(n.id, "-", ""))
	}
	return b.String(), nil
}

// eventID reads an event id: a uuid with or without dashes, lower case.
func eventID(s string) string {
	s = strings.ToLower(strings.ReplaceAll(s, "-", ""))
	if len(s) != 32 || strings.Trim(s, "0123456789abcdef") != "" {
		return ""
	}
	return s
}

func updateIssues(c *call, in updateIssuesInput) (string, error) {
	if len(in.Issues) == 0 || len(in.Issues) > maxUpdate {
		return "", failf("Give 1 to %d issues.", maxUpdate)
	}
	if in.Status == "" && in.Assignee == "" {
		return "", failf("Give a status, an assignee, or both.")
	}
	if err := oneOf("status", in.Status, []string{"resolved", "ignored", "unresolved"}); err != nil {
		return "", err
	}
	if utf8.RuneCountInString(in.Note) > maxNote {
		return "", failf("The note is longer than %d characters.", maxNote)
	}
	var s scope
	ids := make([]int64, 0, len(in.Issues))
	for _, ref := range in.Issues {
		is, issue, _, err := c.issue(in.Project, ref)
		if err != nil {
			return "", err
		}
		if s.Project.ID != 0 && is.Project.ID != s.Project.ID {
			return "", failf("All the issues must be of one project.")
		}
		s = is
		ids = append(ids, issue.ID)
	}
	user := c.access.User
	if ok, err := auth.Allows(c.ctx, &user, models.TriageIssues(&s.Org)); err != nil {
		return "", err
	} else if !ok {
		return "", deniedf("Your role in %s doesn't let you change issues.", plain(s.Org.Name))
	}
	var assigneeID *int64
	switch in.Assignee {
	case "", "none":
	case "me":
		assigneeID = &user.ID
	default:
		id, err := memberByEmail(c, s.Org.ID, in.Assignee)
		if err != nil {
			return "", err
		}
		assigneeID = &id
	}
	if _, err := rate.Attempt(c.ctx, fmt.Sprintf("mcp-writes:%d", c.access.Key.ID), writeLimit); err != nil {
		if _, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			return "", limitedf("Too many changes with this API key (20 a minute): try again in a minute.")
		}
		return "", err
	}
	if err := actions.CountIssueChange(c.ctx, user.ID); err != nil {
		if _, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			return "", limitedf("Too many changes to issues by you (30 a minute, with the dashboard's): try again in a minute.")
		}
		return "", err
	}

	before, err := issueStates(c, s, ids)
	if err != nil {
		return "", err
	}
	actor := actions.Actor{UserID: user.ID, APIKey: c.access.Key.Name, Note: strings.TrimSpace(in.Note)}
	if in.Status != "" {
		if err := actions.SetIssueStatus(c.ctx, &s.Project, ids, models.IssueStatus(in.Status), actor); err != nil {
			return "", err
		}
	}
	if in.Assignee != "" {
		err := actions.AssignIssues(c.ctx, &s.Org, &s.Project, ids, assigneeID, actor)
		if errors.Is(err, actions.ErrNotMember) {
			return "", failf("The assignee is not a member of %s.", plain(s.Org.Name))
		}
		if err != nil {
			return "", err
		}
	}
	after, err := issueStates(c, s, ids)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Changes to issues of %s\n\n", s.name())
	changed := 0
	for _, id := range slices.Compact(slices.Sorted(slices.Values(ids))) {
		was, now := before[id], after[id]
		var parts []string
		if was.Status != now.Status {
			parts = append(parts, fmt.Sprintf("status %s → %s", was.Status, now.Status))
		}
		if was.Assignee != now.Assignee {
			parts = append(parts, fmt.Sprintf("assignee %s → %s", was.Assignee, now.Assignee))
		}
		if len(parts) == 0 {
			fmt.Fprintf(&b, "- #%d: unchanged (%s, %s)\n", id, now.Status, now.Assignee)
			continue
		}
		changed++
		fmt.Fprintf(&b, "- #%d: %s: %s\n", id, strings.Join(parts, ", "), c.link("%s/issues/%d", s.path(), id))
	}
	if changed > 0 {
		fmt.Fprintf(&b, "\n%d changed. The history says %q made the change via API key %q", changed, plain(user.Name), plain(c.access.Key.Name))
		if actor.Note != "" {
			b.WriteString(", with the note")
		}
		b.WriteString("; people and webhooks are notified as for the dashboard's changes.\n")
	} else {
		b.WriteString("\nNothing changed.\n")
	}
	return b.String(), nil
}

type issueState struct {
	ID       int64
	Status   string
	Assignee string
}

func issueStates(c *call, s scope, ids []int64) (map[int64]issueState, error) {
	rows, err := db.Select[issueState](c.ctx, `
		select i.id, i.status, coalesce(u.name, 'nobody') as assignee
		from issues i left join users u on u.id = i.assignee_id
		where i.project_id = ? and i.id in (?)`, s.Project.ID, db.In(ids))
	out := map[int64]issueState{}
	for _, r := range rows {
		r.Assignee = plain(r.Assignee)
		out[r.ID] = r
	}
	return out, err
}
