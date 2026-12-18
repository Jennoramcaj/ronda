# Phase 2 gate: Ronda and Nightwatch in parallel

Gate criterion (`docs/architecture.md`, "Phases and gates"): numbers consistent with Nightwatch on the
same app, in parallel. This document says how to run the two tools on the same Laravel
app, which metrics to compare, what deviation we accept and why we expect differences.

Nightwatch's definitions come from its public documentation (consulted on 9 December 2026,
pages listed at the end). Where the documentation says nothing, the cell says **to be verified** and the
precise question is in the final list: it is not an inferred definition.

## 1. Installation in parallel

A Laravel app in production (or in staging with real traffic), with both packages:

```sh
composer require laravel/nightwatch           # PHP 8.2+, Laravel 10+ (Nightwatch requirements)
composer require sentry/sentry-laravel        # 4.x, the version of Ronda's fixtures is 4.31.0
php artisan sentry:publish --dsn=<Ronda project DSN>
```

The app's `.env`:

```sh
# Nightwatch: the agent must run as a separate process (supervisor, systemd or a Coolify service)
NIGHTWATCH_TOKEN=<environment token>
NIGHTWATCH_REQUEST_SAMPLE_RATE=1              # the default is already 100%; explicit for the comparison
# php artisan nightwatch:agent                 # the agent process; `php artisan nightwatch:status` checks it

# Sentry → Ronda: all transactions, with queries, cache and outgoing HTTP (the sentry-laravel 4.31 defaults)
SENTRY_LARAVEL_DSN=<Ronda project DSN>
SENTRY_TRACES_SAMPLE_RATE=1.0
SENTRY_TRACE_SQL_QUERIES_ENABLED=true
SENTRY_TRACE_CACHE_ENABLED=true
SENTRY_TRACE_HTTP_CLIENT_REQUESTS_ENABLED=true
SENTRY_TRACE_MISSING_ROUTES_ENABLED=true      # default false: without it, 404s without a route are not transactions
SENTRY_TRACE_CONTINUE_AFTER_RESPONSE=true     # default true: the transaction includes the work after the response
SENTRY_ENVIRONMENT=production
```

On Ronda, in the project settings:

- `Transactions per minute` above the app's peak of requests per minute: transactions beyond the
  limit are discarded and counted in `client_outcomes` (`rate_limited`), and the comparison would be skewed;
- N+1 threshold as you want to read it (default 5).

Before starting, check that `rate_limited`,
`span_limit_or_invalid` and `span_group_limit` are not growing in the project's `client_outcomes`, and that `ronda_ingest_trace_rows_dropped_total` in `/metrics`
stays at zero: those are requests Ronda would not count.

## 2. Period and collection

- **Aligned period:** one whole day in UTC, closed for at least two hours (so Ronda's hourly and
  daily aggregates are materialized). Ronda's views end "now" and the 7 and 30 days
  start from UTC midnight: for the comparison, read the numbers with the queries below, over the same
  interval chosen in Nightwatch. How Nightwatch aligns periods and in which time zone is
  **to be verified** (question 9).
- **Same population:** same environment in both, same routes; commands and jobs are compared
  separately (phase 3).
- **Collection on the Ronda side** (database, as `postgres`; `$P` is the project id, `$FROM`/`$TO` the interval):

```sql
-- Requests per route: weighted count, average and p95
select coalesce(http_method || ' ', '') || name as route, sum(weighted_count) as requests,
       sum(duration_sum * weighted_count / count) / sum(weighted_count) as avg_ms,
       approx_percentile(0.95, rollup(durations)) as p95_ms,
       sum(status_4xx) as s4xx, sum(status_5xx) as s5xx
from aggregates.transaction_stats_1h
where project_id = $P and op = 'http.server' and bucket >= $FROM and bucket < $TO
group by 1 order by 2 desc;

-- Queries: calls and total time per normalized SQL
select g.description, sum(s.weighted_count) as calls, sum(s.duration_sum * s.weighted_count / s.count) as total_ms
from aggregates.span_stats_1h s join span_groups g using (project_id, group_hash)
where s.project_id = $P and (s.op = 'db' or s.op like 'db.%') and s.op <> 'db.transaction'
  and s.bucket >= $FROM and s.bucket < $TO
group by 1 order by 3 desc;

-- Cache: hit rate per normalized key
select g.description, sum(s.cache_hits) as hits, sum(s.cache_lookups) as lookups,
       sum(s.cache_hits)::float / nullif(sum(s.cache_lookups), 0) as hit_rate
from aggregates.span_stats_1h s join span_groups g using (project_id, group_hash)
where s.project_id = $P and s.op like 'cache.%' and s.bucket >= $FROM and s.bucket < $TO
group by 1 order by 3 desc;
```

