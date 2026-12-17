package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/rate"

	"app/models"
)

var (
	// ErrIssueNotInProject is returned when one of the issues of a change is not in the project.
	ErrIssueNotInProject = errors.New("an issue is not in the project")
	// ErrNotMember is returned when the assignee is not a member of the organization.
	ErrNotMember = errors.New("the assignee is not a member of the organization")
)

// issueChangeLimit bounds how often a user changes the status or the
// assignee of issues, in the dashboard and through API keys together: each
// change may email people and post to webhooks (docs/security-review.md, 4D).
var issueChangeLimit = rate.PerMinute(30)

// CountIssueChange counts a change of issues by a user: past the limit, a
// *rate.TooManyAttemptsError, and the change must not happen.
func CountIssueChange(ctx context.Context, userID int64) error {
	_, err := rate.Attempt(ctx, fmt.Sprintf("issue-changes:%d", userID), issueChangeLimit)
	return err
}

var statusActions = map[models.IssueStatus]string{
	models.Resolved:   "resolved",
	models.Ignored:    "ignored",
	models.Unresolved: "reopened",
}

// Actor is who changes issues: a user, in the dashboard or through one of
// their API keys (APIKey, the key's name, with an optional Note).
type Actor struct {
	UserID int64
	APIKey string
	Note   string
}

// history is the data of the actor's line in the history, on top of data.
func (a Actor) history(data models.HistoryData) (any, error) {
	if a.APIKey != "" {
		data.APIKey = &a.APIKey
	}
	if a.Note != "" {
		data.Note = &a.Note
	}
	if data == (models.HistoryData{}) {
		return nil, nil
	}
	encoded, err := json.Marshal(data)
	return string(encoded), err
}

// SetIssueStatus resolves, ignores or reopens issues of a project, all or
// none: if any id is not in the project, nothing changes. Resolving sets
// resolved_at, which ingest compares with new events; the other statuses
// clear it. Each issue that changes gets a line in its history.
func SetIssueStatus(ctx context.Context, project *models.Project, ids []int64, status models.IssueStatus, actor Actor) error {
	userID := actor.UserID
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	return db.Transaction(ctx, func(ctx context.Context) error {
		found, err := db.Select[issueState](ctx,
			`select id, status from issues where project_id = ? and id in (?) order by id for update`, project.ID, db.In(ids))
		if err != nil {
			return err
		}
		if len(found) != len(ids) {
			return ErrIssueNotInProject
		}

		now := date.Now(ctx)
		var resolvedAt any
		if status == models.Resolved {
			resolvedAt = now
		}
		changed, err := db.Select[int64](ctx, `
			update issues set status = ?, resolved_at = ?, updated_at = ?
			where project_id = ? and id in (?) and status <> ?
			returning id`, status, resolvedAt, now, project.ID, db.In(ids), status)
		if err != nil || len(changed) == 0 {
			return err
		}
		action := statusActions[status]
		data, err := actor.history(models.HistoryData{})
		if err != nil {
			return err
		}
		_, err = db.Exec(ctx, `
			insert into issue_history (issue_id, user_id, action, data, created_at)
			select id, ?, ?, ?::jsonb, ? from issues where project_id = ? and id in (?)`,
			userID, action, data, now, project.ID, db.In(changed))
		if err != nil {
			return err
		}
		for _, issue := range found {
			if issue.Status == string(status) {
				continue
			}
			if err := addActivity(ctx, issue.ID, action, userID, models.ActivityData{PreviousStatus: issue.Status}, now); err != nil {
				return err
			}
		}
		return nil
	})
}

type issueState struct {
	ID         int64  `db:"id"`
	Status     string `db:"status"`
	AssigneeID *int64 `db:"assignee_id"`
}

// addActivity puts what a user did to an issue in the outbox, in the
// transaction of the action: it goes out only if the action commits.
func addActivity(ctx context.Context, issueID int64, kind string, actorID int64, data models.ActivityData, at time.Time) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `insert into issue_activity (issue_id, kind, actor_id, data, created_at) values (?, ?, ?, ?::jsonb, ?)`,
		issueID, kind, actorID, string(encoded), at)
	return err
}

