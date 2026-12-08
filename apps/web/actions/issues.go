package actions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/models"
)

var (
	// ErrIssueNotInProject is returned when one of the issues of a change is not in the project.
	ErrIssueNotInProject = errors.New("an issue is not in the project")
	// ErrNotMember is returned when the assignee is not a member of the organization.
	ErrNotMember = errors.New("the assignee is not a member of the organization")
)

var statusActions = map[models.IssueStatus]string{
	models.Resolved:   "resolved",
	models.Ignored:    "ignored",
	models.Unresolved: "reopened",
}

// SetIssueStatus resolves, ignores or reopens issues of a project, all or
// none: if any id is not in the project, nothing changes. Resolving sets
// resolved_at, which ingest compares with new events; the other statuses
// clear it. Each issue that changes gets a line in its history.
func SetIssueStatus(ctx context.Context, project *models.Project, ids []int64, status models.IssueStatus, userID int64) error {
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	return db.Transaction(ctx, func(ctx context.Context) error {
		found, err := db.Select[int64](ctx,
			`select id from issues where project_id = ? and id in (?) order by id for update`, project.ID, db.In(ids))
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
		_, err = db.Exec(ctx, `
			insert into issue_history (issue_id, user_id, action, created_at)
			select id, ?, ?, ? from issues where project_id = ? and id in (?)`,
			userID, statusActions[status], now, project.ID, db.In(changed))
		return err
	})
}

// AssignIssue gives an issue to a member of the organization, or to nobody
// when assigneeID is nil.
func AssignIssue(ctx context.Context, org *models.Organization, issue *models.Issue, assigneeID *int64, userID int64) error {
	data := map[string]any{"assignee_id": nil, "assignee_name": nil}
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
		data["assignee_id"], data["assignee_name"] = *assigneeID, name
	}
	if equal(issue.AssigneeID, assigneeID) {
		return nil
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx)
		if _, err := db.Exec(ctx, `update issues set assignee_id = ?, updated_at = ? where project_id = ? and id = ?`,
			assigneeID, now, issue.ProjectID, issue.ID); err != nil {
			return err
		}
		_, err := db.Exec(ctx, `insert into issue_history (issue_id, user_id, action, data, created_at)
			values (?, ?, 'assigned', ?::jsonb, ?)`, issue.ID, userID, string(encoded), now)
		return err
	})
}

// IssueHistory is what users did to an issue, oldest first.
func IssueHistory(ctx context.Context, issue *models.Issue) ([]models.IssueHistory, error) {
	return db.Select[models.IssueHistory](ctx, `
		select h.id, h.issue_id, h.user_id, u.name as user_name, h.action, h.data::text as data, h.created_at
		from issue_history h join issues i on i.id = h.issue_id left join users u on u.id = h.user_id
		where i.project_id = ? and h.issue_id = ?
		order by h.created_at, h.id limit 200`, issue.ProjectID, issue.ID)
}

func equal(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
