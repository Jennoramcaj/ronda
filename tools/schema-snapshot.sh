#!/usr/bin/env bash
# Schema snapshot of the migration chain on an empty database, normalized so two snapshots compare
# with diff: generated ids (hypertables, jobs, chunks) and absolute times are replaced.
#
#   tools/schema-snapshot.sh <database> > snapshot.txt
#
# Creates <database> on the development TimescaleDB (deploy/compose.dev.yml), drops it first if it
# exists, runs the migrations of apps/web, and prints:
#   - pg_dump --schema-only of the schema public (tables, indexes, constraints, triggers, grants);
#   - from timescaledb_information: hypertables, dimensions, compression settings, continuous
#     aggregates with their definition, jobs and policies with their parameters;
#   - indexes of the aggregates' materialization hypertables;
#   - roles, table, column, sequence and database grants of ronda_ingest, extensions.
# Development only: it drops the database it is given.
set -euo pipefail

db="${1:?usage: $0 <database>}"
case "$db" in ronda | ronda_test* | *_test_*) echo "refusing to drop $db" >&2; exit 1 ;; esac
container="${RONDA_DEV_DB_CONTAINER:-ronda-dev-db-1}"
admin="postgres://postgres:postgres@127.0.0.1:5433"
root="$(cd "$(dirname "$0")/.." && pwd)"

psql "$admin/postgres" -q -v ON_ERROR_STOP=1 -c "drop database if exists $db with (force)" -c "create database $db" >&2
psql "$admin/$db" -q -v ON_ERROR_STOP=1 -c "create extension if not exists timescaledb" -c "create extension if not exists timescaledb_toolkit" >&2
(cd "$root/apps/web" && DATABASE_URL="$admin/$db" go run . migrate >&2)

# Generated names and ids: _hyper_N_M_chunk, _materialized_hypertable_N, _compressed_hypertable_N,
# hypertable ids in trigger arguments and job configs, job ids.
normalize() {
	sed -E \
		-e 's/_materialized_hypertable_[0-9]+/_materialized_hypertable_N/g' \
		-e 's/_compressed_hypertable_[0-9]+/_compressed_hypertable_N/g' \
		-e 's/_hyper_[0-9]+_[0-9]+_chunk/_hyper_N_M_chunk/g' \
		-e "s/\"(mat_)?hypertable_id\": [0-9]+/\"\1hypertable_id\": N/g" \
		-e "s/(continuous_agg_invalidation_trigger|insert_blocker)\('[0-9]+'\)/\1('N')/g" \
		-e 's/\[[0-9]+\]/[N]/g'
}

q() { psql "$admin/$db" -AtX -F ' | ' -v ON_ERROR_STOP=1 -c "$1"; }

{
	echo "== pg_dump --schema-only -n public"
	docker exec "$container" pg_dump -U postgres --schema-only --no-comments -n public "$db" |
		grep -v -E '^(--|SET |SELECT pg_catalog.set_config|\\restrict|\\unrestrict)' |
		perl -00 -ne 'push @b, $_; END { print sort @b }' # statement blocks sorted: creation order is not schema

	echo "== hypertables"
	q "select hypertable_schema, hypertable_name, num_dimensions, compression_enabled
	   from timescaledb_information.hypertables order by 1, 2"
	echo "== dimensions"
	q "select hypertable_schema, hypertable_name, column_name, column_type, dimension_type, time_interval
	   from timescaledb_information.dimensions order by 1, 2, 3"
	echo "== compression settings"
	q "select hypertable_schema, hypertable_name, attname, segmentby_column_index, orderby_column_index, orderby_asc, orderby_nullsfirst
	   from timescaledb_information.compression_settings order by 1, 2, 3"
	echo "== continuous aggregates"
	q "select view_schema, view_name, materialized_only, compression_enabled, regexp_replace(view_definition, '\s+', ' ', 'g')
	   from timescaledb_information.continuous_aggregates order by 1, 2"
	echo "== jobs"
	q "select proc_schema, proc_name, coalesce(hypertable_schema, ''), coalesce(hypertable_name, ''), schedule_interval, max_runtime,
	          max_retries, retry_period, scheduled, fixed_schedule, owner, coalesce(check_name, ''), config::text
	   from timescaledb_information.jobs where job_id >= 1000 order by 1, 2, 3, 4"
	echo "== indexes of the aggregates' materialization hypertables"
	q "select c.view_name, regexp_replace(i.indexdef, ' ON \S+ ', ' ON <mat> ')
	   from timescaledb_information.continuous_aggregates c
	   join pg_indexes i on i.schemaname = c.materialization_hypertable_schema and i.tablename = c.materialization_hypertable_name
	   order by 1, 2"
	echo "== roles"
	q "select rolname, rolsuper, rolinherit, rolcreaterole, rolcreatedb, rolcanlogin, rolreplication, rolbypassrls
	   from pg_roles where rolname = 'ronda_ingest'"
	echo "== database and schema privileges of ronda_ingest"
	q "select 'connect', has_database_privilege('ronda_ingest', current_database(), 'connect')
	   union all select 'temporary', has_database_privilege('ronda_ingest', current_database(), 'temporary')
	   union all select 'usage on public', has_schema_privilege('ronda_ingest', 'public', 'usage')
	   union all select 'usage on aggregates', has_schema_privilege('ronda_ingest', 'aggregates', 'usage')"
	echo "== table grants of ronda_ingest (every schema)"
	q "select table_schema, table_name, privilege_type from information_schema.role_table_grants
	   where grantee = 'ronda_ingest' order by 1, 2, 3"
	echo "== column grants of ronda_ingest (every schema)"
	q "select table_schema, table_name, column_name, privilege_type from information_schema.column_privileges
	   where grantee = 'ronda_ingest' order by 1, 2, 3, 4"
	echo "== sequence grants of ronda_ingest"
	q "select object_schema, object_name, privilege_type from information_schema.role_usage_grants
	   where grantee = 'ronda_ingest' order by 1, 2, 3"
	echo "== extensions"
	q "select extname, extversion from pg_extension order by 1"
	echo "== instance_settings"
	q "select * from instance_settings"
} | normalize
