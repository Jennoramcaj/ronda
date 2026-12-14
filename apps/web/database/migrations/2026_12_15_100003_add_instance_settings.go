package migrations

import (
	"context"

	"go.laravel.com/db"
)

// addInstanceSettings keeps the retention of the instance, one row, with its
// bounds as constraints (docs/architecture.md, "Retention"): the defaults are
// those of the policies the earlier migrations created. ingest reads the
// events retention at each key reload. It also adds users.last_login_at,
// shown in the admin area.
func addInstanceSettings(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		create table instance_settings (
			id                smallint primary key default 1 check (id = 1),
			spans_days        integer not null default 7   check (spans_days between 1 and 30),
			events_days       integer not null default 30  check (events_days between 7 and 90),
			transactions_days integer not null default 30  check (transactions_days between 7 and 90),
			logs_days         integer not null default 30  check (logs_days between 7 and 90),
			check_ins_days    integer not null default 30  check (check_ins_days between 7 and 90),
			minute_days       integer not null default 30  check (minute_days between 7 and 90),
			hour_days         integer not null default 395 check (hour_days between 30 and 400),
			day_days          integer not null default 395 check (day_days between 90 and 800),
			updated_by        bigint references users (id) on delete set null,
			updated_at        timestamptz,
			check (hour_days >= minute_days and day_days >= hour_days)
		);
		insert into instance_settings default values;
		grant select (events_days) on instance_settings to ronda_ingest;

		alter table users add column last_login_at timestamptz;
	`)
	return err
}
