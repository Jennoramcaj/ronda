package telemetry

import (
	"context"
	"slices"
	"time"

	"go.laravel.com/db"
)

// Event is a stored event of an issue.
type Event struct {
	EventID     string    `db:"event_id"`
	TS          time.Time `db:"ts"`
	ReceivedAt  time.Time `db:"received_at"`
	Level       string    `db:"level"`
	Platform    string    `db:"platform"`
	Environment string    `db:"environment"`
	Release     string    `db:"release"`
	TraceID     string    `db:"trace_id"`
	Payload     []byte    `db:"payload"`
}

const eventColumns = `event_id::text as event_id, ts, received_at, level, platform,
	coalesce(environment, '') as environment, coalesce(release, '') as release,
	coalesce(replace(trace_id::text, '-', ''), '') as trace_id, payload::text as payload`

// LatestEvent is an issue's most recent event, or db.IsNotFound. fingerprints
// are the issue's: its own and the merged ones (IssueFingerprints).
func LatestEvent(ctx context.Context, projectID int64, fingerprints []string, in *Range) (Event, error) {
	when, args := eventWindow(in)
	return db.SelectOne[Event](ctx, `select `+eventColumns+` from events
		where project_id = ? and fingerprint in (?)`+when+` order by ts desc, event_id desc limit 1`,
		append([]any{projectID, db.In(fingerprints)}, args...)...)
}

// OldestEvent is an issue's first event still kept, or db.IsNotFound.
func OldestEvent(ctx context.Context, projectID int64, fingerprints []string) (Event, error) {
	return db.SelectOne[Event](ctx, `select `+eventColumns+` from events
		where project_id = ? and fingerprint in (?) order by ts asc, event_id asc limit 1`, projectID, db.In(fingerprints))
}

// eventWindow limits the events of an issue to a range, or not at all when
// in is nil: the condition is fixed text, the bounds its arguments.
func eventWindow(in *Range) (string, []any) {
	if in == nil {
		return "", nil
	}
	return ` and ts >= ? and ts < ?`, []any{in.Start, in.End}
}

// FindEvent is the event with that id, only if it belongs to the issue:
// another issue's event is db.IsNotFound, as a missing one.
func FindEvent(ctx context.Context, projectID int64, fingerprints []string, eventID string) (Event, error) {
	return db.SelectOne[Event](ctx, `select `+eventColumns+` from events
		where project_id = ? and event_id = ?::uuid and fingerprint in (?) limit 1`, projectID, eventID, db.In(fingerprints))
}

// Neighbors are the event ids around an event of an issue, in (ts, event_id)
// order. Empty when there is none in that direction.
type Neighbors struct {
	First    string `json:"first"`
	Previous string `json:"previous"`
	Next     string `json:"next"`
	Latest   string `json:"latest"`
}

func EventNeighbors(ctx context.Context, projectID int64, fingerprints []string, e Event, within *Range) (Neighbors, error) {
	in := db.In(fingerprints)
	when, w := eventWindow(within)
	return db.SelectOne[Neighbors](ctx, `
		select
			coalesce((select event_id::text from events where project_id = ? and fingerprint in (?)`+when+`
			          order by ts asc, event_id asc limit 1), '') as first,
			coalesce((select event_id::text from events where project_id = ? and fingerprint in (?)`+when+` and (ts, event_id) < (?, ?::uuid)
			          order by ts desc, event_id desc limit 1), '') as previous,
			coalesce((select event_id::text from events where project_id = ? and fingerprint in (?)`+when+` and (ts, event_id) > (?, ?::uuid)
			          order by ts asc, event_id asc limit 1), '') as next,
			coalesce((select event_id::text from events where project_id = ? and fingerprint in (?)`+when+`
			          order by ts desc, event_id desc limit 1), '') as latest`,
		slices.Concat([]any{projectID, in}, w,
			[]any{projectID, in}, w, []any{e.TS, e.EventID},
			[]any{projectID, in}, w, []any{e.TS, e.EventID},
			[]any{projectID, in}, w)...)
}

// MergedFingerprint is the fingerprint of an issue merged into another.
type MergedFingerprint struct {
	IssueID          int64             `json:"-" db:"issue_id"`
	Fingerprint      string            `json:"-"`
	FingerprintParts db.JSON[[]string] `json:"fingerprint_parts" db:"fingerprint_parts"`
	Title            string            `json:"title"`
	MergedAt         time.Time         `json:"merged_at" db:"created_at"`
}

// MergedFingerprints are the fingerprints merged into issues of a project,
// by issue, oldest merge first.
func MergedFingerprints(ctx context.Context, projectID int64, issueIDs []int64) (map[int64][]MergedFingerprint, error) {
	out := map[int64][]MergedFingerprint{}
	if len(issueIDs) == 0 {
		return out, nil
	}
	rows, err := db.Select[MergedFingerprint](ctx, `
		select issue_id, fingerprint, fingerprint_parts, title, created_at from issue_aliases
		where project_id = ? and issue_id in (?) order by created_at, fingerprint`, projectID, db.In(issueIDs))
	for _, r := range rows {
		out[r.IssueID] = append(out[r.IssueID], r)
	}
	return out, err
}

// IssueFingerprints are an issue's own fingerprint and the merged ones.
func IssueFingerprints(own string, merged []MergedFingerprint) []string {
	out := []string{own}
	for _, m := range merged {
		out = append(out, m.Fingerprint)
	}
	return out
}