## 3. Metrics to compare

| Metric | Ronda | Nightwatch | Accepted deviation |
|---|---|---|---|
| Requests per route | Transactions `op = http.server`, grouped by method + sentry-laravel route name (the route path, `GET /users/{id}`); weighted count `sum(1/sample_rate)` | Routes with "method and path (e.g., `GET /users`)"; total requests in the period | ±1% per route with at least 1,000 requests; routes with fewer are compared by eye only |
| Status classes | Weighted counts 2xx, 3xx, 4xx, 5xx | Successful (2xx), client errors (4xx), server errors (5xx) | ±1% on 4xx and 5xx; Nightwatch does not mention 3xx for requests (to be verified) |
| Errors of a route | 5xx only | No "error rate" defined: shows the 4xx and 5xx counts | 5xx are compared: ±1% |
| Average duration per route | `sum(duration_sum × weighted_count / count) / sum(weighted_count)`; duration of the sentry-laravel transaction | "Average request duration"; how the duration is measured is **to be verified** | ±10% or ±5 ms (the larger) |
| p95 per route | `approx_percentile(0.95)` from `uddsketch(200, 0.001)`, measured relative error 0.8–3.2%; not weighted by sampling | "P95 shows the performance experienced by your slowest 5% of requests"; exact or approximate **to be verified** | ±10% or ±10 ms (the larger) |
| Queries: calls | `db.*` spans, grouped by SQL normalized by Ronda (literals and placeholders → `?`, `IN` compacted) | Grouped by "SQL statement, connection"; bindings are not shown; normalization beyond placeholders **to be verified** | ±1% on total calls; per group, after pairing the groups by hand where normalization differs |
| Queries: total time | `sum(duration_sum × weighted_count / count)`; duration of the sentry-laravel span (time of the `QueryExecuted` event) | Calls, average and p95 are documented; total time **to be verified** (calls × average) | ±5% |
| Cache hit rate | `cache_hits / cache_lookups` of `cache.get` spans (of the sample); per normalized key, all operations together | `hit`, `miss`, `write`, `delete`, `fail` events per key (the first 100); the hit rate is not defined: we compute it as hit / (hit + miss) | ±2 percentage points on the project; per key only where normalization matches |
| N+1 | (route, query) pairs with at least N repetitions in the same transaction (default 5), static transactions only | **No** N+1 view or lazy loading detection in the documentation | No numeric comparison: verify by hand that Ronda's N+1s are real by opening the sample traces |
| Outgoing HTTP | `http.client` spans per host and per endpoint; error = 5xx or, without a code, status not ok | Per host ("aggregates all outgoing requests by their host domain"); successful (1xx–3xx), 4xx, 5xx, average, P95 | ±1% on calls per host; p95 ±10% |

## 4. Expected differences, and why

- **Request duration.** The sentry-laravel transaction starts from `LARAVEL_START` (it includes the
  bootstrap, the `app.bootstrap` span) and with `continue_after_response` (default `true`) runs until the
  end of the application, terminate callbacks included. If Nightwatch measures from kernel startup or
  until the response is sent, Ronda's averages will be higher by a fixed amount per request.
  It is the first thing to verify (question 1): if the gap is constant, it is not an error.
- **Percentiles from sketches.** Ronda computes p50, p95 and p99 from `uddsketch` merged with `rollup`: the relative
  error is 0.8% on narrow distributions and up to 3.2% on wide distributions (measured in 2A).
  With sampling < 1 the percentiles are those of the sample, not weighted.
