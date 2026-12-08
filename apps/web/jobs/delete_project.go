package jobs

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queue"
)

// DeleteProject deletes a project whose deletion was requested, with its
// telemetry and issues. Each step is idempotent, so a retry resumes where a
// failed attempt stopped. events and client_outcomes have no foreign key to
// projects, so they are deleted here explicitly; issue_activity,
// issue_environments and issue_history go with their issues, alert_rules and
// alert_deliveries with the project.
type DeleteProject struct {
	ProjectID int64
}

func (DeleteProject) JobName() string { return "projects.delete" }

func (DeleteProject) JobOptions() queue.Options {
	return queue.Options{
		Tries:   5,
		Backoff: []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute},
		Timeout: 30 * time.Minute,
	}
}

func (j DeleteProject) Handle(ctx context.Context) error {
	requested, err := db.SelectOne[bool](ctx,
		`select exists(select 1 from projects where id = ? and deletion_requested_at is not null)`, j.ProjectID)
	if err != nil || !requested {
		return err
	}
	for _, sql := range []string{
		`delete from events where project_id = ?`,
		`delete from client_outcomes where project_id = ?`,
		`delete from issues where project_id = ?`,
		`delete from projects where id = ?`,
	} {
		if _, err := db.Exec(ctx, sql, j.ProjectID); err != nil {
			return err
		}
	}
	return nil
}
