package telemetry

import (
	"context"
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

// LatestEvent is an issue's most recent event, or db.IsNotFound.
func LatestEvent(ctx context.Context, projectID int64, fingerprint string) (Event, error) {
	return db.SelectOne[Event](ctx, `select `+eventColumns+` from events
		where project_id = ? and fingerprint = ? order by ts desc, event_id desc limit 1`, projectID, fingerprint)
}

// FindEvent is the event with that id, only if it belongs to the issue:
// another issue's event is db.IsNotFound, as a missing one.
func FindEvent(ctx context.Context, projectID int64, fingerprint, eventID string) (Event, error) {
	return db.SelectOne[Event](ctx, `select `+eventColumns+` from events
		where project_id = ? and event_id = ?::uuid and fingerprint = ? limit 1`, projectID, eventID, fingerprint)
}

// Neighbors are the event ids around an event of an issue, in (ts, event_id)
// order. Empty when there is none in that direction.
type Neighbors struct {
	First    string `json:"first"`
	Previous string `json:"previous"`
	Next     string `json:"next"`
	Latest   string `json:"latest"`
}

func EventNeighbors(ctx context.Context, projectID int64, fingerprint string, e Event) (Neighbors, error) {
	return db.SelectOne[Neighbors](ctx, `
		select
			coalesce((select event_id::text from events where project_id = ? and fingerprint = ?
			          order by ts asc, event_id asc limit 1), '') as first,
			coalesce((select event_id::text from events where project_id = ? and fingerprint = ? and (ts, event_id) < (?, ?::uuid)
			          order by ts desc, event_id desc limit 1), '') as previous,
			coalesce((select event_id::text from events where project_id = ? and fingerprint = ? and (ts, event_id) > (?, ?::uuid)
			          order by ts asc, event_id asc limit 1), '') as next,
			coalesce((select event_id::text from events where project_id = ? and fingerprint = ?
			          order by ts desc, event_id desc limit 1), '') as latest`,
		projectID, fingerprint,
		projectID, fingerprint, e.TS, e.EventID,
		projectID, fingerprint, e.TS, e.EventID,
		projectID, fingerprint)
}
