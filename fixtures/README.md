# Envelope fixtures

The real envelopes sent by the Sentry SDKs are the basis of the parser, normalisation and view tests
(see `docs/architecture.md`, "Fixtures before code"). The **phase 0 gate** is passed when
there are fixtures for all the items used in phases 1 and 2: `event`, `transaction` and `client_report` from
sentry-laravel; the same plus v2 `span` from the JavaScript SDK. The contract test checks this, and it also
checks the format of each v2 `span` item (`version: 2`, number of `items` equal to
`item_count`, `span_id`, `trace_id`, `start_timestamp`, `end_timestamp` on every span) and of each
`transaction` (`contexts.trace` with `span_id`, `op` and `status`; every span with `span_id`,
`parent_span_id`, `op`, `start_timestamp` and `timestamp`):

```sh
go test ./pkg/telemetry/envelope -run Phase0 -v    # skipped while fixtures/envelopes/ is empty
```

```
fixtures/_captured/<sdk>/<version>/<scenario>/          raw captures, ignored by git
fixtures/envelopes/<sdk>/<version>/<scenario>-<types>.envelope reviewed fixtures, in the repo
```

## Rules

- Capture **only from the sandbox apps** in `tools/sandbox/`, with fake data: fixed seed, emails
  `@example.com`, DSN key `public`, PII disabled. Never from an app with real data.
- Captures stay in `fixtures/_captured/` until they pass `scan` and a review by hand.
- `promote` copies the bytes as they are. If a capture contains data to remove, fix the
  sandbox and redo the capture: never touch up the files.

## Automatic flow (Laravel and Vue)

When an SDK version changes, update the dependency in the sandbox and redo these steps.
Requirements: Go, Docker (Docker Desktop or OrbStack), Node, `jq`. Ports 8099 (recorder), 8001
(Laravel) and 4173 (Vue) must be free.

```sh
tools/sandbox/capture-laravel.sh        # sentry-laravel: recorder on the host, app in the container, runs the scenarios
node tools/sandbox/capture-vue.mjs      # @sentry/vue: headless Chromium with Playwright on vite preview
go run ./apps/ingest/cmd/fixtures scan  # looks for personal data in fixtures/_captured
go run ./apps/ingest/cmd/fixtures promote
```

`capture-vue.mjs` also starts the Laravel sandbox (port 8001) for the `distributed` and
`distributed-stream` scenarios: the page calls `/scenarios/distributed` with `sentry-trace` and `baggage`
(`tracePropagationTargets`), and the Laravel transaction joins the browser's trace. Its captures
end up in `fixtures/_captured/sentry.php.laravel/`. Since `promote` replaces a version's whole
folder, to add only new scenarios you promote into a temporary folder
(`promote -to <dir>`, the scan runs all the same) and copy only the new files.

With `SANDBOX_DSN=<dsn>` the runners send the scenarios to that DSN (for example a local ingest; for
Laravel the host must be reachable from the container, like `host.docker.internal`) without starting the
recorder and without checking anything.

Each runner deletes the previous captures of its own SDK, starts the recorder, sets the scenario
with `POST /_ronda/scenario`, runs it and polls `GET /_ronda/captures?scenario=<name>` until
the expected items arrive (timeout `TIMEOUT=30` seconds). At the end it prints the table
scenario → items received → OK/MISSING and exits with a code ≠ 0 if a required item is missing.
`client_report` is optional: if it is missing it is reported without failing.

- `scan` blocks on: a DSN key other than `public`, emails not `@example.com`, `Cookie`,
  `Authorization`, `Set-Cookie` headers with a value, IPs that are not loopback or documentation, tokens (JWT, `Bearer`, high-entropy values in fields like
  `token`/`secret`/`password`), absolute paths `/Users/…` and `/home/<user>/…`, `*.local` hostnames
  and the name of the machine running the scan, in any field.
