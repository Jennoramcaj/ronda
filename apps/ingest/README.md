# ingest

Ronda's ingestion service: it receives the envelopes of the Sentry SDKs and writes events, issues, transactions,
spans and client reports to Postgres. Go with the standard library, `pgx` and the `brotli` and `zstd` decoders. The decisions are
in [`docs/architecture.md`](../../docs/architecture.md) ("Ingestion", "Processing in ingestion").

```sh
# from the repository root
RONDA_DATABASE_URL=postgres://ronda_ingest:<password>@127.0.0.1:5433/ronda go run ./apps/ingest/cmd/ingest

# integration tests (they recreate the ronda_ingest_test db and connect with role=ronda_ingest)
RONDA_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5433/ronda go test ronda/ingest/...

# benchmark: transactions at a steady rate (new event_id, trace_id, span id and timestamp on every send),
# run inside the Docker network so as not to measure the port forwarding; the project must have a
# high transactions_per_minute and ingest a high RONDA_IP_PER_MINUTE
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <key> -rate 800 -spans 30 -duration 120s
# logs: envelopes with an item of 100 logs (body ~200 bytes, 5 attributes); the project must have a
# high logs_per_minute
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <key> -rate 450 -logs 100 -duration 60s
# data to try out the views: a fixture with its spans (-spans -1); durations vary around 200 ms;
# several replays together stay under RONDA_IP_PER_MINUTE (600 by default)
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <key> -rate 1 -spans -1 -duration 10m \
  -fixture fixtures/envelopes/sentry.php.laravel/4.31.0/cache-transaction.envelope
```

## Endpoints

| Endpoint | Use |
|---|---|
| `POST /api/{project_id}/envelope/` | Envelopes from modern SDKs |
| `POST /api/{project_id}/store/` | Single event from old SDKs |
| `OPTIONS /api/{project_id}/{endpoint}/` | CORS preflight: `403` if the origin is not among the project's |
| `GET /healthz` | `200` once schema and keys are loaded, `503` before |
| `GET /metrics` | Counters in Prometheus format: events and trace rows (with check-ins and logs) written, events, rows and batches lost |

Body in plain text or compressed with `gzip`, `deflate`, `br` or `zstd`, with the same limit on the decompressed
size; other encodings → `415`. `503` carries `Retry-After`.

**Rate limit.** Per project and per category: `errors_per_minute` for `event` items,
`transactions_per_minute` for transactions and v2 span segments, `logs_per_minute` for logs (one
token per log, not per item); the other items, check-ins included, have no limit of their own. Items over the limit are dropped (counted in `client_outcomes` with reason
`rate_limited`) and the others go through: the response is `200` with `X-Sentry-Rate-Limits` for the limited
categories only (`retry_after:categoria:project:project_rate_limit`), and `429` with `Retry-After` only if the whole envelope
was limited. The per-IP limit applies only to requests with `Origin` (browsers) and answers `429`
on all categories.

## Configuration

Environment variables, with their defaults: `RONDA_INGEST_ADDR` (`127.0.0.1:8090`), `RONDA_DATABASE_URL`
(required, as `ronda_ingest`), `RONDA_MAX_BODY_BYTES` (1 MB), `RONDA_MAX_DECOMPRESSED_BYTES`
(10 MB), `RONDA_MAX_ITEM_BYTES` (1 MB), `RONDA_MAX_ITEMS` (100), `RONDA_KEY_REFRESH` (`30s`, also for the event retention, read from `instance_settings`),
`RONDA_FLUSH_INTERVAL` (`500ms`), `RONDA_FLUSH_ROWS` (1000),
`RONDA_BUFFER_ROWS` (15000; a single project uses three quarters of it, the last quarter is left to the others), `RONDA_BUFFER_BYTES` (64 MB), `RONDA_WRITE_RETRIES` (3),
`RONDA_SHUTDOWN_TIMEOUT` (`15s`), `RONDA_MAX_CONCURRENT` (32), `RONDA_IP_PER_MINUTE` (600, only for browser
requests, with `Origin`),
`RONDA_RATE_LIMIT_KEYS` (100000), `RONDA_MAX_SPAN_GROUPS` (20000), `RONDA_TRUSTED_PROXIES` (comma-separated CIDRs; `X-Forwarded-For` is
read only from these).

