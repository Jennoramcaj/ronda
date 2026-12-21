# Unmatched Route: one route for the requests no route matched

## Intent

The Requests view of a project with `SENTRY_TRACE_MISSING_ROUTES_ENABLED=true` fills up with one route per
URL that bots and misconfigured clients hit (`/wp-login.php`, `GET /waha/webhook` on a POST-only route).
As in Nightwatch, they become a single route, **Unmatched Route**, whose page lists the single requests
with method, URL, status and duration.

## What the SDK sends

Captured in the sandbox (`missing-route`, `method-not-allowed`): sentry-laravel 4.31 sends a 404 with no
route and a 405 (a route with another method) as an `http.server` transaction with
`transaction_info.source = "url"` and the path as its name. A matched route has `source = "route"`.

## Approaches

- **At ingest (chosen).** `pkg/telemetry/event` names an `http.server` transaction with source `url`
  `Unmatched Route`. The aggregates, keyed by method and name, then hold one name; method and status stay
  on the row and the URL in the payload. No migration.
- **At read time.** The aggregates have no `source` column: grouping in the dashboard would need new
  continuous aggregates. Rejected.

## Design

- `event.UnmatchedRoute = "Unmatched Route"`. An `http.server` transaction (v1 and v2 span segments)
  with source `url` takes that name; its `SegmentName()` is the name alone, without the method, so its
  spans and query repeats share one segment across methods.
- The route list folds the methods of the unmatched route into one row with the method `ANY`. The route's
  page (stats, series, requests, spans) selects it by name alone, whatever the method in the query string.
- The route page already lists the requests newest first with method, URL, status and duration, and
  filters them by status class, duration and URL: nothing new there.
- Rows stored before the change keep their path as the name until the retention removes them.

Non-goals: a setting to turn the grouping off; grouping other transactions with source `url` (browser
page loads keep their normalized URL).