// AssignIssues gives issues of a project to a member of the organization,
// or to nobody when assigneeID is nil, all or none: an id outside the
// project, or an assignee who isn't a member, changes nothing. assigned_by
// is who did it, or nobody once the issue has no assignee. Each issue that
// changes gets a line in its history.
func AssignIssues(ctx context.Context, org *models.Organization, project *models.Project, ids []int64, assigneeID *int64, actor Actor) error {
	userID := actor.UserID
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	return db.Transaction(ctx, func(ctx context.Context) error {
		var data models.HistoryData
		if assigneeID != nil {
			name, err := db.SelectOne[string](ctx, `
				select u.name from users u join organization_user ou on ou.user_id = u.id
				where ou.organization_id = ? and u.id = ?`, org.ID, *assigneeID)
			if db.IsNotFound(err) {
				return ErrNotMember
			}
			if err != nil {
				return err
			}
			data = models.HistoryData{AssigneeID: assigneeID, AssigneeName: &name}
		}
		found, err := db.Select[issueState](ctx,
			`select id, status, assignee_id from issues where project_id = ? and id in (?) order by id for update`, project.ID, db.In(ids))
		if err != nil {
			return err
		}
		if len(found) != len(ids) {
			return ErrIssueNotInProject
		}

		var assignedBy any
		if assigneeID != nil {
			assignedBy = userID
		}
		now := date.Now(ctx)
		changed, err := db.Select[int64](ctx, `
			update issues set assignee_id = ?, assigned_by = ?, updated_at = ?
			where project_id = ? and id in (?) and assignee_id is distinct from ?
			returning id`, assigneeID, assignedBy, now, project.ID, db.In(ids), assigneeID)
		if err != nil || len(changed) == 0 {
			return err
		}
		encoded, err := json.Marshal(data)
		if err != nil {
			return err
		}
		var history any = string(encoded)
		if actor.APIKey != "" || actor.Note != "" {
			if history, err = actor.history(data); err != nil {
				return err
			}
		}
		_, err = db.Exec(ctx, `
			insert into issue_history (issue_id, user_id, action, data, created_at)
			select id, ?, 'assigned', ?::jsonb, ? from issues where project_id = ? and id in (?)`,
			userID, history, now, project.ID, db.In(changed))
		if err != nil {
			return err
		}
		for _, issue := range found {
			if sameAssignee(issue.AssigneeID, assigneeID) {
				continue
			}
			data := models.ActivityData{PreviousAssigneeID: issue.AssigneeID, AssigneeID: assigneeID}
			if err := addActivity(ctx, issue.ID, models.ActivityAssigned, userID, data, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func sameAssignee(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// IssueHistory is what users did to an issue, oldest first.
func IssueHistory(ctx context.Context, issue *models.Issue) ([]models.IssueHistory, error) {
	return db.Select[models.IssueHistory](ctx, `
		select h.id, h.issue_id, h.user_id, u.name as user_name, h.action, h.data, h.created_at
		from issue_history h join issues i on i.id = h.issue_id left join users u on u.id = h.user_id
		where i.project_id = ? and h.issue_id = ?
		order by h.created_at, h.id limit 200`, issue.ProjectID, issue.ID)
}

// ErrMergeTooFew is returned when a merge names fewer than two issues of the project.
var ErrMergeTooFew = errors.New("merge needs two issues or more")

// MergeIssues merges issues of a project into the oldest by first_seen
// (docs/architecture.md, "Unione delle issue"), in one transaction, and
// returns the one that stays. Each merged issue's fingerprint, and those
// already merged into it, become aliases of the one that stays, so ingest
// sends their events there; counts, releases and environments add up; the
// history says what was merged; the merged issues are deleted. The issues
// are locked in id order: two merges that cross wait for each other, and the
// second finds an issue gone and stops, so no alias points to a deleted
// issue. All or nothing: an id outside the project changes nothing.
func MergeIssues(ctx context.Context, project *models.Project, ids []int64, userID int64) (models.Issue, error) {
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	return db.TransactionValue(ctx, func(ctx context.Context) (models.Issue, error) {
		issues, err := db.Select[models.Issue](ctx,
			`select * from issues where project_id = ? and id in (?) order by id for update`, project.ID, db.In(ids))
		if err != nil {
			return models.Issue{}, err
		}
		if len(issues) != len(ids) {
			return models.Issue{}, ErrIssueNotInProject
		}
		if len(issues) < 2 {
			return models.Issue{}, ErrMergeTooFew
		}
		slices.SortStableFunc(issues, func(a, b models.Issue) int {
			if c := a.FirstSeen.Compare(b.FirstSeen); c != 0 {
				return c
			}
			return int(a.ID - b.ID)
		})
		target, merged := issues[0], issues[1:]
		now := date.Now(ctx)
		for _, b := range merged {
			parts, err := json.Marshal(b.FingerprintParts.V)
			if err != nil {
				return target, err
			}
			for _, sql := range []struct {
				query string
				args  []any
			}{
				{`update issue_aliases set issue_id = ? where project_id = ? and issue_id = ?`, []any{target.ID, project.ID, b.ID}},
				{`insert into issue_aliases (project_id, fingerprint, issue_id, fingerprint_parts, title, created_at)
					values (?, ?, ?, ?::jsonb, ?, ?)
					on conflict (project_id, fingerprint) do update set issue_id = excluded.issue_id`,
					// An issue reborn from an alias (a batch of ingest that raced a merge) merges again.
					[]any{project.ID, b.Fingerprint, target.ID, string(parts), b.Title, now}},
				{`insert into issue_environments (issue_id, environment, first_seen, last_seen, times_seen)
					select ?, environment, first_seen, last_seen, times_seen from issue_environments where issue_id = ?
					on conflict (issue_id, environment) do update set
						first_seen = least(issue_environments.first_seen, excluded.first_seen),
						last_seen = greatest(issue_environments.last_seen, excluded.last_seen),
						times_seen = issue_environments.times_seen + excluded.times_seen`, []any{target.ID, b.ID}},
				// The newer of the two kept latest events stays with the target.
				{`insert into issue_last_events (issue_id, project_id, event_id, ts, received_at, level, platform,
						environment, release, trace_id, payload)
					select ?, project_id, event_id, ts, received_at, level, platform, environment, release, trace_id, payload
					from issue_last_events where project_id = ? and issue_id = ?
					on conflict (issue_id) do update set
						event_id = excluded.event_id, ts = excluded.ts, received_at = excluded.received_at,
						level = excluded.level, platform = excluded.platform, environment = excluded.environment,
						release = excluded.release, trace_id = excluded.trace_id, payload = excluded.payload
					where issue_last_events.ts < excluded.ts`, []any{target.ID, project.ID, b.ID}},
				{`delete from issues where project_id = ? and id = ?`, []any{project.ID, b.ID}},
			} {
				if _, err := db.Exec(ctx, sql.query, sql.args...); err != nil {
					return target, err
				}
			}
			title := b.Title
			data, err := json.Marshal(models.HistoryData{MergedIssueID: &b.ID, MergedTitle: &title})
			if err != nil {
				return target, err
			}
			if _, err := db.Exec(ctx, `insert into issue_history (issue_id, user_id, action, data, created_at)
				values (?, nullif(?, 0), 'merged', ?::jsonb, ?)`, target.ID, userID, string(data), now); err != nil {
				return target, err
			}
		}
		// Counts, first and last seen, and the releases at both ends, over all of them.
		if _, err := db.Exec(ctx, `
			update issues set times_seen = ?, first_seen = ?, last_seen = ?,
				first_release = ?, last_release = ?, updated_at = ?
			where id = ?`, mergedTimesSeen(issues), issues[0].FirstSeen, lastSeen(issues),
			issues[0].FirstRelease, lastRelease(issues), now, target.ID); err != nil {
			return target, err
		}
		return db.SelectOne[models.Issue](ctx, `select * from issues where id = ?`, target.ID)
	})
}

func mergedTimesSeen(issues []models.Issue) int64 {
	var n int64
	for _, i := range issues {
		n += i.TimesSeen
	}
	return n
}

func lastSeen(issues []models.Issue) time.Time {
	last := issues[0].LastSeen
	for _, i := range issues {
		if i.LastSeen.After(last) {
			last = i.LastSeen
		}
	}
	return last
}

// lastRelease is the last release of the issue seen last that has one.
func lastRelease(issues []models.Issue) *string {
	var release *string
	var at time.Time
	for _, i := range issues {
		if i.LastRelease != nil && !i.LastSeen.Before(at) {
			release, at = i.LastRelease, i.LastSeen
		}
	}
	return release
}