## Known limits

- **Deduplication on `(project_id, event_id, ts)`.** TimescaleDB wants the partitioning column in every
  unique index, so an SDK retry is recognised only if it has the same timestamp. An event without a
  timestamp, older than 24 hours (`store.LateAfter`) or more than 1 minute in the future takes the
  receive time, and for it the copies already saved in the last 24 hours are looked up before the insert: a retry
  arriving more than 24 hours after the first copy is saved a second time, counting twice in the
  issue.
- **Clock correction.** With `sent_at` in the header, a difference from the receive time over 60 s
  (and up to 30 days) shifts all the envelope's timestamps before the other rules, like Sentry's
  Relay (docs/architecture.md, "Processing in ingestion").
- **Source of drops.** In `client_outcomes`, `source` is `sdk` for the SDKs' client reports (reason and
  category as they send them) and `server` for what ingest drops (`rate_limited`, `too_old`,
  `unsupported_item`, `span_group_limit`, `monitor_limit`, `span_limit_or_invalid`,
  `log_limit_or_invalid`): a client report can use the same names, not the source.
- **Old timestamps.** The 24 hours keep every row out of compressed chunks, where an insert
  decompresses a batch to check the unique index (docs/architecture.md, "Security"). The original
  timestamp stays in the payload, and the regression of a resolved issue is decided on it. Outside
  events, rows older than 24 hours are dropped and counted in `client_outcomes` with reason
  `too_old` (`transaction` and `span` for a whole trace, `log_item` log by log, `monitor` for a
  check-in, on its `sent_at`), without consuming the rate limit. A trace more than 1 minute in the future is
  first shifted as a whole to the receive time, and the rule applies afterwards: a shifted trace is not old.
- **Lost batches.** If writing fails after `RONDA_WRITE_RETRIES` attempts, the batch is dropped: the
  SDKs have already received `200`. The loss shows in `/metrics`
  (`ronda_ingest_events_dropped_total`) and in the logs.
- **Transactions and spans** are written in the same batch as events; the buffer counts actual rows (a
  transaction with 50 spans is 51 rows), so `RONDA_BUFFER_ROWS` must hold at least 1001. An envelope with more rows than the whole buffer gets
  `413`, not `503`: it would never fit.
  Deduplication on `(trace_id, segment_id, ts)` for transactions and `(segment_id, span_id, ts)` for spans:
  a resent envelope has the same ids and timestamps, and the spans of a resent v2 one without its
  segment are recognised on their own. A v2 span without `sentry.segment.id` is dropped; dropped v2 spans
  (invalid or beyond 1000) are counted in `client_outcomes` with reason `span_limit_or_invalid`.
- **N+1 and cap on groups.** For each `transaction` item, queries (`db.*`) repeated at least 2 times go
  into `query_repeats`, in the same batch; v2 spans produce none. A project with at least
  `RONDA_MAX_SPAN_GROUPS` groups in `span_groups` (counted at every key reload, so the cap
  is soft by 30 seconds) creates no new ones: its spans of unknown groups go into group 0,
  "(group limit reached)", and are counted in `client_outcomes` with reason `span_group_limit`.
- **Jobs** (3A): `queue.process` transactions carry `message_id`, `retry_count`, `queue` and
  `queue_latency_ms` from the `messaging.*` attributes.
- **Check-ins** (3A): a row in `check_ins` and the monitor created or updated (configuration, last
  check-in), never its state, which the worker computes. `ts` is the envelope's `sent_at` (the item has no
  timestamp): without `sent_at` or in the future, the receive time; older than 24 hours, dropped; deduplication on `(check_in_id, status, ts)`. At
  most 1,000 monitors per project: check-ins of new slugs beyond the cap are counted in
  `client_outcomes` with category `monitor` and reason `monitor_limit`. An invalid check-in (id,
  slug or status missing or unknown) rejects the envelope with `400`, like an event; an invalid
  `monitor_config` is ignored and the check-in is saved.
- **Logs** (3A): rows in `logs`, with a uuidv7 `id` derived from the content, so a resent envelope does not
  duplicate them. At most 1,000 logs per item: those beyond and the invalid ones are counted in
  `client_outcomes` (`log_item`, `log_limit_or_invalid`). Rate limit `logs_per_minute` per project
  (category `log_item`), one token per log.