- `promote` copies into `fixtures/envelopes/` only if the scan has no blockers. For each scenario
  it groups the envelopes by set of item types (for `span` and `log` the
  `content_type` counts too) and from each group keeps the largest, on a tie the first to arrive:
  `<scenario>-<types>.envelope`, with the types in alphabetical order joined by `+`
  (`sample-rate-client_report`, `error-component-span`, `cache-transaction`). Transactions also count
  the `op` of `contexts.trace`: if a scenario has some with different ops (the request and the job it
  queues), it keeps one per op with the op in the name (`queue-job-transaction-http.server`,
  `queue-job-transaction-queue.process`); a job with several attempts keeps one per attempt
  (`messaging.message.retry.count`: `queue-job-failed-transaction-queue.process-retry0`, `-retry1`), and
  `check_in` items one per status, always with the status in the name (`scheduler-check_in-in_progress`,
  `scheduler-check_in-ok`, `scheduler-failed-check_in-error`). With `--all` it keeps them
  all, numbered in order of arrival (`queue-job-1`, `queue-job-2`). Each `.envelope` has its
  `.meta.json` next to it; the `unsorted` scenario is never promoted. Each promoted
  `<sdk>/<version>` folder is replaced in full: always re-promote all the scenarios of
  that version.
- After `promote`, reread the files by hand (see "Review") before committing them.

### Laravel scenarios (`tools/sandbox/laravel`, route `/scenarios/<name>`)

| Scenario | What it does | Required items |
|---|---|---|
| `unhandled-exception` | `throw` in a route | `event`, `transaction` |
| `capture-exception` | `\Sentry\captureException()` | `event`, `transaction` |
| `capture-message` | `\Sentry\captureMessage()` | `event`, `transaction` |
| `user-context` | `setUser` on the scope (fake user) + exception | `event`, `transaction` |
| `custom-fingerprint` | `setFingerprint` + exception | `event`, `transaction` |
| `queries` | 3 different Eloquent queries (MySQL) | `transaction` |
| `queries-pgsql` | the same queries and one with a placeholder on the `pgsql` connection | `transaction` |
| `slow-query` | `select sleep(0.3)` on MySQL | `transaction` |
| `n-plus-one` | 12 authors, `posts` loaded in a loop (MySQL) | `transaction` |
| `http-client` | `Http::get` to a route of the same app | 2 × `transaction` |
| `http-client-ids` | 3 `Http::get` with a numeric, UUID and hexadecimal id in the path and a query string | 4 × `transaction` |
| `cache` | miss, put, hit | `transaction` |
| `cache-keys` | keys with a numeric id, UUID and date | `transaction` |
| `queue-job` | dispatch (`database` driver) + `queue:work --stop-when-empty` | 2 × `transaction` |
| `queue-job-failed` | job that fails, retried once and then marked as failed | `event`, 3 × `transaction` |
| `queue-job-released` | job that does `release(0)` on the first attempt and succeeds on the second | 3 × `transaction` |
| `queue-job-timeout` | job with `$timeout = 1` that sleeps 4 seconds, a single attempt | `transaction` (only the request: see below) |
| `console-command` | `artisan sandbox:digest`, which opens its own transaction (`console.command`) | `transaction` |
| `scheduler` | `schedule:run` of a command with `->sentryMonitor()`, every minute in UTC | 2 × `check_in` (`in_progress`, `ok`) |
| `scheduler-failed` | `schedule:run` of a command that exits with 1, every minute in `Europe/Rome`, margin 2 and maximum runtime 10 minutes | 2 × `check_in` (`in_progress`, `error`) |
| `log` | `Log::info`/`warning` on the `sentry_logs` channel | `log`, `transaction` |
| `log-structured` | `Log::info`/`error` with placeholders and context (nested too, and a `password` key), `\Sentry\logger()->info` with `sprintf` values | `log`, `transaction` |
| `before-send-discard` | unhandled exception dropped by `before_send` | `client_report` (`before_send`, `error`), `transaction` |
| `ignored-transaction` | `GET /up`, which is in `ignore_transactions`: the transaction is dropped by an event processor | `client_report` (`event_processor`) |
| `sample-rate` | 20 requests with `SENTRY_TRACES_SAMPLE_RATE=0.25` | `transaction` (+ optional `client_report`) |
| `missing-route` | `GET /missing/42/page?ref=sandbox`, a path with no route (404) | `transaction` |
| `method-not-allowed` | `GET /scenarios/post-only`, a POST-only route (405) | `transaction` |

