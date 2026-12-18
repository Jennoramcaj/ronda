# Gates after the first deploy

Phases 1–4 were built before the first deploy. In production their gates are verified,
**in order**: the next one starts when the previous one has passed. If a gate does not pass, fix
and restart its period.

| Gate | Criterion | Duration | Where to look |
|---|---|---|---|
| 1 · Errors | No events lost on our own apps | two weeks | Usage of each project, ingest `/metrics` |
| 2 · Performance | Numbers consistent with Nightwatch on the same app | one full day, plus the comparisons | `docs/gate-phase-2.md` |
| 3 · Jobs and logs | All client apps migrated | until it is done | the per-app checklist below |

## Gate 1 · Errors: two weeks without lost events

**Prerequisite:** our own apps (not the clients' ones) send to Ronda, GlitchTip stays on in
parallel for the whole period (`docs/deploy.md`, Migrating from GlitchTip).

**Every day**, for a handful of minutes:

1. **Usage of each project** (Settings → Usage, 24h period):
   - no warning at the top (ingest discarded data for `rate_limited` or `too_old`);
   - in the discards table, the `server` source must not have `rate_limited`, `too_old`,
     `span_limit_or_invalid`, `log_limit_or_invalid`, `session_invalid`, `monitor_limit` or
     `span_group_limit` that cannot be explained. Discards with source `sdk` are decisions of the SDKs
     (sampling, `before_send`, full queue): note them down, they do not fail the gate on their own, but a
     growing `queue_overflow` or `network_error` means events lost before reaching Ronda (for a
     frontend, `network_error` is also the symptom of an origin missing from the allowed ones).
2. **Ingest `/metrics`** (public like the rest of ingest, counters only; the Uptime Kuma monitor
   from `docs/deploy.md` already checks it):

   ```sh
   curl -s https://ingest.example.com/metrics | grep -v '^#'
   ```

   `ronda_ingest_events_dropped_total`, `ronda_ingest_batches_dropped_total` and
   `ronda_ingest_trace_rows_dropped_total` must stay at **0**. They grow when a batch was lost
   after all write attempts (database unreachable for longer than the retries), or when the
   database refused the rows of an envelope (log `dropping rows the database refused`). The counters
   restart from zero at every ingest restart: note the value before a redeploy, and search the
   ingest logs for the two `dropping` lines.
3. **Comparison with GlitchTip**, once a week: for the same apps and the same period, the
   number of events per issue in Ronda and in GlitchTip must match, except for different groupings (a
   GlitchTip issue can be two in Ronda or vice versa: compare the totals per app).
4. **Healthcheck:** the three services `healthy` in Coolify for the whole period; an ingest `unhealthy` must be
   understood (`docs/operations.md`, When something goes wrong).

**Passes** if for 14 consecutive days the loss counters stay at zero, no `server` discard
remains unexplained and the totals match GlitchTip. Then GlitchTip can be switched off for our
own apps.

## Gate 2 · Performance: Ronda and Nightwatch in parallel

Everything is in [`docs/gate-phase-2.md`](gate-phase-2.md): installing the two packages on the same app,
period, metrics to compare (requests, durations, queries, N+1, outgoing HTTP, cache), accepted
deviations and reasons for the expected differences, open questions about Nightwatch.

## Gate 3 · Jobs and logs: all client apps migrated

**Passes** when every client app sends to Ronda and its checklist is complete. Apps are migrated one
at a time; the old destination (GlitchTip or other) stays until the app's checklist is closed.

### Per-app checklist

Copy it for each app (name, environment, version of sentry-laravel or of the JavaScript SDK).

- [ ] **Project and DSN.** One project per app in the right organization (correct platform), a
      dedicated DSN key; `SENTRY_LARAVEL_DSN` (or `dsn` of the JavaScript SDK) with the ingest host. For a
      frontend, the project's **allowed origins** contain only the app's domains.
- [ ] **Errors.** A test exception (`php artisan sentry:test`, or an error thrown in a
      staging environment) arrives as an issue with the right environment and release.
- [ ] **Release.** `SENTRY_RELEASE` (or `release` in the SDK) set at every deploy of the app: new and
      regressed issues per release and, for frontends, the Releases tab depend on it.
- [ ] **`traces_sample_rate`.** `SENTRY_TRACES_SAMPLE_RATE` chosen for the app's traffic (1.0 with little
      traffic, less with a lot: counts are extrapolated), and the project's `Transactions per minute` above
      the peak of requests per minute. In the Usage page no `rate_limited` after one day.
- [ ] **`send_default_pii`.** Decided and written down: with `SENTRY_SEND_DEFAULT_PII=true` sentry-laravel sends
      the user (id, email) and the Users tab works; without it, no users. In sentry-javascript 11,
      `dataCollection` explicitly restricted (user, cookies, headers, body, query string). SQL
      bindings stay disabled. Check with the client what may leave their app.
- [ ] **Queries, cache, HTTP.** `SENTRY_TRACE_SQL_QUERIES_ENABLED`, `SENTRY_TRACE_CACHE_ENABLED`,
      `SENTRY_TRACE_HTTP_CLIENT_REQUESTS_ENABLED` on (sentry-laravel 4.31 defaults); the
      Queries, Cache and Outgoing HTTP tabs have data after one day.
- [ ] **Jobs.** With tracing on, jobs arrive by themselves: the Jobs tab shows the app's job
      classes, with the attempts.
- [ ] **Logs.** `SENTRY_ENABLE_LOGS=true` and the `sentry_logs` channel in the stack of `config/logging.php` (or
      `Sentry.logger` in the frontend); the Logs tab has the app's logs, with the desired minimum level.
- [ ] **Scheduler monitors.** `->sentryMonitor('<slug>')` on every scheduled command to be watched,
      with suitable `checkInMargin` and `maxRuntime`; in the Scheduler tab every monitor has the right schedule
      and reaches `ok`. A run skipped on purpose (in staging) takes the monitor to `missed` and sends the alert.
- [ ] **Alerts.** The project's rule sends new issues, regressions and monitors to the right channels; a
      "Send test notification" arrives.
- [ ] **Old destination switched off** after a week without differences.
