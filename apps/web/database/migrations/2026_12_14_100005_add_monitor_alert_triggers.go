package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addMonitorAlertTriggers lets the default rules of existing projects, those
// still as created, alert on missed and failed monitors too
// (docs/architecture.md, "Job, monitor e log").
func addMonitorAlertTriggers(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		update alert_rules
		set triggers = array['new', 'regressed', 'monitor_missed', 'monitor_failed'], updated_at = now()
		where name = 'New issues and regressions' and triggers @> array['new', 'regressed']
		  and triggers <@ array['new', 'regressed']
	`)
	return err
}
