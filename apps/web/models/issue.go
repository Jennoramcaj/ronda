package models

import (
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
)

// Issue is a group of events with the same fingerprint. ingest creates and
// counts issues; web changes their status and assignee.
type Issue struct {
	ID               int64             `json:"id"`
	ProjectID        int64             `json:"-"`
	Fingerprint      string            `json:"-"`
	FingerprintParts db.JSON[[]string] `json:"fingerprint_parts"`
	Title            string            `json:"title"`
	Culprit          string            `json:"culprit"`
	Level            string            `json:"level"`
	Platform         string            `json:"platform"`
	Status           IssueStatus       `json:"status"`
	FirstSeen        time.Time         `json:"first_seen"`
	LastSeen         time.Time         `json:"last_seen"`
	TimesSeen        int64             `json:"times_seen"`
	FirstRelease     *string           `json:"first_release"`
	LastRelease      *string           `json:"last_release"`
	AssigneeID       *int64            `json:"assignee_id"`
	AssignedBy       *int64            `json:"assigned_by"`
	ResolvedAt       *time.Time        `json:"resolved_at"`
	RegressedAt      *time.Time        `json:"regressed_at"`
	CreatedAt        time.Time         `json:"-"`
	UpdatedAt        time.Time         `json:"-"`
}

type IssueStatus string

const (
	Unresolved IssueStatus = "unresolved"
	Resolved   IssueStatus = "resolved"
	Ignored    IssueStatus = "ignored"
)

var IssueStatuses = []IssueStatus{Unresolved, Resolved, Ignored}

// IssueHistory is something a user did to an issue.
type IssueHistory struct {
	ID        int64                 `json:"id"`
	IssueID   int64                 `json:"-"`
	UserID    *int64                `json:"user_id"`
	UserName  *string               `json:"user_name" db:"user_name"`
	Action    string                `json:"action"`
	Data      *db.JSON[HistoryData] `json:"data"`
	CreatedAt time.Time             `json:"created_at"`
}

// HistoryData is the data of a line of the history: of an "assigned" one,
// who got the issue, or nobody; of a "merged" one, the issue merged into it;
// of a change through an API key, the key and the note.
type HistoryData struct {
	AssigneeID    *int64  `json:"assignee_id"`
	AssigneeName  *string `json:"assignee_name"`
	MergedIssueID *int64  `json:"merged_issue_id,omitempty"`
	MergedTitle   *string `json:"merged_title,omitempty"`
	// APIKey is the name of the key a change came through (the MCP server),
	// and Note what its caller wrote about it: shown as text.
	APIKey *string `json:"api_key,omitempty"`
	Note   *string `json:"note,omitempty"`
}

// MergeIssues lets admins and owners merge issues: unlike triage, it can't be undone.
func MergeIssues(org *Organization) auth.Ability[User] {
	return withRole(org, Admin)
}

// TriageIssues lets every member resolve, ignore, reopen and assign issues.
func TriageIssues(org *Organization) auth.Ability[User] {
	return withRole(org, Member)
}
