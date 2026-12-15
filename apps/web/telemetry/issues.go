// Package telemetry is the dashboard's read side of the telemetry
// (docs/architecture.md, "Viste delle issue"): hand-written SQL, every value
// bound, sort columns and filters from a whitelist, and a project_id in every
// query. web never writes telemetry.
package telemetry

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/pagination"
)

// IssueFilter is what the issue list shows. Normalize turns any value outside
// the whitelists into its default.
type IssueFilter struct {
	Status      string `json:"status"`
	Environment string `json:"environment"` // empty: any; NoEnvironment: events without one
	Period      string `json:"period"`
	Query       string `json:"query"`
	Sort        string `json:"sort"`
	// Assignee is "me", "none", a member's id, or empty for anyone; the
	// handler resolves it to AssigneeID against the organization's members.
	Assignee   string `json:"assignee"`
	AssigneeID int64  `json:"-"`
}

var (
	Statuses = []string{"unresolved", "resolved", "ignored", "all"}
	Periods  = map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "14d": 14 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "all": 0}
	Sorts    = []string{"last_seen", "first_seen", "times_seen"}
)

const maxQuery = 200

// sortColumns are the only text that enters the list's SQL from the request,
// and only as one of these constants.
var sortColumns = map[string]string{"last_seen": "i.last_seen", "first_seen": "i.first_seen", "times_seen": "i.times_seen"}

// NoEnvironment filters the events sent without an environment, stored as
// "". The query string turns an empty value into a missing one, so the
// filter needs a name for it; an environment really called "(none)" reads
// as none too.
const NoEnvironment = "(none)"

func (f IssueFilter) Normalize() IssueFilter {
	if !slices.Contains(Statuses, f.Status) {
		f.Status = "unresolved"
	}
	if _, ok := Periods[f.Period]; !ok {
		f.Period = "all"
	}
	if !slices.Contains(Sorts, f.Sort) {
		f.Sort = "last_seen"
	}
	f.Query = strings.TrimSpace(cut(f.Query, maxQuery))
	if len(f.Environment) > 200 {
		f.Environment = ""
	}
	return f
}

// IssueRow is an issue as the list shows it.
type IssueRow struct {
	ID           int64             `json:"id"`
	Fingerprint  string            `json:"-"`
	Title        string            `json:"title"`
	Culprit      string            `json:"culprit"`
	Level        string            `json:"level"`
	Platform     string            `json:"platform"`
	Status       string            `json:"status"`
	FirstSeen    time.Time         `json:"first_seen"`
	LastSeen     time.Time         `json:"last_seen"`
	TimesSeen    int64             `json:"times_seen"`
	AssigneeID   *int64            `json:"assignee_id"`
	AssigneeName *string           `json:"assignee_name"`
	Environments db.JSON[[]string] `json:"environments"`
}

// Issues lists a project's issues one keyset page at a time, ordered by the
// filter's column and then id, newest or largest first.
func Issues(ctx context.Context, projectID int64, f IssueFilter, now time.Time, page pagination.Page) (*pagination.CursorPaginator[IssueRow], error) {
	f = f.Normalize()
	column, ok := sortColumns[f.Sort]
	if !ok {
		column = sortColumns["last_seen"]
	}
	size := max(page.Size, 1)

	var sql strings.Builder
	args := []any{projectID}
	sql.WriteString(`
		select i.id, i.fingerprint, i.title, i.culprit, i.level, i.platform, i.status, i.first_seen, i.last_seen,
		       i.times_seen, i.assignee_id, u.name as assignee_name,
		       (select coalesce(json_agg(e.environment order by e.environment), '[]')
		        from (select environment from issue_environments where issue_id = i.id order by environment limit 20) e) as environments
		from issues i left join users u on u.id = i.assignee_id
		where i.project_id = ?`)
	if f.Status != "all" {
		sql.WriteString(` and i.status = ?`)
		args = append(args, f.Status)
	}
	if f.Environment != "" {
		env := f.Environment
		if env == NoEnvironment {
			env = ""
		}
		sql.WriteString(` and exists (select 1 from issue_environments e where e.issue_id = i.id and e.environment = ?)`)
		args = append(args, env)
	}
	if d := Periods[f.Period]; d > 0 {
		sql.WriteString(` and i.last_seen >= ?`)
		args = append(args, now.Add(-d))
	}
	switch {
	case f.Assignee == "none":
		sql.WriteString(` and i.assignee_id is null`)
	case f.AssigneeID > 0:
		sql.WriteString(` and i.assignee_id = ?`)
		args = append(args, f.AssigneeID)
	}
	if f.Query != "" {
		pattern := "%" + escapeLike(f.Query) + "%"
		sql.WriteString(` and (i.title ilike ? or i.culprit ilike ?)`)
		args = append(args, pattern, pattern)
	}

	before := page.Cursor.Before
	if value, id, ok := cursorOf(page.Cursor, f.Sort); ok {
		if before {
			sql.WriteString(` and (` + column + `, i.id) > (?, ?)`)
		} else {
			sql.WriteString(` and (` + column + `, i.id) < (?, ?)`)
		}
		args = append(args, value, id)
	} else {
		before = false
	}
	if before {
		sql.WriteString(` order by ` + column + ` asc, i.id asc limit ?`)
	} else {
		sql.WriteString(` order by ` + column + ` desc, i.id desc limit ?`)
	}
	args = append(args, size+1)

	rows, err := db.Select[IssueRow](ctx, sql.String(), args...)
	if err != nil {
		return nil, err
	}
	more := len(rows) > size
	rows = rows[:min(len(rows), size)]
	if before {
		slices.Reverse(rows)
	}

	var previous, next pagination.Cursor
	if len(rows) > 0 {
		firstRow, lastRow := rows[0], rows[len(rows)-1]
		if before {
			next = issueCursor(lastRow, f.Sort, false)
			if more {
				previous = issueCursor(firstRow, f.Sort, true)
			}
		} else {
			if more {
				next = issueCursor(lastRow, f.Sort, false)
			}
			if !page.Cursor.IsZero() {
				previous = issueCursor(firstRow, f.Sort, true)
			}
		}
	}
	return pagination.NewCursor(rows, page, previous, next).WithQueryString(), nil
}