Relevant configuration (read from the `vendor/` of the installed version):

- `SENTRY_TRACE_MISSING_ROUTES_ENABLED=true` (in `compose.yml`), as the project setup asks: a request that matches no
  route, 404 or 405, is an `http.server` transaction with `transaction_info.source = "url"` named after its path.
- `SENTRY_ENABLE_LOGS=true` and `LOG_STACK=single,sentry_logs` for the `log` items.
- `send_client_reports` is disabled by default in sentry-php 4.x and reports are never sent
  on their own: the sandbox enables it and calls `ClientReportAggregator::flush()` at the end of the request.
  Even so, sentry-laravel 4.31 does not finish unsampled transactions, so the drop due to
  `sample_rate` produces no client report: Laravel's `client_report` comes from `before-send-discard`.
- `before_send` is the callable `[App\Sentry\BeforeSend::class, 'handle']` and not a closure, because
  `config:cache` does not serialise closures. The installed sentry-laravel documentation does not
  mention it: sentry-php accepts any `callable`.
- The app runs in a Linux container (`tools/sandbox/compose.yml`, official PHP CLI, `hostname: sandbox`,
  code in `/app`, `vendor/` in a volume): `abs_path`, `server_name` and `kernel_version` are those
  of the container, as in production. The container reaches the recorder on the host through
  `host.docker.internal`, which with Docker Desktop and OrbStack on macOS gets to the host's `127.0.0.1`.
- `artisan serve` runs with `--no-reload`: it is needed for `PHP_CLI_SERVER_WORKERS=4` and to get
  `SENTRY_TRACES_SAMPLE_RATE` through to the server.
- The main database is MySQL (`mysql:8.4.13`), as in the production apps: SQLite's SQL is not
  representative. `queries-pgsql` uses a separate Postgres (`postgres:17.12-alpine`), not Ronda's
  development database. Eloquent writes into the SQL, without bindings, the integers of eager loading
  (`in (1)`) and the `limit`s.
- sentry-laravel 4.31 creates transactions only for scheduled commands (`console.command.scheduled`); for
  a command run by hand it records only breadcrumbs and scope. `console-command` opens the transaction in the
  command, as an app that wants to trace them would, and sentry-php leaves it without a `status`.
- sentry-laravel's `http.client` descriptions have the method and the URL without the query string.
- **Jobs** (`queue.process`): one transaction per attempt, with `messaging.message.id` (the same in all
  attempts), `messaging.message.retry.count` (`attempts() - 1`), `messaging.destination.name` (the queue)
  and `messaging.message.receive.latency` in **seconds**, computed from the payload's `sentry_publish_time`,
  which a `release()` or a retry do not change. An attempt that throws is `internal_error`; a `release()`
  does not throw and its attempt is `ok`. With a timeout (the container has `pcntl`, like production
  servers) the worker kills itself: sentry-laravel sends neither the attempt's transaction nor an
  event, and the job ends up in `failed_jobs` with no trace in Sentry.
- **Scheduler:** `SANDBOX_SCHEDULE` chooses the command that `schedule:run` runs (`heartbeat` or
  `failing`), so each scenario has only its own check-ins. sentry-laravel sends `monitor_config` both with
  `in_progress` and with the final check-in, and `duration: null` in both. The
  `console.command.scheduled` transaction of a command that exits with 1 is `ok`; the failure arrives as an
  `error` check-in and as an event (`Scheduled command [...] failed with exit code [1]`). The `check_in` item has no
  timestamp: the envelope header has `sent_at`, to the second.
- **Logs:** Monolog replaces the `{x}` placeholders before sentry-laravel, which does not send the template;
  the context becomes attributes flattened with a dot (`customer.plan`). Only
  `\Sentry\logger()->info('… %d …', [$value])` sends `sentry.message.template` and
  `sentry.message.parameter.N`.

### Vue scenarios (`tools/sandbox/vue`)

