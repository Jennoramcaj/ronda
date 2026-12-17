package jobs

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queue"
)

// DeleteProject deletes a project whose deletion was requested, with its
// telemetry and issues. Each step is idempotent, so a retry resumes where a
// failed attempt stopped. Telemetry tables have no foreign key to projects,
// so they are deleted here explicitly; issue_activity, issue_environments,
// issue_last_events and issue_history go with their issues, alert_rules,
// alert_deliveries and monitors (with monitor_activity) with the project.
//
// Deleting raw rows only invalidates the continuous aggregates: a refresh
// recomputes the buckets inside its window (the last hours), while older
// buckets would keep the project's names and counts until their retention.
// So the project's rows are deleted from each aggregate's materialization
// hypertable too, which the owner role can write.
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
		`delete from transactions where project_id = ?`,
		`delete from spans where project_id = ?`,
		`delete from span_groups where project_id = ?`,
		`delete from query_repeats where project_id = ?`,
		`delete from check_ins where project_id = ?`,
		`delete from logs where project_id = ?`,
		`delete from session_updates where project_id = ?`,
	} {
		if _, err := db.Exec(ctx, sql, j.ProjectID); err != nil {
			return err
		}
	}
	if err := deleteFromAggregates(ctx, j.ProjectID); err != nil {
		return err
	}
	for _, sql := range []string{
		`delete from issues where project_id = ?`,
		`delete from projects where id = ?`,
	} {
		if _, err := db.Exec(ctx, sql, j.ProjectID); err != nil {
			return err
		}
	}
	return nil
}

func deleteFromAggregates(ctx context.Context, projectID int64) error {
	tables, err := db.Select[string](ctx, `
		select format('%I.%I', materialization_hypertable_schema, materialization_hypertable_name)
		from timescaledb_information.continuous_aggregates
		where view_schema = 'aggregates'`)
	if err != nil {
		return err
	}
	for _, table := range tables {
		if _, err := db.Exec(ctx, `delete from `+table+` where project_id = ?`, projectID); err != nil {
			return err
		}
	}
	return nil
}
