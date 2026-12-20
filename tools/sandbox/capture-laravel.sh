#!/usr/bin/env bash
# Captures one envelope set per scenario from the Laravel sandbox into
# fixtures/_captured/sentry.php.laravel/. Development only.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
SANDBOX="$ROOT/tools/sandbox"
CAPTURES="$ROOT/fixtures/_captured"
RECORDER=http://127.0.0.1:8099
PORT=${SANDBOX_PORT:-8001}
WEB=http://127.0.0.1:$PORT
TIMEOUT=${TIMEOUT:-30}
TMP=$(mktemp -d)
PIDS=()
export SANDBOX_PORT=$PORT
# SANDBOX_DSN sends the scenarios to another DSN reachable from the container (such as a local
# ingest at host.docker.internal) instead of the recorder. Nothing is captured or verified then.
DSN=${SANDBOX_DSN:-}

compose() { docker compose -f "$SANDBOX/compose.yml" "$@"; }
artisan() { compose exec -T laravel php artisan "$@"; }

kill_tree() {
    local child
    for child in $(pgrep -P "$1" || true); do kill_tree "$child"; done
    kill "$1" 2>/dev/null || true
}

cleanup() {
    local pid
    compose down --timeout 2 >/dev/null 2>&1 || true
    for pid in "${PIDS[@]:-}"; do [ -n "$pid" ] && kill_tree "$pid"; done
    wait 2>/dev/null || true
    rm -rf "$TMP"
}
trap cleanup EXIT INT TERM

wait_http() {
    local deadline=$((SECONDS + 30))
    until curl -s -o /dev/null "$1"; do
        [ $SECONDS -lt $deadline ] || { echo "timeout waiting for $1" >&2; exit 1; }
        sleep 0.2
    done
}

for url in $([ -n "$DSN" ] || echo "$RECORDER") "$WEB"; do
    if curl -s -o /dev/null "$url"; then
        echo "something is already listening on $url: stop it first" >&2
        exit 1
    fi
done

if [ -n "$DSN" ]; then
    echo "==> sending to $DSN (no recorder, nothing verified)"
else
    echo "==> recorder"
    (cd "$ROOT" && go build -o "$TMP/recorder" ./apps/ingest/cmd/recorder)
    rm -rf "$CAPTURES/sentry.php.laravel"
    "$TMP/recorder" -dir "$CAPTURES" >"$TMP/recorder.log" 2>&1 &
    PIDS+=($!)
    wait_http "$RECORDER/_ronda/captures"
fi

echo "==> sandbox app (container)"
compose build --quiet
compose run --rm -T laravel sh -c '
    composer install --no-interaction --quiet
    [ -f .env ] || { cp .env.example .env && php artisan key:generate --quiet; }
    php artisan migrate:fresh --seed --force --quiet
    php artisan migrate:fresh --database=pgsql --seed --force --quiet
'

# start_server RATE: (re)creates the container with the given traces sample rate.
start_server() {
    SANDBOX_TRACES_SAMPLE_RATE="$1" compose up -d --quiet-pull laravel >/dev/null 2>&1
    wait_http "$WEB/up"
}

set_scenario() {
    [ -z "$DSN" ] || return 0
    curl -sf -o /dev/null -X POST "$RECORDER/_ronda/scenario" -d "{\"name\":\"$1\"}"
}

received() {
    curl -s "$RECORDER/_ronda/captures?scenario=$1" | jq -r '[.captures[].types[]] | sort | join(" ")'
}

# missing REQUIRED RECEIVED: prints the required types (with multiplicity)
# that were not received.
missing() {
    local got=" $2 " out="" t
    for t in $1; do
        if [[ "$got" == *" $t "* ]]; then
            got="${got/ $t / }"
        else
            out+="$t "
        fi
    done
    echo "${out% }"
}

ROWS=()
FAILED=0