| Scenario | What it does | Required items |
|---|---|---|
| `error-component` | opens `/broken`, which throws in `setup` | `event` |
| `error-handler` | click on a button that throws in the handler | `event` |
| `pageload` | opens `/` with `traceLifecycle: 'static'` | `transaction` |
| `navigation` | from `/` to `/about` with `traceLifecycle: 'static'` | `transaction` |
| `pageload-stream` | opens `/` with the SDK default (`stream`) | `span` |
| `navigation-stream` | from `/` to `/about` with the default (`stream`) | `span` |
| `fetch` | opens `/items`, which does two `fetch` with a numeric id and a UUID in the path, `traceLifecycle: 'static'` | `transaction` |
| `fetch-stream` | the same with the default (`stream`) | `span` |
| `sample-rate` | 20 page loads with `tracesSampleRate=0.25` | `transaction` (+ optional `client_report`) |
| `logs` | `Sentry.logger.info` with `Sentry.logger.fmt` (template) and `Sentry.logger.warn` with a `password` key | `log` |

In streaming, `http.client` spans are named just `GET <host>`: path and URL are in the attributes
`url.full` and `url.path`, and the op in `sentry.op`. The query string does not arrive because the sandbox turns off
`dataCollection.urlQueryParams`.

In `@sentry/vue` 11 logs no longer have an `enableLogs` option: `Sentry.logger` always sends them, with
`severity_number` and the `sentry.timestamp.sequence` attribute.

`@sentry/vue` 11 has `traceLifecycle: 'stream'` as the default: spans arrive as `span` items
(`application/vnd.sentry.items.span.v2+json`) and not as `transaction`. This is why the tracing scenarios
exist in both variants. In v11 `sendDefaultPii` no longer exists: the sandbox turns off
every `dataCollection` category. `client_report`s are sent when the page becomes hidden: the
runner calls `Sentry.flush()` and then navigates to `about:blank`.

## Recorder

```sh
go run ./apps/ingest/cmd/recorder     # flags: -addr (default 127.0.0.1:8099), -dir, -max-body
```

DSN: `http://public@127.0.0.1:8099/1`. Any key is accepted, but it ends up in the envelope
header (`dsn`), saved byte for byte: always use `public`. Control endpoints:

- `POST /_ronda/scenario` with `{"name": "..."}` (only `[a-z0-9-]`, max 64): current scenario,
  default `unsorted`.
- `GET /_ronda/captures?scenario=<name>`: envelopes received for the scenario, with SDK, version and types.

For each envelope it saves `<timestamp>-<seq>-<types>.envelope` (the decompressed body, identical to what was
received) and `<timestamp>-<seq>-<types>.meta.json` (method, path, query, headers with masked keys,
encoding, time).

## Reference checklist

The manual flow for an SDK without a sandbox: point the DSN at the recorder, set
`traces_sample_rate`/`tracesSampleRate` to `1.0` and cover the same scenarios as the tables above:
unhandled exception, `captureException`, `captureMessage`, user context, custom fingerprint, normal
and N+1 queries, outgoing HTTP, cache, queued jobs, scheduled command with `->sentryMonitor()`, logs,
frontend errors, pageload and navigation, sessions, and at least one capture with sample rate < 1 for the
`client_report`s.

## Review before committing

`scan` finds the most common cases, but reread the promoted files anyway:

- `dsn` and `trace.public_key` in the header: `public`.
- `user`: fake id, email, username, `ip_address`.
- `request`: headers, query string, body, URL.
- `server_name`, `contexts.device`/`os`, host names.
- Stack traces: `abs_path` and `filename` with local paths like `/Users/<name>/...` (blocked by the scan).
- `db.sql.query` spans: SQL without values (bindings are disabled by default).
- Breadcrumbs and logs: messages without tokens or personal data.

## Status

Update this table when fixtures enter the repo.

| SDK | Version | Scenarios covered | Notes |
|---|---|---|---|
| sentry-laravel | 4.31.0 (sentry-php 4.39.0, PHP 8.6) | all 21 in the table | captured in the container with MySQL and Postgres; the `client_report` for `sample_rate` is missing (SDK limitation) |
| sentry-javascript (vue) | 11.23.0 | all 9 in the table | v2 `span` also in `static`: INP span `ui.interaction.click` |
