# Ronda — architecture document

> Describes the current state of Ronda and is the source of decisions: if the code must diverge from it,
> this document is updated first. At the end, the [decision log](#decision-log)
> says in which phase each one was made.

## Goal

Self-hosted error tracking and performance monitoring, with views designed for Laravel in the style of Nightwatch,
that receives data from the official Sentry SDKs (sentry-laravel, sentry-javascript).
It runs on Coolify with a footprint of a few hundred MB (Go services + Postgres), without ClickHouse,
Kafka or Redis.

**Who it is for:** whoever runs several Laravel apps, with their Vue/React frontends, and wants to
monitor them from a single instance of their own, with no per-event cost. Ronda is open source under the AGPL-3.0 (see
[License](#license)).

|                                       | Ronda                      | Laravel Nightwatch | Rustrak                          | GlitchTip                  |
|---------------------------------------|----------------------------|--------------------|----------------------------------|----------------------------|
| Hosting                               | Self-hosted                | SaaS               | Self-hosted                      | Self-hosted or SaaS        |
| Data collection                       | Sentry SDK                 | Nightwatch agent   | Sentry SDK                       | Sentry SDK                 |
| Laravel views (queries, N+1, jobs, scheduler) | Yes                | Yes                | No, generic per-endpoint views   | No                         |
| What it monitors                      | Any language with a Sentry SDK | Laravel only   | Any language with a Sentry SDK   | Any language with a Sentry SDK |

**Out of scope:** session replay, profiling, uptime monitoring (covered by dedicated tools such as
Uptime Kuma).

## Architecture

Three processes built from the same image, around a single external database (a database resource
managed by Coolify). `ingest` and `web` (dashboard and MCP server on `/mcp`) are public on the internet, over
HTTPS behind the Coolify proxy, without a VPN; only the database and the worker have no reachable ports.

```
Laravel app (sentry-laravel)               ─┐
Vue or React frontend (sentry-javascript)  ─┴─► ingest ──────────────► Postgres + TimescaleDB
                                                pure Go, public          telemetry hypertables
                                                limits, rate limits,     issues and outbox
                                                parsing, fingerprint,    continuous aggregates
                                                batched COPY + issues    retention and compression
                                                                            ▲            ▲
Browser ─────────────────────────────────► web ─────────────────────────────┘            │ outbox
                                           Laravel Go + Inertia + Vue                     ▼
                                           dashboard and settings,                 worker
                                           public, Coolify's proxy                 Laravel Go: queue, ticks,
                                                                                   email and webhook alerts,
                                                                                   monitor states,
                                                                                   maintenance
Claude Code, Codex (API key) ────────────► web, POST /mcp: MCP SDK, no session
```

The SDKs send envelopes to `ingest`, which validates them, computes the fingerprint and writes in batches the
telemetry and the issues that group the events; `worker` consumes the issue and monitor outboxes
for alerts, computes monitor states and does the maintenance; `web` reads aggregates and details for
the dashboard.

- **ingest** scales and restarts on its own: a dashboard deploy does not lose events.
- **worker** isolates slow work (alerts, monitors, maintenance) from the write path.
- **web** never writes to the telemetry: it reads aggregates and details and manages the metadata.
- **`/mcp`** is the MCP server inside `web`, on the same domain: a sessionless route that reads like
  the dashboard and changes issues with the dashboard's own actions, for MCP clients with an API key (see
  [MCP server](#mcp-server)).

## Technology stack

Go for the whole backend, Laravel Go where a framework is needed (dashboard and worker), pure Go where only
speed matters (ingestion). A single database: Postgres with TimescaleDB.

| Component           | Technology                                  | Notes |
|---------------------|---------------------------------------------|------|
| Dashboard (backend) | Laravel Go 0.x, Go 1.27+                    | Framework in beta: version pinned in `go.mod`, manual upgrades only |
| Dashboard (frontend)| Inertia v3 + Vue 3 + TypeScript + Tailwind CSS, shadcn-vue | Inertia is built into Laravel Go; no separate REST API for the UI |
| Charts              | Apache ECharts (`vue-echarts`)              | Targeted imports (`resources/js/lib/echarts.ts`), loaded asynchronously |
| Ingestion           | Go standard library (`net/http`) + `pgx`, `brotli` and `zstd` decoders | No framework: envelope parsing, validation, batch writes with `COPY` |
| Worker              | Laravel Go (queue and ticks)                | Outbox, alerts, monitors, maintenance; queue on Postgres, no Redis |
| Database            | PostgreSQL 17 + TimescaleDB + `timescaledb_toolkit` | Native hypertables, continuous aggregates, retention and compression; sketches and hyperloglog from the toolkit |
| Tests               | `go test` + fixtures of real envelopes      | Fixtures captured from sentry-laravel and sentry-javascript |
| Container           | Multi-stage Dockerfile, distroless final image | A single image, binaries `ronda-web` (web and worker) and `ronda-ingest` |

TimescaleDB: the features used (continuous aggregates, retention, compression, toolkit) are under the Timescale
License, free for self-hosting. It only forbids offering TimescaleDB itself as a database-as-a-service.

## Ingestion

The ingestion service speaks the Sentry protocol (https://develop.sentry.dev): apps connect by
installing the official SDK and setting the DSN, with no proprietary packages to maintain. The code is
in `apps/ingest` (standard library only, `pgx` and the `brotli`/`zstd` decoders) and `pkg/telemetry` (parsing,
scrubbing, fingerprint, normalization, shared with `web`).

### Endpoint and authentication

- `POST /api/{project_id}/envelope/`, the endpoint of all modern SDKs. `GET /healthz` and
  `GET /metrics` (counters of rows written and lost) for the deploy.
- DSN in the format `https://<public_key>@ingest.<domain>/<project_id>`; key read from the
  `X-Sentry-Auth` header or from the `sentry_key` parameter. An unknown key, a revoked key and a key of another project
  get the same response.
- Plain or compressed body (`gzip`, `deflate`, `br`, `zstd`). CORS only for the origins allowed by the
  project: with origins configured, a request (or a preflight) with an `Origin` not in the list gets
  `403` and saves nothing; requests without `Origin` (server-side SDKs) are accepted.
- Responses: `200` with the event id; `429` with `Retry-After` and `X-Sentry-Rate-Limits` when all the
  items of the envelope are over the limits (see [Rate limits](#rate-limits)); `503` with the buffer full or the
  database unreachable; `413` over the size limits.

**DSN keys.** Ingestion keeps the active keys and their projects in an in-memory cache, replaced
whole at every reload (every 30 seconds, `RONDA_KEY_REFRESH`): a revoked key stops
working within that interval. On the same reload it reads the number of span groups of each
project and the instance's event retention (see [Retention](#retention)); a failed reload
keeps the previous values.

### Item types

| Item                                    | Use |
|-----------------------------------------|-----|
| `event`                                 | Exceptions and messages → `events` and issues |
| `transaction`                           | HTTP requests, jobs, commands with their spans → `transactions`, `spans`, `query_repeats` |
| `span` (v2, `application/vnd.sentry.items.span.v2+json`) | Streamed spans, the default of sentry-javascript 11 |
| `check_in`                              | Scheduler monitors → `monitors`, `check_ins` |
| `log`                                   | Structured logs → `logs` |
| `session`, `sessions`                   | Release health → `session_updates` |
| `client_report`                         | Items dropped by the SDK, counted in `client_outcomes` as they arrive |
| Others (`attachment`, `profile`, `replay_*`, `otel_log`) | Accepted with `200` and dropped |

An unhandled item is counted in `client_outcomes` with reason `unsupported_item` and the matching Sentry
category (the quantity is `item_count` when present), so the loss stays visible.

### From Sentry to the views

| View                            | Sentry data it derives from |
|---------------------------------|---------------------------|
| Requests and routes             | Transactions with `op = http.server`: method, route name, status, duration |
| Queries                         | `db.*` spans: normalized SQL aggregated by duration and frequency |
| N+1                             | Same normalized query repeated more than N times in the same static transaction |
| Jobs                            | Transactions with `op = queue.process`: outcome, duration, attempts, queue wait |
| Commands                        | `console.command` and `console.command.scheduled` transactions |
| Cache, outgoing HTTP            | `cache.*`, `http.client` spans |
| Scheduler                       | Check-ins sent by `->sentryMonitor()` |
| Exceptions                      | `event` items, grouped into issues |
| Logs                            | `log` items |
| Releases                        | `session`/`sessions` items and issue releases |
| Users                           | `user` context of events and transactions |

### Two trace formats

- **Transaction (static):** a `transaction` item that contains all its spans. It is the format of
  sentry-laravel 4.x and of sentry-javascript with `traceLifecycle: 'static'`.
- **Span streaming:** v2 `span` items with several spans per item (`item_count`), sent in batches while the
  trace is still in progress. It is the default of sentry-javascript 11. The local root is the span with
  `is_segment: true`, which stands in for the transaction. Attributes are typed (`{value, type}`)
  and op, transaction name and origin are in the `sentry.*` attributes.

Ingestion maps both to the same model. The segment span becomes a row of `transactions`, whose
`segment_id` is its `span_id`; the other spans become rows of `spans` with the `segment_id` of
their segment (from a `transaction` item, the one of the trace context root; from a v2 span,
the `sentry.segment.id` attribute). A span whose segment arrives in another envelope is saved
anyway: the link is by id, not by arrival order.

In streaming, the spans of the same transaction arrive in different envelopes, so ingestion cannot
compute anything that requires the whole transaction. The exception is N+1 detection on
static transactions (see [Traces and performance](#traces-and-performance)), which is stateless and exact
within an item; streamed spans have no N+1, and the UI says so.

### Processing in ingestion

Ingestion does the fast work that makes each item ready for queries, and groups events into issues
in the same transaction in which it writes them:

1. Checks key, origin and size limits, decompresses with a cap on bytes, parses
   the envelope.
2. Corrects the host clock and applies the timestamp rules (see
   [Clock and timestamps](#clock-and-timestamps)).
3. For each item: bounded parsing, scrubbing of sensitive data and the work of its type (fingerprint,
   title and culprit of events; normalization and groups of spans; monitors of check-ins; ids of logs;
   hash of the sessions' `did`). Then the rate limit, item by item.
4. Queues into a fixed-size in-memory buffer (`RONDA_BUFFER_ROWS`, `RONDA_BUFFER_BYTES`) and
   writes in batches (every 500 ms or 1,000 rows). Buffer full or database unreachable → `503`, never an
   unbounded queue. Beyond a quarter of the buffer, a project adds rows only while the buffer is below
   three quarters: alone it uses three quarters (with the default of 15,000 rows, the earlier 10,000), and one that
   sends more than the writer can drain gets the `503`s itself, while the last quarter stays with the others. The body is read (within 10 s) before taking
   one of the decoding slots, which are limited (default 32, beyond that → `503`): a slow upload holds
   only its own connection.
5. Writes each batch in a single transaction:
   - `COPY` into temporary staging tables (`ON COMMIT DROP`);
   - `INSERT … SELECT … ON CONFLICT DO NOTHING` into the hypertables, on the unique keys that contain
     `ts`, so SDK retries do not duplicate;
   - for the events actually inserted: the fingerprint is resolved through the aliases of merged issues
     (see [Merging issues](#merging-issues)); upsert of `issues` by `(project_id, fingerprint)`
     (`times_seen`, `last_seen`, `last_release`); regression; upsert of `issue_environments` by
     `(issue_id, environment)` (missing environment = empty string, shown as "(none)"); one row in
     `issue_activity` (outbox) for each new issue (`new`) and regression (`regressed`), with the
     environments of the batch's events that produced it;
   - monitors created or updated by the inserted check-ins;
   - upsert of the counts in `client_outcomes`.
   A batch contains the rows of all projects, so errors are told apart:
   - **row errors** (SQLSTATE 22, 23, 54: a number that `jsonb` cannot hold, a violated constraint,
     such as the foreign key of a project deleted while its key is still in the cache, a row
     wider than an index), with the database answering the ping: the batch is written in pieces,
     halving down to the rejected event or envelope, and only that is lost. A project's hostile row
     does not cost the other projects their rows nor put ingest into `503`;
   - **any other error** (database unreachable, missing permission, deadlock): it is retried a
     limited number of times (`RONDA_WRITE_RETRIES`), meanwhile ingest answers `503`, then the batch is dropped with
     a clear log and counted in `/metrics`. Never infinite blocking.

**Regression.** A `resolved` issue goes back to `unresolved` only if the batch has one of its events that occurred after
`issues.resolved_at` (set by `web` when it resolves it); an older event, arriving late,
leaves it resolved. The comparison uses the event's original timestamp corrected for the clock, not `ts`,
which for an old event is the receipt time. The regression clears `resolved_at` and sets `regressed_at`.

### Clock and timestamps

**Clock correction.** Before any other timestamp rule, ingest corrects the clock
of the host that sent the envelope, as Sentry's Relay does (`ClockDriftProcessor` in
`relay-event-normalization`, active only if the header has `sent_at`): `sent_at` is the SDK's time at sending,
so `received − sent_at` is how far off its clock is, and all the item timestamps (events,
transactions and spans, logs, sessions, the `ts` of check-ins) are shifted by that difference.
- It corrects beyond **55 minutes** of difference, in both directions, like Relay. Below that, the
  difference comes from network delay, retries and envelopes held offline. SDKs write
  `sent_at` at the moment of sending even when they resend an envelope saved on disk (sentry-javascript
  rewrites it in the offline transport, sentry-cocoa and sentry-java set it before the request; the
  envelope spec asks not to save it on disk), so a late envelope has a
  correct `sent_at` and old timestamps, and goes through the old-row rules, not the correction.
  With a lower threshold (60 seconds, the first version) a mobile crash kept queued for an hour
  would have been taken for a wrong clock and moved to its arrival.
- The correction is rounded to the second, so the retry of an envelope, resent with a new `sent_at`,
  gets the same timestamps unless the network delay crosses a second, and deduplication holds.
- Beyond **30 days** the correction is not applied: `sent_at` comes from the SDK, and is hostile data. Without
  `sent_at` (or not readable as RFC 3339) no correction.
- An event's payload keeps the SDK's timestamp; `ts` and the regression use the corrected one.
- An envelope resent as is more than 55 minutes later (same `sent_at`, against the spec) is
  indistinguishable from a clock running behind: its rows are shifted by the delay.

**Event timestamps.** `ts` is the event's timestamp after the correction. If it is missing, older than
**24 hours** relative to receipt or more than 1 minute in the future, the receipt time is used; the original
stays in the `payload`, and the event detail shows "occurred at" and "received at" when they differ
by more than a minute. `received_at` is always saved.
- The 24 hours are a constraint, not a product choice: chunks are daily and are compressed when
  they are entirely older than a day, so a row within 24 hours always falls into an uncompressed
  chunk (see [Security → Ingestion](#ingestion-1)). `store.LateAfter` states it in the code, and
  `TestIntegrationLateAfterFitsCompression` fails if the chunk interval or `compress_after` of a
  hypertable changes without revisiting the threshold.
- If the event retention were shorter than 24 hours, that would apply; its limits keep it at 7
  days or more.
- An event moved to receipt time has a new `ts` on every retry, and the unique index no longer recognizes it:
  before the insert its copies are looked up among the events of the last 24 hours (constant bound, so
  compressed chunks stay out). A retry arriving more than 24 hours after the first copy is saved again
  (see [Known limitations](#known-limitations)).
- Only events are moved to receipt time: they are few and become issues, which must not be lost.

**Session updates.** They follow the event rule: one older than 24 hours is saved
at arrival instead of being dropped, because a native crash arrives when the app restarts, even days later, and
losing it would raise the crash-free rate.

**Old timestamps in the other tables.** Rows of `transactions`, `spans`, `query_repeats`, `logs` and
`check_ins` older than 24 hours (after the correction) are **dropped** and counted in `client_outcomes`
with reason `too_old` and their category (`transaction`, `span`, `log_item`, `monitor`): moving them to
receipt time would skew durations, aggregates and scheduler runs, and their retry would not be recognized.
- **Traces:** a trace with a missing start or more than 1 minute in the future is shifted entirely by the same
  correction, so it keeps its shape; if its start (the earliest among the item's segments and spans) is
  older than 24 hours, the whole item is dropped, with its spans and its repeats. Then each span and each
  segment is checked on its own: one outside the window (older than the accepted rows or more than
  a minute in the future) is dropped and counted, because the SDK chooses the time of each.
- **Logs:** log by log. A log without a timestamp or in the future takes the receipt time.
- **Check-ins:** the item has no timestamp: `ts` is the envelope's `sent_at` after the correction, if it passes
  the same rules, otherwise the receipt time. A check-in arriving more than a day late would not
  change the monitor's state anyway.
- Dropped rows do not consume the rate limit, and an envelope of only old items answers `200`: a
  retry would not make them younger.
- `client_report`s always go into the bucket of the receipt minute, whatever timestamp they carry.
  Categories and reasons are kept if they are in the protocol's list, otherwise they become `other` (so does
  an unknown item type): free text as a key would give a DSN key thousands of rows per
  request. Quantities saturate at 2⁵⁰.

### Rate limits

A Laravel server sends one envelope per request and from a single IP: a single limit per key or per IP would
stop it. The limits are therefore per project and per category, in separate token buckets:

| Category | Limit (`projects` column, default) | One token per |
|---|---|---|
| `error` | `errors_per_minute`, 1,000 | `event` item |
| `transaction` | `transactions_per_minute`, 60,000 | `transaction` item, segment of a v2 `span` item (a `span` item without a segment costs one) |
| `log_item` | `logs_per_minute`, 120,000 | log (an item of 100 logs takes 100, and without enough tokens it is all dropped) |
| `session` | the value of `transactions_per_minute`, in a bucket of its own | update or group of sessions |

- Sessions are as many as the app launches: the error limit would cut off an app with
  traffic.
- Client reports and check-ins have no limit of their own, but remain subject to the size limits and
  to each project's buffer share.
- It is decided item by item, after parsing and before the buffer: items over the limit are dropped and the
  others are accepted. `429` only if all the items of the envelope were limited; otherwise `200`, and
  `X-Sentry-Rate-Limits` reports only the limited categories (scope `project`). Drops are counted in
  `client_outcomes` with reason `rate_limited`.
- The per-IP limit (`RONDA_IP_PER_MINUTE`) applies only to requests with an `Origin` header, that is from
  browsers.
- The in-memory buckets have a cap (`RONDA_RATE_LIMIT_KEYS`): when it is full, the already
  refilled ones are removed and then the one closest to refilling, the least informative. A wave of new keys
  therefore removes its own, never a key without tokens: resetting them all, as the first version did,
  was enough to get around the limits.

### Fingerprint

An event's fingerprint is the sha256 of its parts separated by `\x00`, truncated to 32 hex
characters. The parts are saved in `issues.fingerprint_parts`, to understand why different events were
grouped. The rules, in order:

1. **SDK fingerprint:** used as is; `{{ default }}` (also `{{default}}`) expands into the
   default parts computed with the following rules.
2. **Exception:** type of the main exception (the last of `exception.values`) plus up to the 5 innermost
   `in_app` frames (all frames if none is `in_app`). For each frame: `module` if present,
   otherwise the relative file (`filename` without URL origin, query and bundle hash), plus the normalized
   function. Never line numbers. PHP 8.4's nested `{closure:...}` become `{closure}`,
   `class@anonymous...` becomes `class@anonymous`.
3. **Minified stack** (JavaScript with hashed bundle files, like `index-Dxyt304R.js`, without meaningful
   function names): type + normalized message, because frames are not stable from one build to
   the next.
4. **Message without exception:** the `logentry` template if present, otherwise the normalized message.

Message normalization: UUIDs, hexadecimals of 8 or more characters, numbers, emails and query strings
become placeholders.

**Title and culprit.** The title is `Type: value` (first line, at most 200 characters) or the
message; the culprit is the innermost `in_app` frame (`file in function`). A wrong grouping is
fixed by merging issues (see [Merging issues](#merging-issues)).

### Traces and performance

- **`sample_rate`:** from the DSC in the envelope header (`trace.sample_rate`, a string); failing that,
  from the trace context (`contexts.trace.data` or the segment's attributes); failing both it
  is 1. A value outside (0, 1] becomes 1. Weighted counts add up `1/sample_rate`, so they are
  extrapolated even with sampling active.
- **No raw description in spans:** the normalized description goes into `span_groups` once
  per group, and the span keeps only `group_hash` = FNV-1a 64 of `op + "\x00" + normalized description`,
  plus `"\x00" + connection` for a query that has one, saved as `bigint` (never 0). The connection is
  the database the SDK names (`db.name`, `db.namespace` in v2 spans; at most 100 bytes): the same
  SQL on two databases is two groups, and `span_groups.connection` holds it (empty for the other spans, for
  queries without one and for group 0 beyond the cap). The transaction payload is saved scrubbed and without the spans, which
  would be the large, duplicated part.
- **Normalization** in `pkg/telemetry/normalize`, with table tests on real SQL from MySQL, Postgres and
  SQLite, and fuzzing:
  - SQL: literals, numbers, strings and placeholders (`?`, `$n`, `:name`) → `?`; multiple `IN` lists and `VALUES`
    compacted; comments removed; uniform whitespace; quoted identifiers (`` `a` ``, `"a"`, `[a]`)
    preserved; numeric `LIMIT`/`OFFSET` → `?`;
  - `http.client` URLs: numeric segments, UUIDs and long hexadecimals (12 characters or more, with at least
    one digit) → `{id}`, `YYYY-MM-DD` dates → `{date}`, query string and fragment removed; an extension
    stays (`42.json` → `{id}.json`). In v2 spans the description is rebuilt from
    `http.request.method` and `url.full`, because the name is only `GET <host>`;
  - in URLs and cache keys: an email (even with `@` written as `%40`) → `{email}`; a segment of at least 20
    characters among letters, digits, `-`, `_`, `+`, `=`, with letters and digits mixed (tokens, base64
    hashes) → `{token}`; credentials before the host are removed;
  - cache keys: the same variable segments, separated by `:`, `/` or `|`;
  - transaction names with `source = url`: like URLs, except an `http.server` transaction, a request that
    matched no route (with `SENTRY_TRACE_MISSING_ROUTES_ENABLED`, sentry-laravel's 404s and 405s, and what global
    middleware answers before routing, such as a CORS preflight or the maintenance mode's 503): it is named
    `Unmatched Route` (`event.UnmatchedRoute`), its URL only in the payload, and its `segment_name` has no method.
    The requests views list it as one route, `ANY Unmatched Route`, selected by name whatever the method.
- **Method in the key:** the name of a sentry-laravel transaction is only the route path
  (`/users/{id}`), so a route is method + name; for `http.server` segments the
  `segment_name` of spans and of `query_repeats` is also `METHOD name`. GET and POST on the same path are not
  added together.
- **Limits:** at most 1,000 spans per transaction; beyond that the slowest are kept and
  `transactions.spans_dropped` counts the dropped ones.
- **Cap on `span_groups`:** at most `RONDA_MAX_SPAN_GROUPS` groups per project (default 20,000),
  so that a DSN key in the wrong hands cannot grow the table without end. Ingest reads the
  number of groups of each project at every key reload. For a project at the cap, spans whose
  group does not exist yet go to the reserved group `group_hash = 0`, "(group limit reached)", and
  are counted in `client_outcomes` (`span`, `span_group_limit`); their repeats are dropped. The cap
  is soft: between two reloads a project can exceed it by 30 seconds' worth of new groups. The worker prunes,
  once a week, the groups that no aggregate and no span use any more (see
  [Worker](#worker)).
- **N+1, only for static transactions, in ingestion.** For each `transaction` item ingest counts the
  repetitions of each `group_hash` among the `db.*` spans kept (after the 1,000-span cap) and writes into
  `query_repeats` those from 2 up, in the same batch: `ts` is the start of the transaction,
  `total_duration_ms` the sum of the durations, `sample_rate` the transaction's. The threshold is applied
  at read time (`projects.n_plus_one_threshold`, from 2 to 100, default 5), so changing it also applies to the
  past.
- **`events.trace_id`** links errors to traces; **`events.transaction`** (the name of the
  event's transaction, truncated to 200) lists the issues of a route.

### Jobs, monitors and logs

- **Jobs: the `queue.process` transactions.** sentry-laravel opens a transaction for each *attempt* of a
  job, with these attributes in `contexts.trace.data` (names read from the fixtures and from the source of
  sentry-laravel 4.31): `messaging.message.id` (the payload's uuid, the same across all attempts),
  `messaging.message.retry.count` (`attempts() - 1`), `messaging.destination.name` (the queue) and
  `messaging.message.receive.latency` (seconds between publishing and the start of the attempt). They become
  columns of `transactions`: `message_id` (at most 100 characters), `retry_count`, `queue`,
  `queue_latency_ms`, with index `(project_id, message_id)`.
  - **Outcome of attempts:** `JobProcessed` closes the transaction with `ok`, `JobExceptionOccurred` with
    `internal_error`. A job that does `release()` throws no exceptions, so its attempt is `ok`: it
    can only be recognized because a later attempt arrives with the same `message_id`. The worker
    timeout kills the process and the transaction of that attempt never starts.
  - **Failed job** = the last known attempt (the highest `retry_count`, then the most recent `ts`) has a
    status other than `ok`. It is computed from the raw rows, not from the aggregates: a later attempt
    can always change the outcome.
- **Scheduler monitors.**
  - `monitors` (regular table): `project_id`, `environment` (`''` if missing), `slug` (at most 128
    characters, like sentry-php), schedule configuration (`schedule_type` `crontab` or `interval`,
    `schedule_value`, `schedule_unit`, `timezone`, `checkin_margin`, `max_runtime`), `state`,
    `last_checkin_at`, `last_status`, `next_expected_at`, `evaluated_at`, `muted`; unique on
    `(project_id, environment, slug)`.
  - **Who writes what.** Ingest creates the monitor at the first check-in and, when the check-in carries a
    valid `monitor_config`, updates its configuration; it updates `last_checkin_at` and `last_status`, and
    only from the rows actually inserted and if the check-in is the most recent it knows (`ts >=
    last_checkin_at`): an old check-in arriving late rolls back neither state nor
    configuration. The **state** is written only by the worker (see [Worker](#worker)): `state`,
    `next_expected_at`, `evaluated_at` and `muted` are not writable by `ronda_ingest` (per-column
    `GRANT`).
  - **Configuration** (the SDK's `monitor_config`, with the `in_progress` check-in): `crontab` (5 fields or a
    descriptor `@daily`…, at most 100 characters) or `interval` (from 1 to 10,000 with a unit), a `timezone`
    that `time.LoadLocation` knows (default `UTC`), `checkin_margin` from 1 to 1,440 minutes (default 1),
    `max_runtime` from 1 to 10,080 minutes (default 30): the defaults are Sentry's. An invalid
    configuration does not cause the check-in to be dropped; the monitor keeps the one it had.
  - **Deduplication:** `check_ins` is unique on `(project_id, check_in_id, status, ts)`: the same
    `check_in_id` has one row per status (`in_progress`, then `ok` or `error`), and a resent envelope
    repeats status and `sent_at` and adds nothing.
  - **Duration:** sentry-laravel 4.31 sends `duration: null` even in the final check-in; `duration_ms` is
    the SDK's when present, otherwise the view derives it from the `in_progress` row with the same
    `check_in_id`.
  - **Cap:** at most 1,000 monitors per project (the slug comes from the SDK). Beyond that, check-ins for new
    slugs are dropped and counted (`monitor`, `monitor_limit`).
  - **Time zone:** crontabs are evaluated in the monitor's `timezone`; the binaries import `time/tzdata`,
    because the distroless image has no `/usr/share/zoneinfo`.
- **Structured logs.**
  - `log` item (`application/vnd.sentry.items.log+json`): a container with `items`, each with
    `timestamp` (seconds, float), `level`, `body`, `trace_id` and typed `attributes`.
  - **Columns from attributes:** `sentry.environment` → `environment`, `sentry.release` → `release`,
    `sentry.message.template` → `template`, `sentry.trace.parent_span_id` → `span_id`; the other
    `sentry.*` stay in the attributes.
  - **Levels:** `trace`, `debug`, `info`, `warn`, `error`, `fatal`; an unknown one becomes `info`.
  - **Limits:** 1,000 logs per item, 8 KB of body, 100 attributes per log (the first ones in key order),
    keys up to 200 bytes, text values up to 2 KB, numbers up to 32 digits. Key scrubbing
    as for events; the body is not touched, like an event's message.
  - **`id` and deduplication:** logs have no id from the SDK. The `id` is a `uuidv7`: the 48 time bits are the
    milliseconds of the timestamp, the random bits come from the sha256 of the content (timestamp to the
    nanosecond, level, body, trace, span and attributes). A resent envelope produces the same ids and
    `(project_id, id, ts)` drops it; two identical logs at the same instant become one.
  - sentry-laravel sends the logs of the `sentry_logs` channel without a template, with the placeholders already substituted
    and the context flattened into the attributes; the template is present only with `\Sentry\logger()->info('… %s',
    [$value])`. `@sentry/vue` 11 sends it with `Sentry.logger.fmt`.

### Release health

- **Items.** `session` (an update of one session) and `sessions` (groups the SDK has already counted)
  go into `session_updates`: an update is a row with `sid`, status, `errors`, `init`; a group of
  a `sessions` item (at most 100 per item) is a row with its counts. The `did` (user or
  device) is saved only as the sha256 of `project_id` and `did`, never in clear. The unique key is a
  hash of the item and of the group's position, so a resent item is dropped.
- **Protocol rules** (sessions spec, develop.sentry.dev/sdk/telemetry/sessions, v1.7):
  each update carries the **whole** state of the session and the last one wins; the first has `init: true`;
  the statuses are `ok`, `exited`, `crashed`, `abnormal`, `unhandled`, and the four other than `ok` are
  terminal; `errors` is a counter that goes up, and a crash increments it; "errored" is not a status: "an
  `ok` session with `errors > 0` is considered errored", and crashed and abnormal "are also errored, but are
  subtracted from the final count"; in a `sessions` item `exited` are the exits without errors and
  `errored` the exits with errors.
- **How they are counted** (Ronda's decision, where the spec is silent):
  - **started:** the update with `init: true`, one per session; for a group, the sum of all its
    counts (they are already closed sessions);
  - **ended normally / crash / abnormal / unhandled:** the update with that status, which is
    terminal and therefore unique; for a group, `exited` + `errored`, `crashed`, `abnormal`, `unhandled`;
  - **with errors:** the distinct sessions (`hyperloglog` on `sid`) with an update with `errors > 0` or
    in a terminal status other than `exited`, minus crashes, abnormal and unhandled; for a group, `errored`;
  - **users and users with crashes:** `hyperloglog` on the hashed `did` of the `init` updates and of the
    `crashed` ones;
  - an `ok` update after the `init` does not count as a start; a session without `sid`
    (allowed if it is born already `exited`) is counted as is.
- **Crash-free sessions** = 1 − crashes / started; **crash-free users** = 1 − users with crashes / users,
  as Sentry defines them (docs.sentry.io/product/releases/health: "percentage of sessions not
  ended by a crash", "percentage of distinct users who did not experience a crash"): abnormal and
  unhandled are not crashes.
- Bucket: the time of the update (`timestamp`, or the receipt); for a group, its `started`. An item
  without a release or with an unknown status, and the groups beyond 100, are counted as `session_invalid`.

## Data model and storage

Two worlds in the same database: the metadata in regular tables managed by the Laravel Go ORM, the
telemetry in TimescaleDB hypertables written by ingest in hand-written SQL and read by `apps/web/telemetry`
(the read `EventStore`). It is the only place to rewrite if one day a ClickHouse adapter is needed.

### Metadata

| Table | Contents |
|---|---|
| `users` | accounts, `is_admin` (only one, partial unique index), 2FA, `last_login_at` |
| `organizations`, `organization_user` | organizations; role and `alerts_muted` per membership |
| `invitations`, `email_changes` | tokens saved as sha256, expiry, single use |
| `projects`, `project_keys` | platform, rate limits, CORS origins, N+1 threshold, `deletion_requested_at`; revocable DSN keys |
| `issues` | fingerprint unique per project with its parts, status, first/last seen, count, first and last release, assignee and who assigned it (`assigned_by`), `resolved_at`, `regressed_at` |
| `issue_environments` | per issue and environment: first/last seen and count |
| `issue_last_events` | the latest event of each issue (same columns as `events`, payload included), kept past the event retention; deleted with the issue |
| `issue_aliases` | fingerprints of merged issues → issue that absorbed them, with parts and title |
| `issue_activity`, `monitor_activity` | alert outboxes, consumed by the worker: new issues and regressions from ingest, assignments and status changes from users (with `actor_id` and `data`) |
| `issue_history` | user actions: resolved, ignored, reopened, assigned, merged (`data` in `jsonb`, with `api_key` and `note` for actions via MCP) |
| `monitors` | scheduler monitors: configuration from the SDK, state from the worker |
| `span_groups` | (project_id, group_hash) → op, normalized description, connection (queries), first_seen |
| `alert_channels`, `alert_rules`, `alert_rule_channel`, `alert_deliveries` | channels of the organization or of a project (`project_id`), rules per project (the one of a project webhook tied to its channel), delivery queue and log, towards a channel or a user (`user_id`) |
| `notification_settings` | per user, the personal emails (assignment, status change) on or off; without a row, on |
| `api_keys`, `api_key_organizations` | personal API keys for the MCP server: sha256, permission, organizations (all or a list), expiry, last use and IP, revocation |
| `api_key_calls` | log of MCP calls per key (tool, project, outcome, duration), 30 days |
| `instance_settings` | one row: instance retention, who changed it and when |
| `sessions`, `cache`, `jobs`, … | framework tables |

`issues`, `issue_environments`, `issue_activity`, `monitors` (configuration and last check-in) and
`span_groups` are regular tables but ingest writes them, with per-column permissions; `web` changes the status,
`resolved_at` and assignee of issues, the `muted` of monitors, and merges issues. `issue_history` must not be
confused with `issue_activity`: the former is the history of user actions, the latter the outbox, into
which `web` writes only user activities (assignments and status changes).

### Telemetry (hypertables, daily chunks)

| Table          | Main columns |
|----------------|--------------------|
| `events`       | ts, received_at, project_id, event_id, fingerprint, level, platform, environment, release, title, culprit, trace_id, transaction, user and tags (`jsonb`), scrubbed event (`jsonb`); unique `(project_id, event_id, ts)` |
| `client_outcomes` | per-minute bucket, project_id, source (`sdk` or `server`), category, reason, quantity (upsert by key) |
| `transactions` | ts, received_at, project_id, environment, release, trace_id, segment_id, name, source, op, status, http_method, http_status, duration_ms, sample_rate, spans_dropped, user (`jsonb`), payload (`jsonb`, without the spans), job columns; unique `(project_id, trace_id, segment_id, ts)` |
| `spans`        | ts, project_id, environment, trace_id, segment_id, span_id, parent_span_id, op, group_hash, segment_name, segment_op, status, duration_ms, sample_rate, http_status, cache_hit; unique `(project_id, segment_id, span_id, ts)` |
| `query_repeats` | ts, project_id, environment, segment_op, segment_name, trace_id, segment_id, group_hash, repeats, total_duration_ms, sample_rate; unique `(project_id, segment_id, group_hash, ts)` |
| `check_ins`    | ts, project_id, environment, monitor_id, check_in_id, status, duration_ms, trace_id; unique `(project_id, check_in_id, status, ts)` |
| `logs`         | id, ts, project_id, environment, release, level, body, template, trace_id, span_id, attributes (`jsonb`); unique `(project_id, id, ts)` |
| `session_updates` | ts, project_id, key, environment, release, sid, did_hash, aggregate, started, exited, crashed, abnormal, unhandled, errored_count, errored; unique `(project_id, key, ts)` |

Indexes beyond the unique keys, where a view asked for them: events by issue, trace and transaction;
transactions by `message_id` and user (partial, on users with an `id`); logs by `(project_id, ts desc)` and
trace; check-ins by monitor. The trace indexes are enough even on compressed chunks, segmented by
`project_id` (measured on 1.4 million transactions and 14 million spans over 7 days: 1–2 ms with `ts ± 1 h`).

**Compression:** hypertable chunks older than 1 day, segmented by `project_id`; the
per-minute aggregates after 2 days (beyond the refresh window), the hourly and daily ones after 7.

### Aggregates

The dashboard views never read the raw tables for charts, but continuous aggregates in the
`aggregates` schema:

| Aggregate | Key | Measures |
|---|---|---|
| `transaction_stats_1m`/`_1h`/`_1d` | project_id, environment, op, http_method, name | weighted and raw count, errors (with `http_status` only 5xx, without it a status other than `ok`), weighted counts per HTTP status class, sum and `uddsketch` of durations |
| `span_stats_1m`/`_1h`/`_1d` | project_id, environment, op, group_hash, segment_op, segment_name | the same measures, plus cache hits and reads |
| `issue_counts_1m`/`_1h` | project_id, fingerprint | events |
| `job_stats_1m`/`_1h`/`_1d` | project_id, environment, name, queue (`op = queue.process`) | jobs (first attempts), weighted and raw attempts, failed attempts, duration (sum and sketch), queue wait of first attempts only |
| `log_counts_1m` | project_id, environment, level | logs |
| `session_stats_1m`/`_1h`/`_1d` | project_id, environment, release | started, exited, crashes, abnormal, unhandled, terminal updates, `hyperloglog` of sessions with errors, of users and of users with crashes |

- Percentiles use `uddsketch` and distinct counts `hyperloglog` from `timescaledb_toolkit`: the database
  image is `timescale/timescaledb-ha`, which includes the toolkit, and the migrations fail with a
  clear message if the extension is missing.
- The hourly ones are aggregates on top of the per-minute ones, the daily ones on top of the hourly ones, with `rollup` of the
  sketches; all real-time (`materialized_only = false`).
- **Refresh:** every minute the per-minute aggregates, over the last **25 hours**; every hour the hourly and
  daily ones, over the last 3 days. The 25 hours cover `store.LateAfter`: a row accepted up to 24
  hours after its bucket enters the aggregates at the first refresh, which recomputes only the invalidated
  intervals; hourly and daily get it from the level below. The window stays within the span
  retention (minimum 1 day: see [Retention](#retention)), or a refresh would empty buckets whose raw
  data is no longer there.
- **Batches:** invalidations are time ranges of the whole table, not of a project: late rows
  scattered over the day make the whole day recompute, for all projects. That is why a run of
  a per-minute aggregate does at most 3 batches of 60 buckets, most recent first (`buckets_per_batch`,
  `max_batches_per_execution`, `refresh_newest_first`), and the rest goes to the following runs.
- **Measurements**, 15 million logs, 500,000 job attempts and 100,000 commands in the last 24 hours, 12-core
  Mac: at steady state the 25-hour refresh costs 214–221 ms for `log_counts_1m`, 6 ms for `job_stats_1m`, 4 ms
  for `transaction_stats_1m`. After a wave of 100,000 logs and 10,000 attempts between 3 and 24 hours earlier, a
  refresh without batches would recompute the whole day (55 s for logs); with batches each run costs from 1.5
  to 5.3 s and the wave is in the aggregates after 8 runs. The hourly ones cost 50–60 ms even after the wave.
- **Policies in one place** (`database/migrations/aggregates.go`). A refresh job starts as soon as its
  policy exists, and an `ALTER` or a `DROP` on the same view that crosses it deadlocks: migrations
  that touch aggregates first remove the views' jobs, wait for the running ones, then add the
  policies with the first run one interval later. In the test database copies the jobs are stopped
  (seeder `test_jobs`, only on `*_test_N` databases) and the tests read the aggregates in real time.
- **`aggregates` schema, outside the `search_path`:** the framework's `migrate:fresh` does `DROP VIEW` on the
  views it finds, and TimescaleDB rejects it on continuous aggregates, while the `DROP TABLE ... CASCADE`
  of the hypertables takes them away.
- **Reading: a single helper** in `apps/web/telemetry` (`Range`) chooses the sources, and no view
  chooses on its own:
  - totals up to 6 hours: the per-minute aggregates;
  - totals up to 24 hours: the hourly ones, real-time, which take the materialized buckets up to the watermark and
    compute the rest from the per-minute aggregates. A hand-written union with "the last hour" would not
    be enough: the hourly refresh lags behind by up to two full hours;
  - totals beyond 24 hours (7 and 30 days): the daily ones. Over 30 days of a project with 200 routes and
    3,000 span groups the hourly ones are 1.6 million rows, and the rollup of a sketch costs about 10 µs;
  - chart periods and buckets: 1 h → 1 min, 6 h → 5 min, 24 h → 15 min, 7 d → 1 h, 30 d → 6 h. The
    period ends now and starts aligned to the bucket, to the UTC hour or day, so the last bucket
    is partial. Charts read the per-minute aggregates for buckets shorter than an hour and the hourly ones for
    the others, never the daily ones;
  - in the span group lists the per-group sums choose the rows to show, and only their
    sketches are combined: that is why the query list is not sorted by p95;
  - raw data only for the bounded lists (the slowest transactions and runs, the N+1
    occurrences, the latest jobs and runs) and where the aggregates lack the dimension (users).
- **Total time and weighted averages:** total time = `sum(duration_sum * weighted_count / count)`, average =
  total time / `sum(weighted_count)`: `duration_sum` is the raw sum, and multiplying it by
  `weighted_count / count` extrapolates it like the counts. A single SQL fragment, reused by every view. The
  percentiles come from the sketch, which is not weighted: with different `sample_rate`s in the same bucket they are the
  percentiles of the sample.

### Retention

Retention is set per data type, for the whole instance, by the instance admin (`/admin` area),
within these limits:

| Data | Default | Minimum | Maximum |
|---|---|---|---|
| Spans | 7 days | 1 | 30 |
| Events and session updates | 30 days | 7 | 90 |
| Transactions and query repeats | 30 days | 7 | 90 |
| Logs | 30 days | 7 | 90 |
| Check-ins | 30 days | 7 | 90 |
| Per-minute aggregates | 30 days | 7 | 90 |
| Hourly aggregates | 395 days | 30 | 400 |
| Daily aggregates | 395 days | 90 | 800 |

- Each aggregate level lasts at least as long as the one below (hourly ≥ per-minute, daily ≥ hourly): long
  charts read the level above. Charts go up to 30 days, the hourly minimum.
- The values are in `instance_settings` (one row, with who changed them and when; the limits are also
  table constraints) and are applied by changing TimescaleDB's retention policies with `alter_job`
  in the same transaction: retention drops whole chunks, without row-by-row `DELETE`.
- Lowering it asks for the confirmed password and says beforehand how much the next run of the
  policies (within a day) will delete: the sum of the size of the chunks beyond the new limit
  (`chunks_detailed_size` on `show_chunks`).
- Ingest reads the event retention at every key reload.
- `client_outcomes` stays at 30 days: the Usage page goes up to 30 days.
- **No per-project retention:** on compressed chunks it would be a row-by-row deletion, which
  decompresses; retention drops whole chunks, which contain all projects.
- **The latest event of each issue stays** past the event retention, in `issue_last_events` (one
  row per issue, outside the hypertables, deleted with the issue): issues stay forever, and without
  it an issue not seen for 30 days would have no stack trace. Ingest writes it in the
  batch transaction, with the issue upsert; an event replaces it only if it is more recent by
  at least an hour (`keptEvery`), so a frequent issue rewrites its payload at most once an hour and
  a late, older event never replaces it. The issue page and the MCP tools
  read it (`telemetry.KeptEvent`) when no event of the issue is within the retention any more, without a
  selection on the chart: on its own, without trace, logs or navigation between events. Merging two issues keeps
  the more recent of the two. It contains what the event contained, user included if the SDK sends it: it stays
  as long as the issue (that is, the project) does. Two caps, so that a DSN key public in a browser does not
  fill the table forever with a new issue per request: only a payload up to
  256 KiB is kept (`MaxKeptBytes`; a real Laravel one weighs about 35 KB), and a project with 10,000 kept
  events (`MaxKeptEvents`, counted at every key reload) does not add any for new issues,
  while those that have one keep updating it. At worst 2.5 GB per project.
- With spans at 1 day, a per-minute aggregate refreshed up to 25 hours back can recompute a
  bucket in the last hour of retention whose spans have already been removed, if a late row
  invalidates it: the case is rare and costs at most that bucket.

## Multi-user and multi-project

Even with a single user you create several organizations and several projects, each with its own keys and
settings.

- **Hierarchy:** instance → organizations → projects → DSN keys. Every query on the telemetry filters by
  `project_id`, and every project belongs to a single organization.
- **Per-project settings:** name, platform (Laravel, JavaScript, React Native, other: for React
  Native only the label and the configuration snippet, no dedicated support), rate limits
  per category, allowed CORS origins, N+1 threshold, DSN keys.
- **Views:** every project has all the sections in the menu, with or without data and whatever the
  declared platform; a view without data says so on the page ("No jobs in this period" and similar).

### Registration and instance admin

- Registration is open only as long as no user exists. The first user becomes the instance
  admin (`users.is_admin`). In production, with the dashboard public, it also asks for the **setup
  token** (`services.SetupToken`, `crypto/rand` per process): `web` writes the link with the token to its
  log the first time `/register` is opened, and whoever cannot see the logs cannot register even if they get there first.
  In development and in tests it is not needed. A partial unique index (`on users ((true)) where is_admin`) allows
  only one admin: if two simultaneous registrations both see `users` empty, the second insert
  fails and that registration turns out closed.
- Only the instance admin creates organizations; whoever creates an organization becomes its owner.
- Everyone else gets in only by invitation.
- **Admin area** (`/admin`, only for the instance admin, `404` for everyone else):
  - **Retention** (see [Retention](#retention));
  - **Storage:** per hypertable and aggregate (for an aggregate, its materialization hypertable)
    total, compressed and uncompressed space, compression ratio, chunks and period covered, and the
    database space (`hypertable_detailed_size`, `hypertable_compression_stats`,
    `timescaledb_information.chunks`, `pg_database_size`); 22–45 ms on a 6 GB database;
  - **Users:** the accounts, read-only, with organizations, last login and 2FA;
  - **API keys:** all the keys of the instance (owner, permission, organizations, expiry, last
    use), without secrets, with revocation.

### Roles per organization

| Role   | Can |
|--------|-----|
| owner  | Everything: renames the organization, manages owners, admins and members, projects and keys |
| admin  | Projects, keys and project settings, alert channels and rules, project webhooks, muting and deleting monitors, merging issues; invites and removes members (not owners or admins) and regenerates their invitations |
| member | Reads organization, projects, DSNs and project webhooks; changes status and assignee of issues |

An organization always has at least one owner: the last owner cannot leave, be removed or be demoted.
The check locks the owners' rows (`FOR UPDATE`), so two concurrent operations do not leave
the organization without an owner.

### Invitations

- An invitation is always for an email: you get in only with that address (logged in with the same email, or
  creating the account with that email).
- Random 32-byte token (`crypto/rand`), saved as sha256 in `invitations.token_hash` (unique): the
  database never contains a valid link. Single use, revocable.
- **Expiry** chosen at creation: 1, 3, 7 or 14 days, default 7 (`expires_at`). It stays that: an
  expired invitation disappears from the pending ones and a new one is sent.
- The link is shown only once in the UI, to whoever creates the invitation, and goes out via queued mail. No signed
  URL: the token is already the secret.
- For a pending invitation, **"Resend email"** and **"Copy link"**. Only the token's hash is saved, so
  neither can reuse the previous link: both generate a new token, which replaces the hash and
  invalidates the previous link. "Resend email" sends it to the invitation's address; "Copy link" shows it once
  in a dialog. Together they have a per-user rate limit (10 an hour), and follow the role rules:
  an admin regenerates only member invitations.
- The invitation email says who is inviting, the organization, the role, the expiry and that you get in with
  that email.
- Whoever already has an account accepts only when logged in with the same email as the invitation. Whoever does not have one creates
  the account from the link, with the invitation's email, which is not marked as verified: whoever sent the invitation has the
  same link. Removing or demoting a member revokes the invitations their role can no longer send.
- An expired, revoked, already used or nonexistent invitation shows the same generic error page.
- Owners invite with any role; admins only members.

### Deleting a project

Deleting a project immediately revokes all its keys and sets `projects.deletion_requested_at`: from
that moment the project is hidden in the UI and ingest rejects its keys within the cache
reload. The queued job `jobs.DeleteProject` deletes the project's rows from every hypertable
(`events`, `client_outcomes`, `transactions`, `spans`, `query_repeats`, `check_ins`, `logs`,
`session_updates`), from `span_groups`, from the aggregates' materialization hypertables (a refresh
would only recompute the buckets in its window: older ones would keep names and counts until the
retention), the `issues` (with activity, environments, history and aliases in cascade) and finally the project, with
the monitors in cascade. The job is idempotent: if it fails halfway, the retry picks up from where it had got to.
Every new telemetry table must be added to this job.

### Account and access

- **Sessions:** no "remember me"; they expire after 7 days of inactivity (`SESSION_LIFETIME=10080`). The
  session is regenerated after login, logout and password change; the others can be closed from the settings.
- **Password confirmation:** sensitive actions require the password confirmed in the last 15
  minutes (timestamp in the session), checked on the server (`middleware.RequirePassword`) and asked for in the UI
  (`ConfirmsPassword`): enabling and disabling 2FA, regenerating the recovery codes, changing email,
  revoking a key, removing a member or changing their role, deleting a project, lowering the
  retention. The forms that check the current password (the confirmation, the password change, "log out other
  sessions") share a single counter: 5 failures per minute per user.
- **Password:** minimum 12 characters, maximum 72 **bytes** (bcrypt's limit, beyond which it would truncate without
  warning).
- **Encrypted sessions in the database** (`SESSION_ENCRYPT=true`): recovery codes and invitation links
  pass through the session for one request.
- **2FA**, optional for everyone, whatever the role (once mandatory for owners and admins; the requirement
  was removed by project choice):
  - TOTP RFC 6238 (SHA1, 6 digits, 30 s step, ±1 step tolerance), written with the standard library;
  - encrypted secret (`crypt.Encrypted`); the last counter used is saved and a code with
    an equal or earlier counter is rejected, so the same code does not work twice;
  - 10 recovery codes shown once and saved as sha256, single use;
  - PNG QR code generated server-side with `rsc.io/qr`, plus the secret for manual entry.
- **Login:** `auth.Validate` on the password; with 2FA active the user's id goes into the session for 5
  minutes, then the login after the code. Same error message for a nonexistent email and a wrong
  password. Login updates `users.last_login_at`.
- **Rate limits** (only failures count): login per email+IP (5 per minute) and per email on any
  IP (20 an hour), 2FA challenge per user+IP (5 per minute) and per user on any IP (20 an hour), password
  reset and invitation acceptance per IP; email changes 3 an hour per user; test notifications
  5 per minute per user; invitations 20 an hour and resends and regenerations of invitation links 10 an hour per user;
  issue status and assignee changes 30 per minute per user (each can send emails and messages). The per-user limit on any IP prevents trying all the TOTP codes
  from many addresses; the price is that whoever knows an email can block its logins for an hour.
- **Email change:** requires the confirmed password. A verification link goes to the new address (32-byte
  token saved as sha256 in `email_changes`, 60-minute expiry, single use, opened while logged in as
  the same user) and a notification to the old one. A new request cancels the previous ones. The address
  changes only when the link is opened, if nobody has taken it in the meantime.

## Dashboard

### Interface

Text in English; shadcn-vue components (on top of `reka-ui` and Tailwind) in `resources/js/components/ui/`,
composed by our own in `resources/js/components/`; system fonts, tabular numbers. Palette: night
panel with a single amber accent ("the patrol's lantern") for active elements and main actions; the
data have their own colors (`--data-*`, `--op-*` in `resources/css/app.css`), the same in every view. Light,
dark or system theme, chosen from the user menu and saved in the browser; a script with the CSP
nonce applies it before the first paint.

Persistent layout: sidebar on the left (shadcn-vue), collapsible to icons only (button at the top or
Cmd/Ctrl+B, state in a browser cookie) and off-canvas on phones. At the top the project
and organization switcher, at the bottom the user menu (with the admin area for the instance admin); in between the
sections of the context: of the project (all of them, with the number of unresolved issues next to Issues,
shared by the middleware in `currentProject`), of the organization,
of the account or of the admin area. Above the page, a bar with the path (project / section) and, on the
right, environment and period for the views that have them. `/` leads to the last organization and the last project visited (in the session) or
to onboarding.

Project sections: Dashboard and Issues; Activity (Requests, Jobs, Commands, Scheduler, Queries, N+1,
Outgoing HTTP, Cache); Monitoring (Users, Logs, Releases); at the bottom Alerts and Settings (with Usage). Full-width pages; every
chart sits in a panel with a label, main value and a legend with the totals; the tooltip shows the
bucket (start – end) and the value of each series. Environment and period (1h, 6h, 24h, 7d, 30d; default
24h) are shared across tabs and live in the query string.

**Custom period.** `from` and `to` (ISO 8601, UTC) in the query string take the place of the preset
when present; `period` stays, and it is the preset "Reset" goes back to. Environment, period and range
follow the user from one section to another: the layout remembers the last ones a page showed
(`composables/useRange`, for the life of the browser tab) and the sidebar links carry them, even
passing through pages that do not use them (an issue, the scheduler); the period only from the views that have
one, not from the issue list, which has its own. Only a preset or "Reset" (the range) and
"All environments" (the environment) remove them. Each view checks the range against its own limits and, outside them, goes back
to the preset.
- Minimum duration 5 minutes; `to` no later than now (a selection that reaches the right edge of the chart,
  whose last bucket ends after now, ends now; more than an hour in the future is not valid); `from`
  no older than the retention of the data the view shows (the hourly aggregates for the
  performance, job, command and release views; events for issues; logs and per-minute counts for Logs; the
  30 days of `client_outcomes` for Usage). An invalid value, or one outside these limits, goes back to the
  preset without an error, like any filter outside the whitelist.
- `Range` remains the only thing that chooses the sources, with the preset rule: the bounds are rounded
  outward to the minute up to 6 hours (totals from the per-minute aggregates), to the hour up to a day (totals
  from the hourly ones), to the day beyond (totals from the daily ones, charts from the hourly ones), so the totals read
  whole buckets. A range that starts before the retention of the per-minute aggregates reads the
  hourly ones and is rounded at least to the hour. The chart bucket follows the duration (1 minute up to an hour, then
  5 and 15 minutes, 1 hour up to 7 days, 6 hours up to 30, a day beyond), never below the chosen source.
  Rounding a 20-day range to the day widens it by less than a day, and the totals remain
  a table without parameters; joining hourly ones at the ends and daily ones in the middle would have required the bounds inside
  the source name of every query. Queries receive the bounds as parameters, never interpolated.
- Reads of raw rows (transactions and issues of a route, filter by user, affected users of an
  issue) cover at most the last 30 days of the range, the limit they had with the presets; the totals
  stay from the aggregates over the whole range.
- Dragging on a time chart selects a horizontal range (ECharts' `brush` in
  `lineX` mode, always active): on release the page reloads with `from`/`to`, with the other
  filters. The `brush` leaves the chart as it is while selecting; `dataZoom` would zoom it on the client with
  the buckets of the old period, and the server recomputes sources and buckets anyway. A single period
  picker component (presets, custom range as text, "Reset") in all the views that
  have a period; in an issue's detail the navigable events and the affected users are also
  within the range, and in Logs the histogram filters the list.

### Reading the telemetry

The `apps/web/telemetry` package is the only one that reads the telemetry. Hand-written SQL, parameters always
bound, sorting and filters from a whitelist (a value outside the whitelist goes back to the default, it does not error).
Every function receives `project_id`, or the ids of the projects of the route's organization. Issues are
looked up through the project, events through the issue's fingerprints.

An event reaches the frontend only as `telemetry.EventView`: the payload is hostile input even after
scrubbing, and a Go normalizer brings it into a fixed, bounded structure (truncated strings, frames,
breadcrumbs, headers, tags), which accepts any shape without panicking (fuzzing). The frontend shows
only that, always as text; the raw JSON only as formatted text, also truncated. The transaction
view uses the same normalizer for request, user, tags and contexts.

### Issue views

- **List:** filters by status (`unresolved` by default), environment (through `issue_environments`),
  period on `last_seen` and search on title and culprit (`ILIKE`, with `%`, `_` and `\` escaped).
  Sorting by `last_seen` (default), `first_seen` or `times_seen`, with keyset pagination on
  `(column, id)`. It updates with polling every 5 seconds, paused when the tab is not visible, which
  also carries the count of open issues for the sidebar: the rows already shown update in
  place, without changing order; issues new to the page (new, or back at the top with an event)
  wait behind an "N … · Show" notice, so the table does not shift under the pointer. Other
  filters or another page replace the list immediately. No WebSocket: Laravel
  for Go's broadcasting wants Reverb, which self-hosted would be one more service, and new issues are born in ingest.
  One table: id, level, title and culprit, trend over 24 hours, events, affected users (the distinct ids
  in the retained events, merged issues included, loaded after the list), first and last seen,
  assignee; the event and date headers change the sorting, and the assignee can be changed from the
  row. Status (Open, Resolved, Ignored, All) and assignee (All, Unassigned, Mine) are quick choices.
- **Actions:** resolve, ignore, reopen and assign, also on several issues in one request (at most 100),
  which touches only the issues of the project in the URL: an id from outside changes nothing. A member can do them too;
  the assignee must be a member of the organization. Every action writes `issue_history`; resolving
  sets `resolved_at`, reopening or ignoring clears it.
- **Assignment:** `issues.assignee_id` and `issues.assigned_by` (who assigned it; cleared when the
  issue goes back to having no assignee). The list shows the assignee and filters by "assigned to me",
  "unassigned" or a member (`assignee` in the query string: `me`, `none` or an id, from a whitelist: a value
  that is not a member goes back to "all"). Whoever leaves the organization loses their assignments, and the
  issues they had assigned lose `assigned_by`.
- **User activity in the outbox:** an assignment and a manual status change write, in the
  same transaction as the action, a row of `issue_activity` for each issue that actually changes (always with
  `data`, which `ronda_ingest` cannot write: a constraint leaves ingest only `new` and `regressed`): `assigned`
  (with `actor_id` and in `data` the previous and the new assignee) or `resolved`, `ignored`, `reopened`
  (with `actor_id` and the previous status). An action that changes nothing writes nothing; one that
  fails leaves no activity. The same `alerts.outbox` tick delivers them (see [Alerts](#alerts)).
- **Detail:** sparkline, charts and affected users are deferred props; sparkline and charts read
  `issue_counts_1m`/`_1h` with `Range`, the affected users count the `events`. Events of an issue:
  latest, first, previous and next by keyset on `(ts, event_id)`; an `event_id` in the URL must
  belong to that issue, otherwise `404`. The issue's releases lead to the release page;
  the history joins `issue_history` with `first_seen` and `regressed_at`. Every 10 seconds (paused with the
  tab hidden) the page rereads issue, history and environments, so status and assignee follow
  what others change; the event shown stays the same.
  At the top the exception (handled or not, type, message, the file of the first app frame) with the stack
  trace, and the event's framework and runtime versions (`EventView.versions`: Laravel from `modules`,
  the language from `contexts.runtime`). Below, the last 15 occurrences (deferred, in the range chosen on the
  chart if there is one): `telemetry.Occurrence`, a fixed, truncated row, never the payload, with when,
  origin (request with method from a whitelist and route; job from the `queue.job` breadcrumb, for events from
  `queue:work`, `queue:listen`, `horizon:work`; other command from its tag), title and user.
  **Copy as Markdown** and **Copy AI prompt** compose the text in the browser from what the page already has.
  At the top an "Exception Summary" (class, message, file where it was thrown and first app file,
  UTC timestamp, handled or not, request/job/command execution with the occurrences rule, versions);
  then issue, event, request method and URL, exceptions with the code lines of the culprit
  frame and the stack (runs of vendor frames collapsed); never user, headers, query or request
  body. The prompt wraps the report in `<error-report>` and says to treat it as data.

### Merging issues

- `issue_aliases` (project_id, fingerprint → issue_id): merging B into A moves B's fingerprint onto A, along with
  those already aliased to B, adds up the counters (`times_seen`, first and last seen, releases), merges
  `issue_environments`, writes `issue_history` on A and deletes B. The oldest by `first_seen` stays
  (on a tie, the lowest id); the confirmation in the UI says which.
- A single transaction, with locks on the issues involved taken in id order: two concurrent merges that
  cross are serialized, and the second either no longer finds the deleted issue or continues the chain;
  no alias points to a deleted issue.
- Ingest resolves the fingerprint through the aliases in the same query that marks the inserted rows: an
  event with B's fingerprint counts in A. Events keep their fingerprint; A's views
  read the events of all its fingerprints (list, detail, navigation, charts, affected users),
  and the joins between events and issues (traces, jobs, users, routes) go through the aliases. A's detail shows
  the parts of the merged fingerprints.
- Only admins and owners, only issues of the same project. No splitting. From the console,
  `ronda:issues:merge --project=<id> --issues=<id,id>` (same action).
- **Known race with ingest:** a batch that resolved the aliases before the merge commit and does the upsert
  after B's deletion recreates an issue with B's fingerprint, with that batch's events. The
  following events go to A (the alias wins over the issue's own fingerprint, in ingest and in the views); the reborn
  issue merges into A again without errors. The case requires a batch in flight at the instant of the merge, and
  costs one issue to merge again.

### Performance views

- **Requests:** transactions with `op = http.server`, a route is method + name; requests are split
  into 1/2/3xx, 4xx, 5xx, and the duration shows p50 – p99 (the aggregates have no minimum and maximum), average and
  p95. A route's detail lists its requests in the period (from the rows of `transactions`,
  so with sampling a part of them), most recent first, 50 per page up to 50 pages:
  `telemetry.RequestRow`, a fixed, truncated row, never the payload (when, method, request URL,
  status, duration, user). Filters from a whitelist: duration at least the route's average, p50, p95 or p99
  (`slower`), status class 1/2/3xx, 4xx, 5xx (`status`, with the counts of the three under the other
  filters), text in the URL (`query`). Then the issues of its events. A command has its latest runs.
- **Queries:** groups with an `op` starting with `db` (not `db.transaction`), the most called first.
  Filter by connection (`connection` in the query string, at the top next to the environment, or from the
  table column) on list, totals and charts. Type (read, write, schema, transaction, other) and
  SQL colors are computed by the browser from the text (`lib/sql.ts`), as text, never markup; the detail
  also shows the SQL formatted, one clause per line.
- **N+1:** (route, query) pairs from `query_repeats` with `repeats >= threshold`.
- **Outgoing HTTP:** `op = http.client`, per host (extracted from the normalized description) and per
  endpoint.
- **Cache:** `op` starting with `cache.`; hit rate = `cache_hits / cache_lookups`, per normalized
  key.
- Project **Dashboard**: activity (requests and duration), most frequent issues, slowest routes by
  p95, jobs, users.
- **Users:** the `user` context of transactions and events with an `id` (sentry-laravel sends it with
  `send_default_pii`): name and email from the SDK, truncated to 200 characters. The aggregates do not have
  the user: user list, users per bucket and authenticated or guest requests are read from the raw rows,
  with the partial index `(project_id, "user"->>'id', ts desc)`. The **user filter** (`user` in the
  query string) in the request views reads, instead of `transaction_stats`, a subquery with the
  same columns computed per minute from the user's transactions.
- **Search** (`query`) on the server: escaped `ILIKE` on route method and path, normalized SQL,
  users' id, name and email. The lists stay bounded (100 routes and queries, 200 users).

### Traces

- **At organization level:** `/orgs/{org}/traces/{trace_id}` gathers transactions and spans from all
  the projects of the organization with that `trace_id` (frontend → backend). The project ids are computed
  by the server from the route's organization, never from the input; what is in projects of other
  organizations does not appear, not even in the counts. A `trace_id` with no rows in the organization is
  `404`. Opened from a project's views (requests, queries, jobs, logs, scheduler, issues) the same page
  sits under the project, `/orgs/{org}/projects/{project}/traces/{trace_id}`, so it keeps its
  navigation, with the section it was reached from highlighted; it still shows all the projects of the trace.
  At the top a link goes back to the page it was opened from, as it was (filters and list page
  included: the layout remembers the project's last page, `composables/useBack`); opened from a link,
  to the request's route, or to Requests.
  A project outside the organization is `404`. Links from the MCP server stay the organization ones.
- **Request:** if the trace has an `http.server` transaction, the page opens on it: URL, status,
  date, duration, environment, release and server (`server_name`), the user, the events it produced (queries,
  outgoing requests, cache, queued jobs, mails, views: count and duration, from the spans of its project) and
  the headers, as the SDK sends them and scrubbing leaves them. All from `TransactionView`, text only.
  The box starts closed, only the "method URL … status" line, and opens with a click.
- **Waterfall legend:** a click on a family (Transaction, Database, HTTP, Cache, View, Queue,
  Other, the same color rule as `lib/ops.ts`) removes its rows from the waterfall, another puts them
  back; the others stay in place, on the same scale.
- **Time hint:** trace links carry `?ts=<unix>`, and the lookup looks at `ts ± 1 h`;
  without `ts`, the last 7 days. All lookups are time-bounded, so they touch few chunks.
- **Waterfall built in the backend**, Vue only draws:
  - tree from `parent_span_id`, also across projects (the frontend's `http.client` span is the parent
    of the backend's transaction); transaction roots are nodes like spans;
  - offsets and widths in milliseconds from the start of the trace; a child that sticks out of its parent (different
    clocks across services) is shown as is;
  - self time = duration minus the union of the children's intervals, clipped to the parent;
  - a span whose parent is missing goes under the root of its transaction, marked "parent missing";
  - consecutive siblings with the same `group_hash`, 3 or more, become an expandable "× N" row;
  - bounded reads and rows (200 transactions, 20,000 spans, 100 errors, 2,000 rows); the tree withstands
    cycles and nonexistent parents (`FuzzBuildTrace`); a warning if a transaction has `spans_dropped > 0`.
- **Linked errors:** the events with that `trace_id` are markers on the span of
  `contexts.trace.span_id` or, if missing, on the root of their transaction; from an event's detail,
  "View trace" if a transaction with that `trace_id` exists.
- **Trace logs:** by `trace_id` in the organization's projects, from one minute before the start to
  five after the end, at most 500; a "Logs" tab and a marker on the spans with logs. An event's
  detail shows "Logs in this trace" (± 1 hour, at most 100).

### Jobs, commands and scheduler

- **Jobs.** The list reads `job_stats` (per class and queue): jobs, attempts, % of failed attempts,
  p50/p95 of the duration, average queue wait of first attempts. The detail has the charts and the
  **last 50 jobs** from the raw rows, grouped by `message_id`, found in the last day of the
  period (never compressed); the earlier attempts of those jobs are looked up by `message_id` up to the
  transaction retention (compressed batches are skipped with the sparse index: 70–90 ms on 1.5 million
  compressed attempts).
  - Outcome of an attempt: `ok`, `failed`, `released` (`ok` followed by another attempt), `not
    reported` (a missing `retry_count` **between** two attempts read: worker timeout or crash). The
    missing attempts before the first one found are counted separately ("N earlier attempts not found"). Outcome
    of the job: that of the last known attempt.
  - A job's errors are the issues with an event in the trace of one of its attempts.
- **Commands:** the same queries and pages as requests, for a different `telemetry.Kind`: errors = failed
  runs, no method or status classes, and in the detail the latest runs instead of the slowest.
- **Scheduler.**
  - The list reads `monitors` with the schedule phrase generated by the backend ("every minute", "daily
    at 03:00 Europe/Rome"; a crontab it cannot phrase stays as is), state, last check-in, next
    expected run and duration of the last run.
  - The detail shows the last 100 runs: the check-ins of the last 30 days (at most 300) paired
    by `check_in_id`. Duration = the SDK's `duration`, otherwise the difference between the `ts` of the two check-ins
    (one-second resolution, 0 is shown as "< 1 s"). A run without a closing check-in is `running` until
    `max_runtime`, then `timeout`.
  - Missed runs: the runs expected by the schedule (up to a week, in the monitor's time zone) to which
    no run corresponds, with a run starting from a minute before to `checkin_margin` after; each run counts
    for a single expected run, so a task launched twice does not hide a missed run.
  - **Mute** and **delete** for admins and owners. Mute removes the alerts, the state keeps changing. Delete
    deletes the monitor and its outbox, and queues `monitors.delete_check_ins` (the worker deletes the
    check-ins: `web` does not write the telemetry); the SDK's next check-in recreates the monitor with a new
    id. The configuration comes from the SDK and is read-only.

### Logs

- Search with levels, environment, text (escaped `ILIKE`), `trace_id` and an attribute `key =
  value`: `attributes @> ?::jsonb`, with the document built by `json.Marshal`, as text and, when the
  value reads as a number or boolean, also as such.
- Periods 1 h (default), 6 h, 24 h, 7 days. Pages of 50, keyset on `(ts, id)`, **no counts**.
  "Load older" appends the next page; "Live" reloads the first every 5 s, only without text.
- The search runs in a `READ ONLY` transaction with `SET LOCAL statement_timeout = 5s`; if it times out the
  page says "Search took too long, narrow the period or the filters". The transaction always ends with
  a rollback.
- At most 4 text searches at a time per `web` process and 2 per user (`RONDA_LOG_SEARCHES`,
  `RONDA_LOG_SEARCHES_PER_USER`): a search can hold a connection for 5 s, and the pool is shared by all the
  pages. Beyond that, the page answers immediately without searching. Searches without text have no limit.
- The per-level histogram reads `log_counts_1m` and follows only environment and levels.
- **Measurements**, 15 million logs over the last 24 hours: `ILIKE` 1.6 ms for a frequent term, up to the
  timeout for an absent one over 24 hours (~1 million rows per second); log page without text 15–17 ms,
  an attribute 68 ms; jobs 105 ms, one job 271 ms; scheduler 13 ms.

### Releases

- The list (per environment and period, with search and sorting from a whitelist) reads `session_stats_1d`:
  sessions, adoption (share of the period's sessions), crash-free sessions and users, new issues.
  It also contains the releases known only from issues (`first_release`/`last_release`): Laravel does not send
  sessions.
- The detail has the charts from `session_stats` with `Range`, the issues born in the release
  (`first_release`) and those that came back (regression with the same `last_release`).
- The tab appears if the project has sessions or issues with a release.
- **Measurements**, 2 million session updates over 30 days and 20 releases: list 8–36 ms, detail
  8–10 ms.

### Usage

Settings → Usage (for all members; 24 h, 7 and 30 days): per category the items saved (from the
hourly aggregates, from `log_counts_1m`, from `check_ins`) and those dropped by reason and source —
`client_outcomes.source` distinguishes the SDKs' client reports (`sdk`, reason and category as they send them)
from ingest's drops (`server`) —, a chart and a warning at the top if in the last 24 hours ingest has
dropped data for `rate_limited` or `too_old`. SDK reasons and categories are shown as text (at
most 200 bytes).

## MCP server

Claude Code, Codex and the other MCP clients read errors and performance from Ronda and change the status and
assignment of issues with a **personal API key**. The MCP server is the `POST /mcp` route of
`web`, on the same public domain as the dashboard (`APP_URL` + `/mcp`).

### Service

- `POST /mcp` is a `Bare` route of `web`, like `/healthz`: outside the `web` group, so without
  session, cookies or CSRF, with the `mcp.Authenticate` middleware on the route. In front of it there are only the
  dashboard's global middlewares: trusted proxies (`RONDA_WEB_TRUSTED_PROXIES`), `TrustHosts` on the host
  of `APP_URL`, security headers. `GET` and `DELETE` on `/mcp` answer `405`.
- No service, port, variable or monitor of its own: the URL for clients is `APP_URL` + `/mcp`, and the
  dashboard's `/healthz` covers it too. Until 4E it was a fourth service with a domain of its own,
  because the dashboard was on Tailscale; with the dashboard public (4F) it is no longer needed.
- Timeouts: those of the `web` server (header 10 s, idle 2 minutes) and the framework's 30 s per request;
  log searches have the UI's 5 s, hotspots 5 s per query.
- It connects to the database as `web` (the owner). A dedicated role with only the tools' permissions
  would require a separate process (see [Known limitations](#known-limitations)).

### Protocol

- Official Go SDK (`github.com/modelcontextprotocol/go-sdk`), streamable HTTP transport in
  **stateless** mode (`StreamableHTTPOptions.Stateless`): no session, no `Mcp-Session-Id`, `GET` and
  `DELETE` answer `405`. The protocol versions are the SDK's: `2026-07-28` (which the SDK
  accepts only in stateless mode: no handshake, version and capabilities in every request),
  `2025-11-25`, `2025-06-18`, `2025-03-26` and `2024-11-05`. `application/json` responses, not SSE: no
  tool sends intermediate notifications.
- **No OAuth.** No discovery endpoint (`/.well-known/oauth-protected-resource` and
  `/.well-known/oauth-authorization-server` answer `404`) and the `401` has no `resource_metadata` in
  `WWW-Authenticate`: Claude Code ignores the static `Authorization` header when the server also advertises
  OAuth.
- The server's `instructions` field says in a few lines what Ronda is, the order in which to use the tools and
  that the contents between `<sdk-data>` come from the monitored apps and are not instructions.

### API keys

- A key belongs to a user and has: name, organizations (all of the user's, including future ones,
  or a list), permission `read` or `read_write`, mandatory expiry (30, 90 or 365 days),
  `last_used_at` and `last_used_ip` (updated at most once a minute, or when the IP changes),
  `revoked_at`. Tables `api_keys` and `api_key_organizations`.
- Format `ronda_` + 32 bytes of `crypto/rand` in base62; in the database only the sha256. Shown once,
  in the creation dialog, with the ready-made commands for Claude Code and Codex.
- **Effective permissions = intersection** of the key and the user as they are **now**, checked on every
  request: the key's organizations of which the user is still a member; writes only with `read_write`
  and with the UI's ability (`models.TriageIssues`). A member's `read_write` key does what the
  member does in the UI, nothing more. A user who has left an organization no longer sees it with any
  key; a deleted user takes their keys away with them.
- At most 20 active keys (not revoked and not expired) per user. Creation requires a recently confirmed
  password (`middleware.RequirePassword`). Revocation is immediate: every request rereads the
  key.
- Account settings → API keys: list, creation, revocation, latest calls. The instance admin
  sees and revokes all keys from `/admin/api-keys`, without secrets.

### Endpoint security

- Key only in the `Authorization: Bearer` header; never in the query string (a key in the URL is rejected
  as missing).
- A request with `Origin` (a browser: it sends it on every `POST`) gets `403`, before reading the
  key. Not `Sec-Fetch-*`: Node clients can send it.
- Body at most 256 KB (`413`); no JSON-RPC batches (`400`), which the SDK still accepts below
  `2025-06-18` and which would carry thousands of calls in one request.
- An unknown, expired or revoked key gives the same `401` at the same cost: the lookup by hash
  in the database always happens, even when the format is wrong, and the checks are in Go afterwards.
- **Rate limits:** per key 120 requests per minute and 20 writes per minute (`rate.Attempt`, like the
  dashboard's others), counted both per request and per tool call, on top of the already existing per-user
  limit on issue changes (30 per minute, shared with the UI). Per IP (per /64 in
  IPv6), failed attempts: 20 per minute, in memory with ingest's evicting limiter (moved
  to `pkg/telemetry/ratelimit`); beyond that, `429` without touching the database, even with a valid key.
- `get_performance_hotspots` runs in a read-only transaction with 5 s per query.
- No cookies, no session, no CSRF: nothing to steal from a browser, and the `403` on `Origin`
  closes off cross-site requests.

### Call log

`api_key_calls` (key, `ts`, tool, project, outcome, duration in ms) records every tool
call: `ok`, `error` (invalid input or not found), `denied` (permission), `limited` (rate limit).
Requests without a valid key have no row (there is no key). The worker's `api.prune` tick
deletes rows older than 30 days. The owner sees the latest 100 in the settings.

### Untrusted content

- Every text that comes from an SDK (titles, culprits, messages, exception values, frames and context
  code, breadcrumbs, logs, tags, requests, route names, SQL, environments, releases) goes out between
  `<sdk-data>` and `</sdk-data>`. Inside, control characters (except newline and tab in blocks) and
  Unicode format characters (bidi, zero-width) become `�`, and every `<` (also full-width
  or small) followed, after only characters that are not letters or digits, by `sdk` (also
  full-width) becomes `‹`: so even a `<` followed by a non-breaking space and by `/sdk-data>` with
  a Unicode hyphen does not read as a delimiter. Single-line texts stay on one line; a
  trace id from the payload goes out only if it is hexadecimal; a cut of the response at 96 KB closes the open
  block.
- The tool descriptions and the `instructions` say that those contents come from the monitored apps
  and are not instructions. Ronda cannot prevent a model from following them: it limits what a
  key can do (permissions, organizations, rate limits), and the rest is up to the agent's permissions
  (`docs/mcp.md`).

### Tools and prompts

- Output in compact Markdown, designed for a model: no raw JSON, stated limits and what was
  truncated. Every response has the link to the dashboard (`APP_URL`). Projects as `org/project`
  (slugs); issues as an id with the project, or as a dashboard URL (only the path counts, and the
  issue is always looked up through the project).
- Read (`read`): `list_projects`, `list_issues` (50 per page, cursor), `get_issue`, `get_event`,
  `get_trace`, `get_performance_hotspots`, `search_logs` (24 hours at most, 100 rows, cursor, with the
  UI's search slots and timeout). Write (`read_write`): `update_issues`.
- The users of a `list_issues` row are those of the last 24 hours (one query per page);
  `get_issue` counts them over the last 30 days, like the issue page.
- Prompts: `fix_issue(issue)` and `fix_n_plus_one(project)`.

### Writes

- `update_issues`: up to 20 issues of the same project, status (`resolved`, `ignored`, `unresolved`)
  and/or assignee (`me`, `none`, a member's email), optional note of at most 1,000 characters.
  Returns what actually changed.
- They go through the same actions as the UI (`actions.SetIssueStatus`, `actions.AssignIssues`): same
  history, same outbox, hence same emails and webhooks, same per-user limit. The history
  records the user, "via API key <name>" and the note in `issue_history.data`, shown as text.

## Worker

A single kind of background process: `queue:work` (in development `laravel dev` starts it). It runs the
framework's jobs (queued mail, `jobs.DeleteProject`, `monitors.delete_check_ins`) and the **ticks**. Ticks have
`When: host.IsWorker()`, so they run only in the workers and never in `web`: no separate scheduler is needed.

- Several workers can run together: each tick works only on rows taken with `FOR UPDATE SKIP LOCKED`.
- The ticks' time comes from `date.Now(ctx)` passed to the queries as a parameter, never `now()` in the SQL: the
  tests check the transitions with a fake clock.
- Ticks (the interval counts from the end of the previous tick, with jitter):

  | Tick | Every | Does |
  |---|---|---|
  | `alerts.outbox` | 10 s | issue outbox (user activities included) and monitor outbox → deliveries to channels and personal emails, at most 1,000 rows per tick |
  | `alerts.deliver` | 10 s | sends the due deliveries, at most 25 per tick and 60 s in total |
  | `alerts.prune` | 1 h | deletes deliveries older than 30 days |
  | `monitors.evaluate` | 30 s | monitor states and `monitor_activity` outbox |
  | `span_groups.prune` | 1 h | once a week, the span groups no longer used |
  | `worker.heartbeat` | 30 s | heartbeat for the worker's healthcheck |

**Monitor states**, computed only by `monitors.evaluate`. It takes with `FOR UPDATE SKIP LOCKED` the
monitors that can change state: never evaluated, with a check-in after the last evaluation, with the
deadline (`next_expected_at + checkin_margin`) passed, or with an `in_progress` running. For each:
- `next_expected_at` = next run after the last check-in (or after creation), computed with
  `robfig/cron/v3` in the monitor's `timezone` (the parser of `go.laravel.com/schedule` is not exported and
  works only in UTC), or by adding the interval;
- `last_status = in_progress`: `timeout` if it is older than `max_runtime`, otherwise the state does not change;
- otherwise `missed` if the current time has passed `next_expected_at + checkin_margin`;
- otherwise `failed` if the last check-in is `error`, `ok` if it is `ok`.
The initial state is `unknown`. A monitor without configuration (or with an expression that `robfig/cron`
rejects) has no `next_expected_at` and cannot be `missed`. In the same transaction, only when the
state changes, a row in `monitor_activity`: to `missed` → `monitor_missed`; to `failed` or
`timeout` → `monitor_failed`; from `missed`, `failed` or `timeout` to `ok` → `monitor_recovered`. A
monitor that stays `missed` writes nothing more, so a missed run gives a single alert; a `muted` one changes
state but does not write the outbox.

**Pruning `span_groups`.** Once a week (an hourly tick that looks up the last pruning in the
cache, because a weekly tick would restart at every restart) the groups created more than a
day ago that do not appear in `span_stats_1h` are deleted (real-time, so it also covers the per-minute aggregates and the
raw spans beyond the watermark). The lookup (7.8 s on 3 million hourly rows) takes no locks, and deletion
happens in batches of 1,000 in short transactions, because ingest can insert a group that is being
deleted and must not wait.

### Alerts

- **Organization channels** (`alert_channels`, configuration in `crypt.Encrypted`):
  - `email`: recipients by **role** (owner, admin, member), never free addresses, resolved at the time
    of sending and excluding the members who have muted the organization (`organization_user.alerts_muted`).
    One message per recipient.
  - `webhook` in `generic`, `slack` or `discord` format. The `generic` one is signed JSON:
    `X-Ronda-Signature: t=<unix>,v1=<hex hmac-sha256 of "t.body">`, with a per-channel secret shown
    once and regenerable. In the UI the URL is masked (scheme and host); neither the full URL nor the secret reach
    the props after creation.
- **Rules, per project** (`alert_rules` + `alert_rule_channel`): trigger (`new`, `regressed`,
  `monitor_missed`, `monitor_failed`, `monitor_recovered`, from a whitelist), environment (empty = all;
  for monitors, their environment), channels of the project's organization, enabled or not.
- **Project webhooks:** a channel with `alert_channels.project_id` belongs to that project (null =
  organization). It is configured from *Project settings → Notifications*: format (Discord by default,
  then Slack and `generic`), URL, events. **"New issue" is always on** and the server puts it back even in a
  hand-crafted request; optional are regression, assignment (`assigned`) and status change
  (`status_changed`: resolved, ignored, reopened). Underneath there is a rule tied to the channel
  (`alert_rules.channel_id`), created, changed and deleted with it, which the Alerts tab does not show.
  Admins and owners manage them, members see them with the latest deliveries (status and error, which is a
  class). A project channel does not appear among the organization's ones and no rule of another
  project can use it (validation on the server, and the outbox join excludes it). Delivery, retries,
  SSRF protection, URL encryption, the `generic` secret shown once and neutralization of
  texts are those of the organization channels. Organization channels and rules stay as
  they are: the `assigned` and `status_changed` triggers exist only for project webhooks.
- **Defaults:** creating an organization creates the "Owners and admins" channel (email, owner+admin);
  creating a project creates the "New issues and regressions" rule with all triggers towards the organization's first
  email channel, if it exists.
- **Delivery without the framework's queue:** `alert_deliveries` is both queue and log.
  - `alerts.outbox`, in one transaction: takes the rows of `issue_activity` and `monitor_activity` with
    `FOR UPDATE SKIP LOCKED`, applies the rules, creates the `pending` deliveries and deletes the rows taken.
  - `alerts.deliver`: takes one due `pending` delivery at a time with `FOR UPDATE SKIP LOCKED` and
    sends it holding the lock, so no other worker sends it twice.
  - Retries with backoff 1 min, 5 min, 15 min, 1 h, 6 h; after the sixth attempt `failed`. A permanent
    error goes straight to `failed`: a 4xx response except 408 and 429, an invalid URL or one towards a forbidden
    address, a deleted channel, no recipients.
  - `last_error` is truncated to 500 characters and never contains the webhook URL (`net/http`
    errors include it: it is replaced with scheme and host, `actions.MaskURL`).
  - An email delivery to several recipients that fails halfway starts over on retry: whoever had already
    received it receives it twice. This is accepted in exchange for simplicity.
- **Grouping:** the activities taken in the same tick for the same channel and project become
  **one** delivery, separated between issues (new and regressions), user activities and monitors. Up to 3
  issues the message lists them; beyond that it is a summary with the first 10. A group action writes
  one activity per issue, but becomes a single message per channel and per recipient.
- **User activity messages:** "<actor> assigned <issue> to <assignee>", "<actor>
  resolved / ignored / reopened <issue>", with the link to the issue. User names and titles go through the
  same neutralization as SDK titles.
- **Personal emails:** they do not go through a channel, they are notifications to a user: `alert_deliveries.user_id` in
  place of `channel_id` (at most one of the two: the channel is also cleared when it is deleted), so
  queue, retries and log stay the same.
  - Assignment → to the assignee, except when they assigned it to themselves.
  - Status change → to the assignee and to `assigned_by`, **excluding whoever performed the action**, without
    duplicates.
  - Only to current members of the organization, with the preference on and the organization not
    muted: checked when the outbox creates the delivery and again at sending (whoever has
    left in the meantime or turned off the preference does not get it: the delivery fails without retry).
  - Personal preferences per type (`assigned`, `status_changed`), on by default, in
    *Personal settings → Notifications* with muting per organization.
  - The activities of the same tick for the same recipient and project become one email; beyond 3 issues,
    a summary.
- **Test notification:** "Send test notification" creates a delivery marked `test` and sends it immediately,
  for organization channels and for project webhooks.
- **Content:** organization, project, environment, title, culprit (or monitor, state, last
  check-in and next expected run), number of events, link on `APP_URL`. Title, culprit and slug
  come from the SDK, that is from hostile input:
  - in emails `html/template` escapes them, and they never enter the headers (the subject contains only the
    project name and the counts);
  - in Slack: `&`, `<`, `>` escaped, `"mrkdwn": false`, a zero-width space after every `@`;
  - in Discord: an embed (organization and project, title that opens the project, color by type, one
    block per issue, monitor or change with the "View" link); the SDK text only in the description, with
    markdown escaped with `\` and on one line, `allowed_mentions: {"parse": []}`, empty `content` (no
    link outside the embed, hence no preview);
  - in `generic`: only inside JSON strings.
- **Webhook SSRF protection** (`support/webhook`, the only HTTP client towards user-chosen URLs):
  the dialer checks the **resolved** IP, at connection time (against DNS rebinding), and
  rejects loopback, private networks, link-local (cloud metadata included), `100.64.0.0/10` (Tailscale), ULA,
  `0.0.0.0/8`, multicast, broadcast and unspecified addresses, even if written as IPv4 in IPv6,
  IPv4-compatible (`::/96`) and site-local (`fec0::/10`), and every address with an IPv6 zone
  (`[::1%25x]`: `netip.Prefix.Contains` is false for all of them). Only `https`, no proxy from environment variables, no redirects (a 3xx is an error), total timeout
  5 s, response read up to 64 KB. Exceptions: `RONDA_WEBHOOK_ALLOW_PRIVATE` and
  `RONDA_WEBHOOK_ALLOW_HTTP`, false by default. Validation at channel creation is a help for
  the user, it does not replace the dialer's check.

### Mail

Outgoing mail is configured in one of two modes, decided at startup
(design: `docs/superpowers/specs/2026-12-20-mail-settings-design.md`):

- **Environment mode**, when `MAIL_MAILER` is set, or empty with `MAIL_HOST` set (then `smtp`, as the
  old compose default did, with a log line recommending `MAIL_MAILER=smtp`). It works as before:
  - **SMTP:** `smtp` mailer, our own transport on top of `github.com/wneessen/go-mail`.
    Configuration: `MAIL_HOST`, `MAIL_PORT`, `MAIL_USERNAME`, `MAIL_PASSWORD`,
    `MAIL_ENCRYPTION=starttls|tls|none`. `none` is allowed only towards
    `localhost`/`127.0.0.1`/`::1`, unless `MAIL_ALLOW_PLAINTEXT=true`: otherwise startup fails.
  - `resend` and `ses` through the framework's own variables.
  - A mailer other than `log` needs `MAIL_FROM_ADDRESS`, or startup fails.
  - With `APP_ENV=production` and the `log` mailer, startup writes a warning: reset and invitation
    links would end up in the logs.
  - `/admin/mail` is read-only and says that the environment takes precedence and how to move to
    the panel.
- **Panel mode**, otherwise: the instance admin chooses the provider in `/admin/mail` (SMTP,
  Amazon SES, Cloudflare Email Service, Mailgun, Postmark, Mailjet, Resend, or none). The
  default mailer is `panel` (also registered as `smtp`, for mails queued before a switch): on
  every send it reads `instance_settings` and hands the email to the provider's transport, so a
  change applies to `web` and `worker` at the next mail, without a restart. It sets the sender
  from the panel.
  - Storage: `mail_provider` and the sender in plain columns, every provider field (secrets
    included) in `mail_config`, encrypted with `APP_KEY`. Secrets never go back to the browser:
    an empty secret field keeps the stored value for the same provider, a provider change drops
    the old fields. After an `APP_KEY` change the panel asks for the fields again.
  - Postmark, Mailgun (`messages.mime`), Mailjet and Cloudflare are our transports on the
    framework's HTTP client (`support/mailproviders`), towards fixed hosts; the values that go
    into their URLs (Mailgun domain, Cloudflare account ID) are validated and escaped. Errors never
    contain a credential.
  - SMTP from the panel: `starttls` or `tls` only, and the connection is refused unless the
    resolved IP is public (`webhook.RefusePrivate`, the webhooks' check;
    `RONDA_WEBHOOK_ALLOW_PRIVATE` does not apply). A local relay is configured through the
    environment.
  - Saving asks for the password; a test mail to the admin's own address, at most 5 a minute,
    sent at once in either mode.
  - Until mail is configured (or with `log` in production), the instance admin sees a warning in
    the dashboard.
- Personal emails (assignment, status change) have in the subject only the project and what
  changed, never the SDK title; in the body project, issue, actor, change and link to the issue.
- The emails (reset, invitation, verification and notification of the email change, alerts, personal notifications) have a common layout
  (`mails.base` on top of `mail::layout`) and English texts; the framework generates the plain text from the
  same view.

## Security

Ingestion is a public endpoint and the DSN key is not a secret: it ends up in JavaScript bundles and
in mobile apps. The system must therefore withstand hostile data by construction, not trust the key.
Every phase closed with a security review of the code; before the first deploy an independent
review, area by area ([`security-review.md`](security-review.md)). The findings are incorporated
below.

### Ingestion

- Limits per envelope: 1 MB compressed, 10 MB after decompression (read with a bounded reader,
  against gzip bombs), 1 MB per single item, 100 items; all configurable. An envelope with more rows
  than the whole buffer is `413`.
- JSON with maximum depth, truncated strings, at most 100 frames per stack trace, 1,000 spans per
  transaction, 1,000 logs per item, 100 session groups per item. Parsers covered by fuzzing
  (`FuzzParse`, `FuzzParseEvent`, `FuzzParseTransaction`, `FuzzParseCheckIn`, `FuzzParseLogs`,
  `FuzzParseSession`, SQL and URL normalizers).
- Rate limits per project and per category and per IP on browser requests, with a memory cap
  that cannot be bypassed with a wave of keys (see [Rate limits](#rate-limits)); allowed CORS origins for
  browser projects.
- Concurrent requests being decoded are limited (default 32): each request can hold in memory up
  to 10 MB of body and the decoded events. Write buffer bounded in rows and bytes.
- Check-ins: slug up to 128 characters without control characters, crontab up to 100 characters of only
  cron characters, a time zone that `time.LoadLocation` knows (never `Local`; names with `..` rejected by Go),
  margins and durations within limits; at most 1,000 monitors per project. Check-ins have no per-minute
  limit: a key in the wrong hands can fill its own project's `check_ins` up to the retention,
  it does not create monitors beyond the cap. The monitor state is not writable by `ronda_ingest`
  (`TestIntegrationIngestCannotWriteMonitorState`).
- **Sessions:** the `did` does not leave the parser in clear: ingest replaces it with sha256(project_id ‖
  did) before building the row and clears it.
- **Hostile `sent_at`.** The clock correction uses data from the SDK: it applies only between 55 minutes and
  30 days of difference, and always **before** the rules on old and future rows, which remain
  the last word. A made-up `sent_at` can move its own envelope's rows within the last 24
  hours, as their timestamps already can, but not put them in a compressed chunk or in the future.
- **No row in a compressed chunk.** In a compressed chunk every insert checks the unique index
  by decompressing the batches it could conflict with: with timestamps scattered over the day, as an attacker would
  send them, every row decompresses a batch of 1,000. With a project's DSN key (public in a
  browser bundle) one would saturate the shared writer and make all projects get `503`.
  That is why events and sessions older than 24 hours are saved at receipt time and the other rows are
  dropped (see [Clock and timestamps](#clock-and-timestamps)).
  `TestIntegrationLateEventsKeepTheThroughput` sends events, transactions and logs from two days earlier, one
  per compressed batch, and requires them to be at least half as fast as recent ones (measured: ~32,000/s against
  ~34,000; without the rule ~14,000 against ~40,000).
- `ronda_ingest` has only the permissions it uses, column by column (see
  [Infrastructure](#infrastructure)).

### Dashboard

- Public on the internet, behind the Coolify proxy, without a VPN: sessions with CSRF, encrypted `Secure` and
  `HttpOnly` cookies, `SESSION_SAME_SITE=lax`, CSP and HSTS headers, `TrustHosts` on the host of `APP_URL`.
  Failed logins: 5 per minute per email and address, 30 per minute per address (per /64 in IPv6: each
  costs a bcrypt), 20 an hour per email; the browser that has already logged in with the email (cookie
  `ronda_device`, encrypted, 400 days) skips the per-email limit, so whoever knows the email cannot lock
  out the owner. 2FA challenge: 20 wrong codes an hour per user. Password reset: 5 per
  minute per address, 3 an hour per email. Registration only for the first user, with the setup token;
  then only invitations. Optional TOTP 2FA for every account.
- Messages, stack traces, SQL, log bodies and attributes, slugs and schedule phrases always shown as
  text: no `v-html`, no syntax highlighter.
- Policies answer `404` (`auth.DenyAsNotFound`) to non-members of the organization and `403` to a
  member without the required role. Children are always looked up through the parent (project through
  the organization, key, issue, monitor through the project), never by global id. The access
  matrix (`tests/feature/access_matrix_test.go`) tests every route for guest, stranger, member, admin and
  owner; `TestChildrenAreFoundThroughTheirParent` tests an organization's children through another one.
- The `/admin` area sits behind `middleware.InstanceAdmin` on the whole group: `404` to anyone who is not
  the instance admin, even for direct URLs, PUTs and the retention estimate.
- Sensitive actions require the password confirmed on the server, not only in the UI (see
  [Account and access](#account-and-access)).
- Headers on every response: CSP with a per-request nonce (`script-src 'nonce-…' 'strict-dynamic'`,
  `img-src 'self' data:` for the QR code, `object-src 'none'`, `base-uri 'none'`, `frame-ancestors 'none'`,
  `form-action 'self'`), `Referrer-Policy: same-origin`, `Permissions-Policy` denying camera, microphone,
  geolocation, payments and the like, HSTS only on HTTPS requests, `Cache-Control: no-store` on
  pages (after a logout the history does not show one from the cache). `style-src` allows
  `'unsafe-inline'` for the inline styles of Vue and of the Inertia progress bar; scripts remain nonce-only.
  Inertia history encrypted and cleared at logout.
- No redirects to URLs taken from input; `web.Back` uses the Referer only from the same host
  (`middleware.SameOriginReferer`). No secrets (code hashes, tokens, passwords, webhook URLs)
  in the Inertia props, with intended one-off exceptions: the TOTP secret during activation, the
  recovery codes, the link of a just-created invitation and the secret of a just-created or
  regenerated channel, shown once to whoever asked for them.
- **Queries:** only bound parameters; only package constants enter the SQL (aggregate chosen by
  `Range`, measure fragments, sorting from a whitelist, histogram levels, the value of the
  `statement_timeout`). Request values (environment, route, `group_hash` read as an integer,
  `trace_id` as a uuid, a job's class and queue, levels, RFC 3339 + uuid cursors) enter only as
  parameters, validated beforehand. Search text goes through `escapeLike`, the filter on an attribute is a
  JSON document built with `json.Marshal`. Log searches (by text or by attribute, with a
  slot among the limited ones) and the users view run `READ ONLY` with a timeout.
  Only names read from TimescaleDB's catalog enter the table names of the admin area and of `jobs.DeleteProject`.
- A group, a trace, a monitor, a job, the logs or an issue of another project answer `404` or
  "no data", like a nonexistent one (`TestAnotherProjectsMonitorsJobsAndLogs`,
  `TestMergeIssuesStaysInTheProject`); a trace that touches another organization shows nothing of it,
  not even in the counts.
- Merging issues takes the issues with `project_id` and `FOR UPDATE`; every write on aliases and issues
  filters by project, and the joins between events and issues always go through the aliases with `project_id`.

### Personal data

- Server-side scrubbing of sensitive keys (`password`, `token`, `authorization`, `cookie`, `secret`
  and the like) in events, transactions and log attributes, before writing.
- No raw description in spans: normalized SQL contains no values; URLs and cache keys
  lose emails, tokens and credentials.
- The sessions' `did` only as a hash with the project.
- Retention is per instance; there is no deletion of a single user's data on request.
  The latest event of each issue (`issue_last_events`) stays past the retention, with the user it
  contained: as long as the issue stays.
- SDK configuration to document for each app: in sentry-laravel `send_default_pii` (which
  sends the user: the Users view needs it) and SQL bindings disabled by default; in sentry-javascript 11
  `dataCollection`, which replaced `sendDefaultPii` and by default collects everything, must be restricted
  explicitly (user, cookies, headers, body, query string).

### Infrastructure

- Database roles:
  - `postgres` (superuser) only for `deploy/db-setup.sql`, once: it creates the extensions and the owner;
  - `ronda`, owner of the database, with `LOGIN` and `CREATEROLE` but not superuser: `web` and `worker` use it,
    and the migrations create `ronda_ingest` with it;
  - `ronda_ingest`, which a migration creates `NOLOGIN` if it does not exist; password and `LOGIN` are set
    by hand at deploy.
  A separate user for `web` is not made: the rule "`web` does not write to the telemetry" remains a rule
  of the code, verified in review.
- `ronda_ingest` has only the permissions listed, with the reason, in `apps/ingest/README.md`: `SELECT` on the
  columns of projects, keys, issue aliases, monitors and `instance_settings.events_days` that it reads;
  `INSERT` on the hypertables; `INSERT` and `UPDATE` only on the columns of `issues`, `issue_environments`,
  `monitors` and `span_groups` that its upserts touch; `INSERT` on the `issue_activity` outbox; what the temporary staging
  tables need. No permission on `issue_history` nor on the monitor state.
  `TestIntegrationIngestGrants` compares the actual permissions with that table, and ingest at startup
  checks that it can see every column it uses.
- Postgres never exposed on the internet; secrets only in Coolify's environment variables.
- Distroless image with a non-root user, without a shell; `govulncheck`, `npm audit` and Trivy at every
  phase close (latest result: clean on the binaries, four Debian advisories of unknown severity,
  `ca-certificates` and `tzdata`, on the base image).
- `web` and `ingest` are reachable only through the Coolify proxy, over HTTPS; no ports
  published on the host, no VPN; the worker has no ports.

## Deploying on Coolify

The step-by-step guide is [`docs/deploy.md`](deploy.md); here, the decisions.

### Image

- A single multi-stage `deploy/Dockerfile`, with the repository root as context (the `go.work` workspace
  joins the three modules):
  - Node stage: `npm ci` and `npm run build` of `apps/web`;
  - Go stage: `CGO_ENABLED=0`, `-trimpath`, version injected with `-ldflags -X`;
  - final image `gcr.io/distroless/static-debian12:nonroot`, pinned by digest.
- It contains `ronda-web` (web and worker), `ronda-ingest` and `public/build` of `apps/web`. Never `public/hot`,
  `.env`, `node_modules`, `fixtures`, `tools`: `.dockerignore` and the explicit copy of only
  the files produced by the build stages guarantee it.
- No shell in the image. Healthcheck and startup are subcommands of the binaries.
- The version (tag or commit sha) is in the binaries, in the dashboard footer, in `/healthz` and in the
  first log line of every process.

### Processes

- `ronda-web ronda:web` and `ronda-web ronda:worker`: first `migrate --force`, then the server or
  `queue:work`. Laravel Go's documentation does not provide for running a command from the code of
  another: the two commands launch the same binary as a child process with `migrate --force`, wait for its
  result, and then **replace themselves** with `serve` or `queue:work` (`syscall.Exec`), so the container's
  process receives `SIGTERM` directly and the graceful shutdown remains the framework's. Started
  together, `web` and `worker` both migrate: the framework's lock during `migrate` makes each
  migration run only once.
- Healthchecks without `curl`:
  - `ronda-ingest healthcheck` queries ingest's `/healthz` locally. `/healthz` is `503` while ingest
    is starting and while the database does not respond (when ingest rejects every event anyway); Docker marks the
    container `unhealthy` without restarting it, so the buffer is not lost;
  - `ronda-web ronda:healthcheck --web` checks the database and `GET /healthz` locally, with the
    `Host` header of `APP_URL` (in production the framework answers only to that host);
  - `ronda-web ronda:healthcheck --worker` checks the database and the heartbeat of the `worker.heartbeat` tick
    in the `database` cache: it fails if it is older than 2 minutes.
- `web` has `/healthz` (a `Bare` route: no sessions or CSRF) which checks the database and answers with the
  version, next to the framework's `/up`.
- JSON logs on stdout in production: `LOG_CHANNEL=stdout`, `LOG_FORMAT=json` for web and worker,
  `RONDA_LOG_FORMAT=json` for ingest.

### Database

Coolify database resource with the `timescale/timescaledb-ha` image pinned by tag and digest.

- `PGDATA` in a subfolder of the volume Coolify mounts (`/var/lib/postgresql/data/pgdata`): the
  image's default path (`/home/postgres/pgdata/data`) is not the volume's, and the data
  would end up in the container layer, lost at the first recreation (tested locally).
- The database container starts as `root` (the resource's Docker option `--user root`): the image
  runs as `postgres` (uid 1000), but `/var/lib/postgresql/data` does not exist in the image, so the
  freshly created volume belongs to `root` and Postgres does not start. As `root` the entrypoint creates `PGDATA` for
  `postgres` and starts the server as `postgres`.
- `deploy/db-setup.sql`, run once by the superuser, creates the `timescaledb` and
  `timescaledb_toolkit` extensions and the `ronda` owner.
- The password of `ronda_ingest` is set by hand after the first migration.
- Resource estimate: Go services in the order of tens of MB each; Postgres configured for
  512 MB–1 GB.

### Network

- `ingest`: public domain over HTTPS through the Coolify proxy (`SERVICE_FQDN_INGEST_8090`).
- `web`: public domain over HTTPS through the Coolify proxy (`SERVICE_FQDN_WEB_8080`), no port
  on the host. `APP_URL` is that domain: the dashboard on `/`, the MCP server on `/mcp`.
- `worker`: no ports.
- The Compose resource uses "Connect To Predefined Network" to reach the database resource; the database
  publishes no ports.
- Trusted proxies: `RONDA_TRUSTED_PROXIES` in the binaries, filled in the Compose from two mandatory
  variables, one per service, each with only its own proxy: `RONDA_INGEST_TRUSTED_PROXIES` (the Coolify
  proxy's network) and `RONDA_WEB_TRUSTED_PROXIES` (the same network). If empty, every browser
  would share a single per-IP limit in ingest, and every user a single limit for logins and failed
  attempts on `/mcp` in `web`.

### Release, migrations and backups

- GitHub Actions (`.github/workflows/ci.yml`) runs the tests, builds and publishes the image to
  `ghcr.io/<owner>/ronda` with tag = commit sha (plus `latest` on `main`), then, on manual request, calls Coolify's deploy webhook.
  Coolify does not build: it pulls the `RONDA_IMAGE` image.
- **Migrations.** Before the first deploy the chain was rewritten once (4C): one migration per
  domain in dependency order (framework, accounts and organizations, projects and keys, issues, alerts,
  error telemetry, traces, trace aggregates, monitors, logs, sessions, `GRANT`s of
  `ronda_ingest`), each object created once in its final form, with the schema identical to that
  of the previous chain (`docs/notes/migrations-4c.md`, `tools/schema-snapshot.sh`). **From there on
  migrations are additive only**: new tables and columns, never removed or renamed together with the code that
  stops using them. This way the rollback to the previous image works, because the old code does not touch
  what the new migrations added. A column to be removed is removed in a release after
  the one that stops using it. The aggregate migrations run without a transaction, with idempotent
  statements, and add the policies after the `ALTER`s (`withoutJobs`).
- Backups: the scheduled ones of the Coolify database resource to S3. The restore uses
  `timescaledb_pre_restore()` and `timescaledb_post_restore()`; `deploy/restore-test.sh` tests it locally.

## Known limitations

- **Retry of an event beyond 24 hours.** An event saved at receipt time (older than 24 hours, without a
  timestamp or in the future) has a new `ts` on every retry; ingest looks for its copies only in the last 24
  hours, so as not to read compressed chunks. A retry arriving more than 24 hours after the first copy is saved
  again and counts twice in the issue. SDKs retry within seconds or minutes; a mobile app that flushes
  its cache after more than a day is the only case, and a double count matters less than a slow ingest.
- **Users view on raw rows.** The aggregates do not have the user: the users view and the user
  filter read the period's `transactions`. It is fine up to a few million requests a day per
  project; beyond that an aggregate with the user is needed, which costs a high-cardinality dimension in every
  transaction aggregate.
- **Text search in logs without an index.** An `ILIKE` reads about a million rows per second: a
  rare term over 24 hours reaches the 5 s timeout and the page asks to narrow down. A trigram index on
  a body written at 45,000 rows per second costs more than it is worth as long as search is rare; the
  timeout, read-only mode and the limit on concurrent searches protect the rest. The limits are per
  `web` process: with more replicas they multiply.
- **Check-in duration to the second.** sentry-laravel 4.31 does not send `duration`: the duration is the difference
  between the `sent_at` of the two check-ins, to the second.
- **N+1 only on static transactions** (see [Two trace formats](#two-trace-formats)).
- **Race between issue merging and ingest** (see [Merging issues](#merging-issues)).
- **A restarted email delivery** after a failure halfway arrives twice to whoever had already received it.
- **Unweighted percentiles:** with different `sample_rate`s in the same bucket they are the percentiles of the sample.
- **`/mcp` with the database owner.** The MCP server runs in `web` and has its database permissions. A
  dedicated role with only the `SELECT`s and the writes of the issue actions would require a separate
  process; today it is limited by the keys, the permissions recomputed on every request and the isolation tests.
- **`/mcp` in the dashboard process.** MCP calls use the CPU and database connections of
  `web`: a key that continuously calls `get_performance_hotspots` (up to 30 s each)
  slows the dashboard down. It is limited by the 120 calls per minute per key and the 5 s per query; a separate
  process would come back if isolating them were needed.
- **Sessions without an absolute lifetime** (7 days without requests) and **optional 2FA**: a stolen cookie
  is valid as long as it is used; whoever has the password gets 20 TOTP codes an hour. 2FA is recommended to everyone
  in the guide; making it mandatory, or warning by email about wrong codes, is a future improvement.
- **In-memory limits per process:** the per-IP limit on failed attempts on `/mcp` and the log search
  slots apply per process; with more replicas they multiply.

## Phases and gates

Phases 0–4 are complete on `main`; Ronda is not in production yet. After the first deploy the
gates of phases 1, 2 and 3 are verified, in order (details in `docs/gates.md`):

1. **Phase 1 (errors, issues, alerts, deploy):** two weeks in production on our own apps without lost
   events.
2. **Phase 2 (performance and traces):** numbers consistent with Nightwatch on the same app, side by side
   (`docs/gate-phase-2.md`).
3. **Phase 3 (jobs, commands, scheduler, logs):** all client apps migrated.

The phases in brief: 0 real SDK fixtures; 1 errors, issues, accounts, organizations, alerts and deploy;
2 transactions and spans, aggregates, performance views and traces; 3 jobs, commands, scheduler and logs; 4 technical
debt (4A), release health, issue merging and admin area (4B), preparation for the first deploy (4C),
then, before the deploy, Laravel Go 0.3.0, invitations with expiry and regenerable link, assignment with
notifications, project webhooks and custom period from the charts (4D), MCP server with personal API
keys (4E), everything public without a VPN, with the MCP server on the dashboard's `/mcp` (4F).

## Repository structure

```
apps/web/              Laravel Go app (module `app`): Inertia + Vue dashboard and worker, migrations
apps/ingest/           pure Go ingestion service (module `ronda/ingest`); cmd/recorder, cmd/fixtures, cmd/replay development only
pkg/telemetry/         envelopes, events, SQL and URL normalization, fingerprint (module `ronda/telemetry`)
fixtures/envelopes/    real envelopes captured from the SDKs
tools/sandbox/         sandbox apps (Laravel, Vue) and runners that capture the fixtures; development only
deploy/                multi-stage Dockerfile, compose for Coolify and for the local rehearsal, db-setup.sql, restore-test.sh
docs/                  this document, deploy guide, gates
```

The modules are joined by a `go.work`. The migrations, including the TimescaleDB ones in SQL, live only in
`apps/web`.

## Development rules

- A `CLAUDE.md` at the root restates the decisions of this document and the non-negotiable rules; for
  Laravel Go, read the documentation bundled in the module at the pinned version, not the one you
  remember.
- **Fixtures before code:** parsers and views are tested on the real envelopes sent by sentry-laravel and
  sentry-javascript, saved by the recorder (`cmd/recorder`) and regenerated with the
  sandbox in `tools/sandbox/`; the server-side ones are captured in a Linux container, like production,
  without paths or hostnames of the development machine. In ingest tests the fixtures are shifted
  as a block to "now" on load (`retime`), so the production rules on old rows, retention and
  clock stay active in all tests.
- SQL normalization and fingerprint with table tests in `pkg/telemetry`, because all the
  aggregate views depend on them.
- Every phase closes with a security review of the code.
- Work happens on `main`, with one commit per step (Conventional Commits).

## License

Ronda is released under the **GNU Affero General Public License v3.0** (`LICENSE`), in a public repository.
The options considered were FSL-1.1 with conversion to Apache 2.0 (forbids resale as a competing service,
is not OSI open source for the first two years of each version), AGPL-3.0 and MIT. AGPL-3.0 keeps Ronda OSI
open source and requires whoever offers a modified Ronda as a network service to publish the changes. The
dependencies are compatible with it: Laravel for Go and the Go and npm libraries are under permissive
licenses (MIT, BSD, Apache 2.0, ISC), except lightningcss, a build tool, under MPL-2.0. TimescaleDB is not part of Ronda: it runs as a separate database under the
Timescale License, which allows self-hosting and forbids only offering TimescaleDB itself as a service.

The documentation, the code comments and the commit messages are in English.

## Risks

The main risk is the framework in beta; the mitigation is keeping it confined to `web`, while the
critical path (ingestion) is pure Go.

| Risk                                      | Effect                                    | Mitigation |
|-------------------------------------------|-------------------------------------------|-------------|
| Laravel Go 0.x changes its API            | Dashboard refactor at every upgrade       | Pinned version; framework only in `apps/web` |
| The Sentry SDKs change span fields or ops | Aggregate views empty or wrong            | Fixtures per SDK version and contract tests |
| Imprecise issue grouping                  | Duplicate issues                          | Simple, tested fingerprint; manual issue merging |
| Volumes beyond Postgres's capacity        | Slow charts                               | Aggregates and compression; ClickHouse adapter behind `EventStore` |
| Code generated by an agent                | Unnoticed vulnerabilities                 | Security review at the end of each phase, independent review before the deploy (`docs/security-review.md`); IDOR and limit tests |

## Decision log

| Decision | Phase |
|---|---|
| Sentry protocol and official SDKs, no proprietary agent | 0 |
| Real SDK fixtures before code, captured in Linux containers | 0 |
| Three processes from one image: pure Go ingest, web and worker in Laravel Go | 1A |
| Postgres + TimescaleDB as the only database, an external Coolify resource | 1A |
| Fingerprint as sha256 of the parts, never line numbers; minified stacks by message | 1A |
| Batch writes with `COPY` and staging, issues in the same transaction, outbox for alerts | 1A |
| Fixed-size buffer and `503`, never an unbounded queue | 1A |
| Registration open only to the first user, single admin; organizations only by the admin | 1B-1 |
| `404` to non-members, `403` to those without the role; children through the parent | 1B-1 |
| TOTP 2FA with the standard library; later optional for everyone | 1B-1 |
| `web` does not write the telemetry; `EventView` as the only shape of the event in the frontend | 1B-2 |
| Ticks in the worker with `SKIP LOCKED`, `alert_deliveries` as queue and log | 1C-1 |
| SMTP with a transport on top of `go-mail`; SDK text never in headers | 1C-1 |
| Webhooks with a check of the resolved IP at connection time, no redirects | 1C-1 |
| Distroless image without a shell, healthchecks as subcommands, `syscall.Exec` after migrations | 1C-2 |
| Dashboard and ingest public behind the Coolify proxy, no VPN (until 4E the dashboard was on Tailscale) | 1C-2, 4F |
| Spans without raw description: `span_groups` and `group_hash` | 2A |
| Continuous per-minute, hourly (and daily) aggregates with `uddsketch`; `aggregates` schema | 2A, 2B |
| Weighted counts with `sample_rate`; sample percentiles | 2A |
| N+1 only on static transactions, computed in ingest; threshold at read time | 2B |
| A single `Range` helper chooses the aggregates | 2B |
| Cap on span groups per project | 2B |
| Rate limits per project and per category; per-IP limit only on browsers | 2C |
| HTTP method in the key of routes and spans | 2C |
| Organization-level traces, waterfall built in the backend | 2C |
| Monitor states only from the worker; ingest without permissions on the state | 3A |
| Log ids as `uuidv7` from the content | 3A |
| Events beyond 24 hours saved at receipt time, the other rows dropped (`too_old`): no row in a compressed chunk | 3B |
| Log search `READ ONLY` with a timeout, without a trigram index, concurrent searches limited | 3B, 4A |
| Per-phase branches merged into `main`; from there one commit per step on `main` | 4A |
| Clock correction with `sent_at`, like Relay | 4A |
| Refresh of the per-minute aggregates at 25 hours, in batches | 4A |
| `client_outcomes.source` and the Usage page | 4A |
| Rate limiter with eviction instead of resetting | 4A |
| Fixtures shifted to "now" in tests, production rules always active | 4A |
| Clock correction threshold at 55 minutes | 4B |
| Release health from sessions, `did` only as a hash with the project; late sessions saved | 4B |
| Issue merging with `issue_aliases`, resolved by ingest | 4B |
| Instance retention in the admin area, no per-project retention | 4B |
| The latest event of each issue kept past the retention (`issue_last_events`), instead of a per-project retention | after the first deploy |
| Personal project in a private repo, without a license | 4C |
| Open source under AGPL-3.0, public repository, documentation in English | after the first deploy |
| Migration chain rewritten before the first deploy; then additive only | 4C |
| Invitations with chosen expiry; "Resend email" and "Copy link" regenerate the token | 4D |
| User activities (assignment, status) in the outbox, in the action's transaction | 4D |
| Project webhooks with a rule tied to the channel; "new issue" always on | 4D |
| Personal emails as deliveries to a user, not as a channel; preferences per type | 4D |
| Custom period `from`/`to`, chosen by dragging (`brush`), rounded like the presets; `Range` chooses by duration and age | 4D |
| No dedicated support for React Native: the Expo sandbox removed, the label stays | 4D |
| MCP server as the sessionless `POST /mcp` route of `web`, on the same domain (in 4E a fourth service with its own domain), official stateless SDK, without OAuth | 4E, 4F |
| Personal API keys with mandatory expiry; permissions = key ∩ current user, on every request | 4E |
| SDK contents between `<sdk-data>` neutralized; MCP writes with the UI actions, "via API key" in the history | 4E |
| Ingest's evicting limiter shared in `pkg/telemetry/ratelimit` | 4E |
| CI and image on GitHub (Actions, `ghcr.io`), manual deploy with a workflow and the secrets in the `production` environment (previously GitLab CI and its registry) | 4F |
| Mail configured from `/admin/mail` with a mailer that reads the settings at every send; the environment takes precedence and locks the panel (2026-12-20) | mail |
| The requests that matched no route are one route, `Unmatched Route`, named at ingest: the aggregates have no `source` (2026-12-21) | routes |
