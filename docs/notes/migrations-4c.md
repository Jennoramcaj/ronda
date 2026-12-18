# Migration chain rewritten (4C)

Before the first deploy the chain in `apps/web/database/migrations` was rewritten once, for the last time:
from here on migrations are additive only (`CLAUDE.md`, `docs/architecture.md` § Release, migrations and
backup).

## Before and after

Before: 3 framework migrations and 27 of ours, written phase by phase from 1A to 4B, with columns
added to tables created elsewhere, aggregates dropped and recreated (2B, 2C), hourly aggregates created
`materialized_only = true` and changed later, `GRANT`s for `ronda_ingest` scattered across 14 files, and two
data-only migrations (default channels and rules for existing organizations and projects, monitor triggers in
existing rules), useless on a new installation.

After: the 3 framework ones, unchanged, and 13 of ours, one per domain in dependency order:

| Migration | Content | Transaction |
|---|---|---|
| `2026_12_16_100000_create_account_tables` | `users` columns (admin, 2FA, last login), single admin, `organizations`, `organization_user`, `invitations`, `email_changes`, `instance_settings` | yes |
| `2026_12_16_100001_create_project_tables` | `projects` with origins, deletion, N+1 threshold and rate limit; `project_keys` | yes |
| `2026_12_16_100002_create_issue_tables` | `issues`, `issue_activity`, `issue_environments`, `issue_history`, `issue_aliases` | yes |
| `2026_12_16_100003_create_alert_tables` | `alert_channels`, `alert_rules`, `alert_rule_channel`, `alert_deliveries` | yes |
| `2026_12_16_100004_create_error_telemetry_tables` | check for `timescaledb_toolkit`, `events`, `client_outcomes` | yes |
| `2026_12_16_100005_create_trace_tables` | `transactions` (with the job columns), `spans`, `span_groups`, `query_repeats` | yes |
| `2026_12_16_100006_create_trace_aggregates` | `aggregates` schema; `transaction_stats`, `span_stats`, `issue_counts`, `job_stats` with compression and policies | no |
| `2026_12_16_100007_create_monitor_tables` | `monitors`, `check_ins`, `monitor_activity` | yes |
| `2026_12_16_100008_create_log_tables` | `logs` | yes |
| `2026_12_16_100009_create_log_aggregates` | `log_counts_1m` | no |
| `2026_12_16_100010_create_session_tables` | `session_updates` | yes |
| `2026_12_16_100011_create_session_aggregates` | `session_stats` | no |
| `2026_12_16_100012_grant_ronda_ingest` | the `ronda_ingest` role and all its permissions, in the order of `apps/ingest/README.md` | yes |

Every object is created once in its final form, with the columns in the order the old chain left them
(columns added later stay at the end), so the schema is the same down to the details. The
aggregate migrations run without a transaction, with idempotent statements, and add the policies
after enabling compression (`withoutJobs`). The toolkit check moved from the trace migration
to the error telemetry one: an installation without the toolkit stops before
creating any hypertable (tested: a database from `template0` with only `timescaledb`, migration
4 fails with the message pointing to `db-setup.sql` and no hypertable is left).

## Schema snapshot

`tools/schema-snapshot.sh <database>` creates an empty database on the development TimescaleDB, applies the
chain and prints, normalized:

- `pg_dump --schema-only -n public` (tables, indexes, constraints, sequences, `GRANT`s), with the blocks sorted
  and without the random token of `\restrict`;
- from `timescaledb_information`: hypertables, dimensions, compression settings, continuous aggregates
  with their definition, jobs and policies with their parameters (intervals, configuration, owner, check);
- the indexes of the aggregates' materialization hypertables;
- role, privileges on database and schemas, permissions on tables, columns and sequences of `ronda_ingest` in
  every schema (including the internal compression hypertables), extensions, the `instance_settings` row.

Generated ids (hypertable, chunk, job, materialization and compression hypertables) are
replaced, and the absolute job times (`initial_start`, `next_start`) excluded.

## Comparison

| | Old chain (36620ef) | New chain |
|---|---|---|
| Snapshot lines | 1,692 | 1,692 |
| sha256 | `db1b0480…5d1286` | `db1b0480…5d1286` |
| `diff` | | **no differences** |

The only differences between the two databases are the names in the `migrations` table, which the snapshot does not
contain (it is data, not schema). The snapshot is in [`schema-snapshot.txt`](schema-snapshot.txt).

**The snapshot sees differences:** two deliberate changes to the new chain (removing `SELECT
(resolved_at)` on `issues` from the permissions of `ronda_ingest`, `compress_orderby` of `logs` from `ts desc` to
`ts`) change the `diff` in three places: the `GRANT` in the dump, the column in the permissions of `ronda_ingest`, the
sort direction in the compression settings. Two snapshots of the same chain are
identical.

## Verification

- All tests of `app/...` and `ronda/...` pass (with the ingest integration tests).
- 20 consecutive new installations (empty database, extensions, `ronda-web migrate`): 20 out of 20, each
  under one second, with 16 migrations, 15 aggregates, 60 jobs and 219 column permissions for `ronda_ingest`.
- `deploy/restore-test.sh` green on the `compose.local.yml` stack recreated from an empty database with the
  new chain (data from all the fixtures, transactions and logs at a constant rate). The script had not been
  updated with the sessions of 4B: it now expects 8 hypertables, 15 aggregates and 45 compression
  and retention policies, and also tests writing a session in the copy.
- The benchmark `TestIntegrationLateEventsKeepTheThroughput` sometimes failed with the full suite (the two
  measurements at different moments, under the load of the other packages): it now alternates three rounds per type and
  compares the best ones, with the same threshold.

A development database created with the old chain does not upgrade: `cd apps/web && laravel
migrate:fresh` (or `go run . migrate:fresh`).
