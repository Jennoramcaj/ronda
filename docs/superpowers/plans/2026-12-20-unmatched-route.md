# Unmatched Route Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** the requests no route matched become one route, `ANY Unmatched Route`, in the requests views.

**Architecture:** ingest names them (`pkg/telemetry/event`); the dashboard folds their methods in the
route list and selects the route by name alone (`apps/web/telemetry/requests.go`, `spans.go`).

**Spec:** `docs/superpowers/specs/2026-12-20-unmatched-route-design.md`

## Global Constraints

- No migration, no new dependency; fixtures first (`missing-route`, `method-not-allowed`, sentry-laravel 4.31.0).
- Telemetry queries parameterised, `project_id` in each.

## Review Focus

- A matched route with the same path as an unmatched URL stays its own route.
- A browser `pageload` with source `url` keeps its normalized URL as the name.
- The unmatched route's page ignores the method in the query string (`ANY`, `GET`, empty).

### Task 1: name the unmatched requests at parse time

**Files:** `pkg/telemetry/event/transaction.go`, `pkg/telemetry/event/spans.go`, `pkg/telemetry/event/transaction_test.go`,
`tools/sandbox/*`, `fixtures/envelopes/sentry.php.laravel/4.31.0/{missing-route,method-not-allowed}-transaction.*`, `fixtures/README.md`

**Produces:** `event.UnmatchedRoute = "Unmatched Route"`; `(*Transaction).SegmentName()` returns it without the method.

- [ ] Test `TestUnmatchedRequestsShareARoute`: both fixtures parse with `Name == UnmatchedRoute`, method `GET`, status 404 / 405,
  `SegmentName() == UnmatchedRoute`; a `pageload` with source `url` keeps its URL. Run, see it fail.
- [ ] Implement, run `go test ronda/telemetry/...`, commit `feat(telemetry): one Unmatched Route for the requests no route matched`.

### Task 2: one row in the requests views

**Files:** `apps/web/telemetry/requests.go`, `apps/web/telemetry/spans.go`, `apps/web/tests/feature/performance_test.go`, `docs/architecture.md`

**Consumes:** `event.UnmatchedRoute`.

- [ ] Test `TestUnmatchedRoute`: two `missing-route` and one `method-not-allowed` stored (the 405's method set to POST) and one
  `n-plus-one`: the route list has one `ANY Unmatched Route` row with count 3 and 3 × 4xx, the n-plus-one row unchanged; the page
  `?method=ANY&name=Unmatched Route` has stats count 3 and three requests whose URLs end in `/missing/42/page` and
  `/scenarios/post-only`; `?method=GET&name=Unmatched Route` gives the same. Run, see it fail.
- [ ] Implement `Route.where()` (name alone for the unmatched route) in the series, stats, transactions and requests queries; fold the method in
  `Routes`; `Route.SegmentName()` is the name alone for it. Run the web tests, commit `feat(web): the requests no route matched as one route`.