- **Normalized literals.** Ronda normalizes the SQL it receives: Eloquent writes the eager loading
  integers (`in (1, 2, 3)`) and the `limit`s into the SQL, which Ronda turns into `?` and compacts. If Nightwatch
  groups on the SQL as Laravel executes it, it will have more groups where Ronda has one (`where id in
  (1, 2)` and `in (3)` separate). Compare the total calls first, then the paired groups.
- **404s not counted as errors.** For Ronda an error of a request is a 5xx; a 404 is in the
  4xx class but is not a failure. Nightwatch shows 4xx and 5xx separately: compare the classes, not an
  "error rate".
- **404s without a route.** sentry-laravel does not create transactions for requests without a route
  (`missing_routes`, default `false`): that is why the configuration above turns it on. If it stays off,
  Ronda will have fewer requests than Nightwatch, all 404s without a route.
- **Method in the route.** Since 2C Ronda separates GET and POST of the same path in spans too (queries,
  cache, HTTP per route), like Nightwatch, which shows method and path.
- **Cache.** Ronda sees only the operations that sentry-laravel turns into spans (`cache.get`,
  `cache.put`, `cache.remove`, `cache.flush`), without failures; Nightwatch since the October
  2025 version ignores the framework's internal cache events by default. Internal keys may show up in
  Ronda and not in Nightwatch.
- **Ronda's limits.** A transaction keeps at most 1,000 spans (the slowest); beyond that, `spans_dropped`. The
  queries of very large transactions may therefore be missing. A project has at most 20,000 span
  groups (`RONDA_MAX_SPAN_GROUPS`).

## 5. Open questions about Nightwatch

To be clarified from the documentation, with support or by measuring, before judging a deviation:

1. **Request duration:** from when to when? From `LARAVEL_START` or from kernel startup? Until
   the response is sent or until the end of the terminate callbacks? Does the detail "timeline"
   show the phases (bootstrap, middleware, controller, render, send, terminate)?
2. **P95:** exact or approximate (which algorithm)? Computed over all the requests in the period or over
   pre-aggregated buckets?
3. **Sampling:** with `NIGHTWATCH_REQUEST_SAMPLE_RATE` < 1, are the dashboard counts
   extrapolated (divided by the rate) or are they the sampled requests?
4. **Status classes:** where do 1xx and 3xx end up in the requests view (the requests page
   mentions only 2xx, 4xx and 5xx; the outgoing requests one puts 1xx–3xx among the successful ones)?
5. **Query grouping:** beyond binding placeholders, does it normalize literals written
   in the SQL (eager loading integers, `limit`) and `IN` lists of different lengths?
6. **Total query time:** is it shown, or does it have to be computed as calls × average?
7. **Cache hit rate:** is it shown? With which formula (hit / (hit + miss), or on reads only)?
8. **N+1 / lazy loading:** does Nightwatch detect them in any form (the documentation does not mention it)?
9. **Periods:** which periods does the dashboard offer besides 24 hours, 7 and 30 days (mentioned for
   exceptions), and in which time zone does it align the start of a day?
10. **Requests without a route:** do 404s without a route show up among the requests, and under which name?

## Sources

Nightwatch documentation: [requests](https://nightwatch.laravel.com/docs/requests),
[queries](https://nightwatch.laravel.com/docs/queries), [cache](https://nightwatch.laravel.com/docs/cache),
[outgoing requests](https://nightwatch.laravel.com/docs/outgoing-requests),
[filtering and sampling](https://nightwatch.laravel.com/docs/filtering),
[exceptions](https://nightwatch.laravel.com/docs/exceptions),
[start guide](https://nightwatch.laravel.com/docs/start-guide),
[requirements](https://nightwatch.laravel.com/docs/requirements),
[events](https://nightwatch.laravel.com/docs/events), [changelog](https://nightwatch.laravel.com/docs/changelog).
sentry-laravel 4.31 configuration: `tools/sandbox/laravel/config/sentry.php`.