// cursorOf reads a cursor of the list, which comes from the URL: values of
// the wrong type, or for another sort, start from the first page.
func cursorOf(c pagination.Cursor, sort string) (any, int64, bool) {
	id, ok := c.Values["id"].(int64)
	if !ok {
		return nil, 0, false
	}
	switch v := c.Values[sort].(type) {
	case time.Time:
		return v, id, sort != "times_seen"
	case int64:
		return v, id, sort == "times_seen"
	}
	return nil, 0, false
}

func issueCursor(row IssueRow, sort string, before bool) pagination.Cursor {
	var v any
	switch sort {
	case "first_seen":
		v = row.FirstSeen
	case "times_seen":
		v = row.TimesSeen
	default:
		v = row.LastSeen
	}
	return pagination.Cursor{Values: map[string]any{sort: v, "id": row.ID}, Before: before}
}

// eventIssue joins the events e to their issue: the one of their fingerprint
// or, for a fingerprint merged into another issue, that one (issue_aliases).
// The issue's id is issueOfEvent.
const (
	eventIssue = ` left join issue_aliases a on a.project_id = e.project_id and a.fingerprint = e.fingerprint
		left join issues own on own.project_id = e.project_id and own.fingerprint = e.fingerprint`
	issueOfEvent = `coalesce(a.issue_id, own.id)`
)

// IssueUsers counts the distinct users (by id) of the events of the given
// fingerprints, per issue: a merged fingerprint counts for the issue it went to.
func IssueUsers(ctx context.Context, projectID int64, fingerprints []string) (map[int64]int64, error) {
	out := map[int64]int64{}
	if len(fingerprints) == 0 {
		return out, nil
	}
	rows, err := db.Select[struct {
		IssueID int64 `db:"issue_id"`
		Users   int64 `db:"users"`
	}](ctx, `
		select `+issueOfEvent+` as issue_id, count(distinct e."user"->>'id') as users
		from events e`+eventIssue+`
		where e.project_id = ? and e.fingerprint in (?)
		group by 1`, projectID, db.In(fingerprints))
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.IssueID] = r.Users
	}
	return out, nil
}

// UnresolvedIssues counts a project's unresolved issues, for the navigation.
func UnresolvedIssues(ctx context.Context, projectID int64) (int64, error) {
	return db.SelectOne[int64](ctx, `select count(*) from issues where project_id = ? and status = 'unresolved'`, projectID)
}

// escapeLike makes %, _ and \ match themselves in an ILIKE pattern, whose
// escape character is the backslash.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// IssueEnvironment is how often an issue was seen in one environment.
type IssueEnvironment struct {
	Environment string    `json:"environment"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
	TimesSeen   int64     `json:"times_seen"`
}

func IssueEnvironments(ctx context.Context, projectID, issueID int64) ([]IssueEnvironment, error) {
	return db.Select[IssueEnvironment](ctx, `
		select e.environment, e.first_seen, e.last_seen, e.times_seen
		from issue_environments e join issues i on i.id = e.issue_id
		where i.project_id = ? and e.issue_id = ?
		order by e.times_seen desc, e.environment limit 50`, projectID, issueID)
}

// ProjectEnvironments lists the environments a project's issues were seen in, for the filter.
func ProjectEnvironments(ctx context.Context, projectID int64) ([]string, error) {
	return db.Select[string](ctx, `
		select distinct e.environment from issue_environments e join issues i on i.id = e.issue_id
		where i.project_id = ? order by e.environment limit 50`, projectID)
}

// ProjectStats is what the organization page shows for a project.
type ProjectStats struct {
	ProjectID  int64 `json:"project_id"`
	Unresolved int64 `json:"unresolved"`
	Events24h  int64 `json:"events_24h" db:"events_24h"`
}

func ProjectsStats(ctx context.Context, projectIDs []int64, now time.Time) ([]ProjectStats, error) {
	if len(projectIDs) == 0 {
		return []ProjectStats{}, nil
	}
	return db.Select[ProjectStats](ctx, `
		select p.id as project_id,
		       (select count(*) from issues i where i.project_id = p.id and i.status = 'unresolved') as unresolved,
		       (select count(*) from events e where e.project_id = p.id and e.ts >= ?) as events_24h
		from projects p where p.id in (?) order by p.id`, now.Add(-24*time.Hour), db.In(projectIDs))
}

// prefixedFilter qualifies the columns of a within filter on ts with an alias.
func prefixedFilter(alias, filter string) string {
	for _, c := range []string{"project_id", "ts", "environment"} {
		filter = strings.ReplaceAll(filter, " "+c+" ", " "+alias+"."+c+" ")
	}
	return filter
}
