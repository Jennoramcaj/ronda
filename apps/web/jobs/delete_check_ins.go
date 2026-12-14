package jobs

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queue"
)

// DeleteCheckIns deletes the check-ins of a deleted monitor: web never
// writes telemetry, so the worker does it. The monitor's next check-in
// creates it again, with a new id, so these rows would stay orphans until
// the retention.
type DeleteCheckIns struct {
	ProjectID, MonitorID int64
}

func (DeleteCheckIns) JobName() string { return "monitors.delete_check_ins" }

func (DeleteCheckIns) JobOptions() queue.Options {
	return queue.Options{Tries: 5, Backoff: []time.Duration{time.Minute, 5 * time.Minute}, Timeout: 10 * time.Minute}
}

func (j DeleteCheckIns) Handle(ctx context.Context) error {
	_, err := db.Exec(ctx, `delete from check_ins where project_id = ? and monitor_id = ?`, j.ProjectID, j.MonitorID)
	return err
}
