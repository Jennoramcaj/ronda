#!/usr/bin/env bash
# Backup and restore trial on the local production compose (deploy/compose.local.yml): pg_dump -Fc of
# the ronda database, restore into a new database with timescaledb_pre_restore/post_restore, then
# checks of hypertables, compression, policies, ronda_ingest and its grants, row counts, and an
# ingest that writes into the restored database. It only reads the source database.
#
#   deploy/restore-test.sh
set -euo pipefail

cd "$(dirname "$0")/.."
COMPOSE=(docker compose -p ronda-local -f deploy/compose.yml -f deploy/compose.local.yml --env-file deploy/local.env)
SOURCE=ronda
TARGET=ronda_restored
INGEST_PASSWORD=$(sed -n 's|^RONDA_DATABASE_URL=postgres://ronda_ingest:\([^@]*\)@.*|\1|p' deploy/local.env)
DUMP=$(mktemp -t ronda-dump.XXXXXX)
PROBE=ronda-restore-probe
trap 'rm -f "$DUMP"; docker rm -f "$PROBE" >/dev/null 2>&1 || true' EXIT

psql() { "${COMPOSE[@]}" exec -T db psql -U postgres -v ON_ERROR_STOP=1 -X "$@"; }
# fresh prints a fixture moved to now: ingest drops transactions, check-ins and logs older than a day.
fresh() {
	perl -MPOSIX=strftime -0777 -ne 'my ($t) = /"(?:start_)?timestamp":(\d+(?:\.\d+)?)/; my $d = time() - 60 - ($t // time());
		s/"(start_timestamp|timestamp|end_timestamp)":(\d+(?:\.\d+)?)/sprintf(q("%s":%.6f), $1, $2 + $d)/ge;
		my $now = strftime("%Y-%m-%dT%H:%M:%SZ", gmtime()); s/"sent_at":"[^"]*"/"sent_at":"$now"/g; print' "$1"
}
value() { psql -d "$1" -Atc "$2"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

# What the checks compare, in both databases.
COUNTS="select (select count(*) from events) || ' events, ' || (select count(*) from issues) || ' issues, '
  || (select count(*) from users) || ' users, ' || (select count(*) from alert_channels) || ' channels, '
  || (select count(*) from client_outcomes) || ' outcomes, ' || (select count(*) from transactions) || ' transactions, '
  || (select count(*) from spans) || ' spans, ' || (select count(*) from span_groups) || ' span groups, '
  || (select count(*) from query_repeats) || ' query repeats, '
  || (select count(*) from monitors) || ' monitors, ' || (select count(*) from check_ins) || ' check-ins, '
  || (select count(*) from logs) || ' logs, ' || (select count(*) from session_updates) || ' session updates, '
  || (select count(*) from aggregates.session_stats_1h) || ' hourly session stats, ' || (select count(*) from aggregates.job_stats_1h) || ' hourly job stats, '
  || (select count(*) from aggregates.transaction_stats_1h) || ' hourly transaction stats, '
  || (select count(*) from aggregates.span_stats_1h) || ' hourly span stats'"
HYPERTABLES="select string_agg(hypertable_name || ':' || compression_enabled, ',' order by hypertable_name)
  from timescaledb_information.hypertables"
COMPRESSED="select count(*) from timescaledb_information.chunks where is_compressed"
POLICIES="select string_agg(proc_name || ':' || hypertable_name, ',' order by proc_name, hypertable_name)
  from timescaledb_information.jobs where hypertable_name is not null"
GRANTS="select md5(string_agg(privilege_type || ' ' || table_name || '.' || coalesce(column_name, '*'), ',' order by 1))
  from (select privilege_type, table_name, column_name from information_schema.column_privileges where grantee = 'ronda_ingest'
        union select privilege_type, table_name, null from information_schema.table_privileges where grantee = 'ronda_ingest') g"

echo "==> source: $(value $SOURCE "$COUNTS")"

echo "==> pg_dump -Fc $SOURCE"
"${COMPOSE[@]}" exec -T db pg_dump -U postgres -Fc -d "$SOURCE" > "$DUMP"
echo "    $(wc -c < "$DUMP" | tr -d ' ') bytes"

echo "==> restore into $TARGET"
psql -d postgres -c "drop database if exists $TARGET with (force)" -c "create database $TARGET owner ronda" >/dev/null
psql -d "$TARGET" -c "create extension if not exists timescaledb" -c "select timescaledb_pre_restore()" >/dev/null
"${COMPOSE[@]}" exec -T db pg_restore -U postgres -d "$TARGET" --exit-on-error < "$DUMP"
psql -d "$TARGET" -c "select timescaledb_post_restore()" >/dev/null
# Grants on the database itself are not in a dump of its contents: the migration gave them to the
# original database only.
psql -d "$TARGET" -c "grant connect, temporary on database $TARGET to ronda_ingest" >/dev/null

echo "==> checks"
for check in COUNTS HYPERTABLES COMPRESSED POLICIES GRANTS; do
	before=$(value $SOURCE "${!check}")
	after=$(value $TARGET "${!check}")
	[ "$before" = "$after" ] || fail "$check differs: $before / $after"
	echo "    $check: $after"
done
[ "$(value $TARGET "select string_agg(hypertable_name::text, ',' order by hypertable_name) from timescaledb_information.hypertables")" = "check_ins,client_outcomes,events,logs,query_repeats,session_updates,spans,transactions" ] \
	|| fail "hypertables missing"
# Compression and retention: events, transactions, spans, query_repeats, check_ins, logs,
# session_updates and the 15 aggregates; retention of client_outcomes.
[ "$(value $TARGET "select count(*) from timescaledb_information.jobs where proc_name in ('policy_compression', 'policy_retention')")" = 45 ] \
	|| fail "compression and retention policies missing"
[ "$(value $TARGET "select count(*) from timescaledb_information.continuous_aggregates where view_schema = 'aggregates'")" = 15 ] \
	&& [ "$(value $TARGET "select count(*) from timescaledb_information.jobs where proc_name = 'policy_refresh_continuous_aggregate' and scheduled")" = 15 ] \
	|| fail "continuous aggregates or their refresh policies missing"
[ "$(value $TARGET "select rolcanlogin and has_database_privilege('ronda_ingest', current_database(), 'CONNECT, TEMPORARY') from pg_roles where rolname = 'ronda_ingest'")" = t ] \
	|| fail "ronda_ingest can't log in to $TARGET"
[ "$(value $TARGET "select count(*) from timescaledb_information.jobs where scheduled and next_start is not null and hypertable_name = 'events'")" = 2 ] \
	|| fail "the policies of events are not scheduled after post_restore"

echo "==> ingest writes into $TARGET"
read -r KEY PROJECT <<<"$(value $TARGET "select public_key || ' ' || project_id from project_keys where revoked_at is null order by id limit 1" | tr -d '\r')"
[ -n "$KEY" ] || fail "no active DSN key to send with"
NETWORK=$(docker inspect "$("${COMPOSE[@]}" ps -q db)" --format '{{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}')
IMAGE=$(sed -n 's/^RONDA_IMAGE=//p' deploy/local.env)
docker run -d --name "$PROBE" --network "$NETWORK" -p 127.0.0.1:18091:8090 \
	-e RONDA_DATABASE_URL="postgres://ronda_ingest:$INGEST_PASSWORD@db:5432/$TARGET?sslmode=disable" \
	-e RONDA_INGEST_ADDR=0.0.0.0:8090 "$IMAGE" ronda-ingest >/dev/null
for _ in $(seq 30); do docker exec "$PROBE" ronda-ingest healthcheck >/dev/null 2>&1 && break; sleep 1; done
docker exec "$PROBE" ronda-ingest healthcheck || fail "ingest on $TARGET is not ready"
before=$(value $TARGET "select count(*) from events")
ID=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
FIXTURE=fixtures/envelopes/sentry.php.laravel/4.31.0/unhandled-exception-event.envelope
FIXTURE_ID=$(head -1 "$FIXTURE" | sed -n 's/.*"event_id":"\([0-9a-f]*\)".*/\1/p')
sed "s/$FIXTURE_ID/$ID/" "$FIXTURE" |
	curl -sf -o /dev/null -X POST --data-binary @- "http://127.0.0.1:18091/api/$PROJECT/envelope/?sentry_key=$KEY" || fail "ingest refused the event"
sleep 2
after=$(value $TARGET "select count(*) from events")
[ "$after" = $((before + 1)) ] || fail "events $before -> $after, want one more"
echo "    events $before -> $after"
before=$(value $TARGET "select count(*) from transactions")
fresh fixtures/envelopes/sentry.php.laravel/4.31.0/n-plus-one-transaction.envelope |
	curl -sf -o /dev/null -X POST --data-binary @- "http://127.0.0.1:18091/api/$PROJECT/envelope/?sentry_key=$KEY" || fail "ingest refused the transaction"
sleep 2
after=$(value $TARGET "select count(*) from transactions")
[ "$after" -gt "$before" ] && [ "$(value $TARGET "select count(*) from spans s join span_groups g using (project_id, group_hash) where s.project_id = $PROJECT")" -gt 0 ] \
	&& [ "$(value $TARGET "select count(*) from query_repeats where project_id = $PROJECT")" -gt 0 ] \
	|| fail "transactions $before -> $after, or no span joins its group, or no N+1 row"
echo "    transactions $before -> $after"
for f in scheduler-check_in-in_progress log-structured-log; do
	fresh fixtures/envelopes/sentry.php.laravel/4.31.0/$f.envelope |
		curl -sf -o /dev/null -X POST --data-binary @- "http://127.0.0.1:18091/api/$PROJECT/envelope/?sentry_key=$KEY" || fail "ingest refused $f"
done
sleep 2
[ "$(value $TARGET "select count(*) from monitors where project_id = $PROJECT and slug = 'sandbox-heartbeat'")" = 1 ] \
	&& [ "$(value $TARGET "select count(*) from check_ins where project_id = $PROJECT")" -gt 0 ] \
	&& [ "$(value $TARGET "select count(*) from logs where project_id = $PROJECT")" -ge 3 ] \
	|| fail "no monitor, check-in or logs"
echo "    monitor, check-in and logs written"
before=$(value $TARGET "select count(*) from session_updates")
fresh fixtures/envelopes/sentry.javascript.vue/11.23.0/pageload-session.envelope |
	curl -sf -o /dev/null -X POST --data-binary @- "http://127.0.0.1:18091/api/$PROJECT/envelope/?sentry_key=$KEY" || fail "ingest refused the session"
sleep 2
after=$(value $TARGET "select count(*) from session_updates")
[ "$after" -gt "$before" ] || fail "session updates $before -> $after, want more"
echo "    session updates $before -> $after"

echo "OK: $TARGET is a working copy of $SOURCE"