- **Sessions** (4B): `session` and `sessions` items go into `session_updates`, one row per
  update or per group, with the counts ready for the aggregates; the `did` is saved only as the
  sha256 of project and `did`. Time corrected like an event: older than 24 hours or in the future, it is saved
  at arrival. Rate limit in the `session` category, one token per row, with the value of
  `transactions_per_minute`. An item without a release or with an unknown status, and the groups beyond 100 in
  a `sessions` item, are counted in `client_outcomes` (`session`, `session_invalid`).
- **Unhandled items** (`otel_log`, profile, replay, spans in a format other than v2, unknown
  types): accepted and counted in `client_outcomes` with reason `unsupported_item`, not saved.
- **`/metrics` is public** like the rest of ingest: it exposes only aggregate counters.

## Permissions of the `ronda_ingest` role

`ronda_ingest` is created `NOLOGIN` by an `apps/web` migration; password and `LOGIN` are set by hand at
deploy. On the database it has `CONNECT` and `TEMPORARY` (each batch's staging table is temporary) and
`USAGE` on the `public` schema. On the tables it has exactly these permissions;
`TestIntegrationIngestGrants` compares them with `information_schema`.

Postgres requires `SELECT` even for writing in certain ways: on the columns of the
`ON CONFLICT` key, on those read by `DO UPDATE` and by `WHERE`, and on those returned by `RETURNING`.

| Permission | Reason |
|---|---|
| `SELECT projects.(id, errors_per_minute, transactions_per_minute, allowed_origins)` | Key cache: project, rate limit per category and CORS origins |
| `SELECT projects.logs_per_minute` | Key cache: rate limit of the `log_item` category (3A) |
| `SELECT project_keys.(project_id, public_key, revoked_at)` | Cache of active keys (`revoked_at is null`) |
| `INSERT events` | Writing events from the staging table |
| `SELECT events.(project_id, event_id, ts)` | `ON CONFLICT DO NOTHING` key, `RETURNING` of the rows actually inserted and lookup of the copies of an event saved at receive time |
| `INSERT issues.(project_id, fingerprint, fingerprint_parts, title, culprit, level, platform, first_seen, last_seen, times_seen, first_release, last_release, created_at, updated_at)` | Creating a new issue in the upsert |
| `UPDATE issues.(times_seen, last_seen, last_release, updated_at)` | `DO UPDATE` of the upsert for the inserted events |
| `UPDATE issues.(status, resolved_at, regressed_at)` | Regression: from `resolved` to `unresolved`, clears `resolved_at` and records when |
| `SELECT issues.(project_id, fingerprint)` | `ON CONFLICT` key, `WHERE` of the regression and `RETURNING` for `issue_environments` |
| `SELECT issues.status` | `WHERE status = 'resolved'` of the regression |
| `SELECT issues.resolved_at` | The regression applies only to events with `ts` after `resolved_at` |
| `SELECT issues.(times_seen, last_seen, last_release)` | Read by `DO UPDATE` (sum, `greatest`, `coalesce`) |
| `SELECT issues.id` | `RETURNING id` for the outbox and for `issue_environments` |
| `SELECT issues.created_at` | `RETURNING created_at = now()` recognises new issues (`xmax` would require `SELECT` on the whole table) |
| `USAGE issues_id_seq` | `bigserial` default of a new issue's id |
| `INSERT issue_environments.(issue_id, environment, first_seen, last_seen, times_seen)` | Per-environment counts of the rows actually inserted |
| `UPDATE issue_environments.(first_seen, last_seen, times_seen)` | `DO UPDATE` of the per-environment upsert |
| `SELECT issue_environments.(issue_id, environment)` | `ON CONFLICT` key of the per-environment upsert |
| `SELECT issue_environments.(first_seen, last_seen, times_seen)` | Read by `DO UPDATE` (`least`, `greatest`, sum) |
| `INSERT issue_last_events` | The latest event of each issue, kept past the event retention: written with the issue, in the same transaction |
| `UPDATE issue_last_events.(event_id, ts, received_at, level, platform, environment, release, trace_id, payload)` | `DO UPDATE`: an event at least one hour more recent replaces the kept one |
| `SELECT issue_last_events.(issue_id, ts)` | `ON CONFLICT` key, `WHERE` of the `DO UPDATE` and the issue that already has a kept event |
| `SELECT issue_last_events.project_id` | Kept events per project, counted at every key reload: beyond `MaxKeptEvents` (10,000) a new issue does not get one |
| `SELECT issue_last_events.(event_id, received_at, level, platform, environment, release, trace_id, payload)` | Read by `DO UPDATE` as `excluded.*`: Postgres requires `SELECT` on the columns read from the proposed row too. They are data that ingest itself writes |
| `INSERT issue_activity.(issue_id, kind, environments)` | Outbox of new issues and regressions, with the environments of the events that produced them |
| `USAGE issue_activity_id_seq` | `bigserial` default of the outbox id |
| `INSERT client_outcomes` | Upsert of client report counts (`source` `sdk`) and of ingest's drops (`server`) |
| `SELECT client_outcomes.(bucket, project_id, source, category, reason)` | `ON CONFLICT` key of the upsert |
| `SELECT client_outcomes.quantity` | Read by `DO UPDATE` (`quantity + excluded.quantity`) |
| `UPDATE client_outcomes.quantity` | `DO UPDATE` of the upsert |
| `INSERT transactions` | Writing transactions from the staging table, with `spans_dropped` |
| `SELECT transactions.(project_id, trace_id, segment_id, ts)` | `ON CONFLICT DO NOTHING` key: a resent transaction is not duplicated |
| `INSERT spans` | Writing spans from the staging table |
| `SELECT spans.(project_id, segment_id, span_id, ts)` | `ON CONFLICT DO NOTHING` key: the spans of a resent transaction or v2 item are not duplicated |
| `INSERT span_groups` | A new group with its normalised description and, for a query, the connection (`db.name`) |
| `SELECT span_groups.(project_id, group_hash)` | `ON CONFLICT DO NOTHING` key; number of groups per project at key reload; groups already known in the cap and in the repeats |
| `INSERT query_repeats` | Queries repeated at least 2 times in a static transaction (N+1) |
| `SELECT query_repeats.(project_id, segment_id, group_hash, ts)` | `ON CONFLICT DO NOTHING` key: a resent transaction does not duplicate its repeats |
| `INSERT monitors.(project_id, environment, slug)` | A new monitor at the first check-in of its slug; the rest has the defaults |
| `UPDATE monitors.(schedule_type, schedule_value, schedule_unit, timezone, checkin_margin, max_runtime)` | Configuration from the `monitor_config` of the most recent check-in. `state`, `next_expected_at`, `evaluated_at` and `muted` are not writable: they belong to the worker and the dashboard |
| `UPDATE monitors.(last_checkin_at, last_status, updated_at)` | Last check-in of the monitor; `updated_at` tells the worker to re-evaluate it |
| `SELECT monitors.(id, project_id, environment, slug)` | `ON CONFLICT DO NOTHING` key of the creation, cap of monitors per project, `monitor_id` of the check-ins |
| `SELECT monitors.last_checkin_at` | The check-in updates the monitor only if it is more recent than the one it has |
| `USAGE monitors_id_seq` | `bigserial` default of a new monitor's id |
| `INSERT check_ins` | Writing check-ins from the staging table |
| `SELECT check_ins.(project_id, check_in_id, status, ts)` | `ON CONFLICT DO NOTHING` key and `RETURNING` of the check-ins actually inserted: only those update the monitor |
| `INSERT logs` | Writing logs from the staging table |
| `SELECT issue_aliases.(project_id, fingerprint, issue_id)` | An event with the fingerprint of an issue merged into another goes to that one (`issue_fingerprint`) |
| `SELECT instance_settings.(events_days)` | The event retention, reread at every key reload: an older timestamp becomes the receive time |
| `INSERT session_updates` | Session updates and groups of `sessions` items (release health) |
| `SELECT session_updates.(project_id, key, ts)` | `ON CONFLICT DO NOTHING` key: a resent item does not count twice |
| `SELECT logs.(project_id, id, ts)` | `ON CONFLICT DO NOTHING` key: a resent envelope has the same ids |

It has no other permissions: no `DELETE`, no `TRUNCATE`, no access to users, sessions or queues.
The separation of the `web` and `worker` permissions comes in phase 1C.
