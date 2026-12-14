package migrations

import (
	"context"

	"go.laravel.com/db"
)

// grantRondaIngest creates the role the ingestion service connects as and
// gives it only what ingest reads and writes, column by column where it
// writes metadata (docs/architecture.md, "Infrastruttura"). Each grant is a
// row, with its reason, in apps/ingest/README.md: TestIntegrationIngestGrants
// compares them, and ingest checks at start that it sees every column it
// uses. The SELECT columns are those Postgres asks for in the WHERE, ON
// CONFLICT, DO UPDATE and RETURNING clauses of ingest's statements.
//
// The role is NOLOGIN: password and LOGIN are set by hand at deploy. In
// production deploy/db-setup.sql creates it, since ronda can't create roles;
// here it is created only when missing (a database of development or tests,
// migrated as a superuser).
// After the first deploy a migration that adds a column ingest uses adds its
// grant too.
func grantRondaIngest(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		do $$
		begin
			if not exists (select from pg_roles where rolname = 'ronda_ingest') then
				create role ronda_ingest nologin;
			end if;
		exception when duplicate_object then
			null; -- created meanwhile by a concurrent migration
		end
		$$;
	`)
	if err != nil {
		return err
	}

	_, err = db.Exec(ctx, `
		-- The staging tables of each batch are temporary tables.
		do $$
		begin
			execute format('grant connect, temporary on database %I to ronda_ingest', current_database());
		end
		$$;
		grant usage on schema public to ronda_ingest;

		-- The key cache: projects, rate limits, origins, active keys, and the events retention.
		grant select (id, allowed_origins, errors_per_minute, transactions_per_minute, logs_per_minute) on projects to ronda_ingest;
		grant select (project_id, public_key, revoked_at) on project_keys to ronda_ingest;
		grant select (events_days) on instance_settings to ronda_ingest;

		-- Issues: the upsert, the regression, the outbox, the merged fingerprints.
		grant insert (project_id, fingerprint, fingerprint_parts, title, culprit, level, platform,
		              first_seen, last_seen, times_seen, first_release, last_release, created_at, updated_at)
			on issues to ronda_ingest;
		grant update (status, last_seen, times_seen, last_release, updated_at, resolved_at, regressed_at) on issues to ronda_ingest;
		grant select (id, project_id, fingerprint, status, last_seen, times_seen, last_release, created_at, resolved_at)
			on issues to ronda_ingest;
		grant insert (issue_id, environment, first_seen, last_seen, times_seen),
		      update (first_seen, last_seen, times_seen),
		      select (issue_id, environment, first_seen, last_seen, times_seen)
			on issue_environments to ronda_ingest;
		grant insert (issue_id, kind, environments) on issue_activity to ronda_ingest;
		grant select (project_id, fingerprint, issue_id) on issue_aliases to ronda_ingest;
		grant usage on sequence issues_id_seq, issue_activity_id_seq to ronda_ingest;

		-- Telemetry: every hypertable is written whole from a staging table; the
		-- SELECT columns are the unique keys of ON CONFLICT DO NOTHING.
		grant insert on events, client_outcomes, transactions, spans, span_groups, query_repeats, check_ins, logs, session_updates
			to ronda_ingest;
		grant select (project_id, event_id, ts) on events to ronda_ingest;
		grant update (quantity), select (bucket, project_id, source, category, reason, quantity) on client_outcomes to ronda_ingest;
		grant select (project_id, trace_id, segment_id, ts) on transactions to ronda_ingest;
		grant select (project_id, segment_id, span_id, ts) on spans to ronda_ingest;
		grant select (project_id, group_hash) on span_groups to ronda_ingest;
		grant select (project_id, segment_id, group_hash, ts) on query_repeats to ronda_ingest;
		grant select (project_id, check_in_id, status, ts) on check_ins to ronda_ingest;
		grant select (project_id, id, ts) on logs to ronda_ingest;
		grant select (project_id, key, ts) on session_updates to ronda_ingest;

		-- Monitors: created on their first check-in, configuration and last
		-- check-in from the SDK. state, next_expected_at, evaluated_at and muted
		-- are the worker's and the dashboard's.
		grant insert (project_id, environment, slug) on monitors to ronda_ingest;
		grant update (schedule_type, schedule_value, schedule_unit, timezone, checkin_margin, max_runtime,
			last_checkin_at, last_status, updated_at) on monitors to ronda_ingest;
		grant select (id, project_id, environment, slug, last_checkin_at) on monitors to ronda_ingest;
		grant usage on sequence monitors_id_seq to ronda_ingest;
	`)
	return err
}