# scenario NAME REQUIRED OPTIONAL COMMAND...
scenario() {
    local name=$1 required=$2 optional=$3
    shift 3
    echo "==> $name"
    set_scenario "$name"
    "$@" >/dev/null 2>&1 || true
    if [ -n "$DSN" ]; then
        sleep 1
        ROWS+=("$name|-|sent")
        return
    fi

    local deadline=$((SECONDS + TIMEOUT)) got lacking
    while :; do
        got=$(received "$name")
        lacking=$(missing "$required" "$got")
        [ -n "$lacking" ] && [ $SECONDS -lt $deadline ] || break
        sleep 0.5
    done
    sleep 1
    got=$(received "$name")
    lacking=$(missing "$required" "$got")

    local status=OK
    if [ -n "$lacking" ]; then
        status="MISSING: $lacking"
        FAILED=1
    fi
    local t
    for t in $optional; do
        [[ " $got " == *" $t "* ]] || status+=" (optional missing: $t)"
    done
    ROWS+=("$name|$(echo "$got" | tr ' ' '\n' | uniq -c | awk '{printf "%s%s×%s", sep, $2, $1; sep=", "}')|$status")
}

get() { curl -s -o /dev/null "$WEB/scenarios/$1"; }
job() { get queue-job && artisan queue:work --stop-when-empty --quiet; }
failing_job() { get queue-job-failed && artisan queue:work --stop-when-empty --quiet; }
released_job() { get queue-job-released && artisan queue:work --stop-when-empty --quiet; }
# The worker kills itself on the timeout: a second run finds nothing left with one try.
slow_job() { get queue-job-timeout && { artisan queue:work --stop-when-empty --quiet || true; } && artisan queue:work --stop-when-empty --quiet; }
schedule() { compose exec -T -e SANDBOX_SCHEDULE="${1:-heartbeat}" laravel php artisan schedule:run --quiet; }
many() { local i; for i in $(seq 1 "$2"); do get "$1"; done; }

start_server 1.0
scenario unhandled-exception "event transaction" "" get unhandled-exception
scenario capture-exception "event transaction" "" get capture-exception
scenario capture-message "event transaction" "" get capture-message
scenario user-context "event transaction" "" get user-context
scenario custom-fingerprint "event transaction" "" get custom-fingerprint
scenario queries "transaction" "" get queries
scenario queries-pgsql "transaction" "" get queries-pgsql
scenario slow-query "transaction" "" get slow-query
scenario n-plus-one "transaction" "" get n-plus-one
scenario http-client "transaction transaction" "" get http-client
scenario http-client-ids "transaction transaction transaction transaction" "" get http-client-ids
scenario cache "transaction" "" get cache
scenario cache-keys "transaction" "" get cache-keys
scenario queue-job "transaction transaction" "" job
scenario queue-job-failed "event transaction transaction transaction" "" failing_job
scenario console-command "transaction" "" artisan sandbox:digest
scenario queue-job-released "transaction transaction transaction" "" released_job
scenario queue-job-timeout "transaction" "event log" slow_job
scenario scheduler "check_in check_in" "" schedule heartbeat
scenario scheduler-failed "check_in check_in" "" schedule failing
scenario log "log transaction" "" get log
scenario log-structured "log transaction" "" get log-structured
scenario before-send-discard "client_report transaction" "" get before-send-discard
# /up is in ignore_transactions: an event processor drops its transaction and sentry-php reports it.
scenario ignored-transaction "client_report" "" curl -s -o /dev/null "$WEB/up"
# Requests that match no route: a path with no route (404) and a GET on a POST-only route (405).
scenario missing-route "transaction" "" curl -s -o /dev/null "$WEB/missing/42/page?ref=sandbox"
scenario method-not-allowed "transaction" "" get post-only

start_server 0.25
scenario sample-rate "transaction" "client_report" many queries 20

set_scenario unsorted
echo
{
    echo "SCENARIO|RECEIVED|STATUS"
    printf '%s\n' "${ROWS[@]}"
} | column -t -s '|'
echo
echo "captures: $CAPTURES/sentry.php.laravel"
exit $FAILED
