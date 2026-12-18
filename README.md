<p align="center">
  <img src="docs/images/the-night-watch.jpg" alt="Detail of The Night Watch by Rembrandt van Rijn, 1642" width="100%">
  <br>
  <sub><em>The Night Watch</em> (detail), Rembrandt van Rijn, 1642. Rijksmuseum, Amsterdam. Public domain.</sub>
</p>

# Ronda

**Self-hosted error tracking and performance monitoring for Laravel and JavaScript apps, fed by the
official Sentry SDKs.**

Ronda is a self-hosted alternative to [Laravel Nightwatch](https://nightwatch.laravel.com). Your apps keep
using the official [`sentry-laravel`](https://github.com/getsentry/sentry-laravel) and
[`sentry-javascript`](https://github.com/getsentry/sentry-javascript) SDKs, pointed at a DSN of your Ronda
instance: no agent to run, no vendor lock-in, and the data stays on your server.

<p align="center">
  <img src="docs/images/dashboard.png" alt="Ronda's project dashboard: requests by status class, duration percentiles, the most frequent exceptions, the slowest routes and the jobs of the last 6 hours" width="100%">
</p>

## What it does

- **Errors and issues.** Events grouped into issues, with stack traces, breadcrumbs, regressions,
  merging, assignment to people, a history of every change.
- **Alerts.** Email, Slack, Discord and generic webhooks, per organization or per project, plus
  personal notifications for what is assigned to you.
- **Performance, the Laravel way.** Requests by route, database queries, N+1 detection, outgoing HTTP,
  cache hits and misses, and distributed traces from the browser to the server.
- **Background work.** Queued jobs with every attempt, Artisan commands, the scheduler with
  missed-run and timeout monitors.
- **Logs and releases.** Structured logs from the SDKs, release health from sessions, the
  users each issue affects.
- **An MCP server.** Claude Code, Codex and other MCP clients can read and triage issues with personal,
  expiring API keys ([`docs/mcp.md`](docs/mcp.md)).
- **Built for hostile input.** Every buffer and decompression is bounded, every query is scoped to its
  project, sensitive data is scrubbed at ingestion. An independent security review closes each phase
  ([`docs/security-review.md`](docs/security-review.md)).

## Screenshots

<table>
  <tr>
    <td width="50%"><img src="docs/images/issues.png" alt="Issue list with level, sparkline of the last 24 hours, counts, users and assignee"><br><sub>Issues, grouped from the SDKs' events</sub></td>
    <td width="50%"><img src="docs/images/issue.png" alt="Issue detail with the exception, the stack trace with source context, details, releases and the trace"><br><sub>An issue: stack trace, releases, occurrences</sub></td>
  </tr>
  <tr>
    <td><img src="docs/images/requests.png" alt="Requests view: requests by status class, duration percentiles and routes"><br><sub>Requests by route, with percentiles</sub></td>
    <td><img src="docs/images/trace.png" alt="Trace waterfall of a request with an N+1 query collapsed into one row"><br><sub>A trace, with its N+1 query detected</sub></td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/images/job.png" alt="A queued job: throughput, failed attempts, duration, wait in queue and the latest jobs with every attempt and its error"><br><sub>A queued job: every attempt of every message, with its error</sub></td>
  </tr>
</table>

## Why "Ronda"

Laravel's own monitoring service is called Nightwatch, like Rembrandt's most famous painting,
*The Night Watch* (1642). In Italian the painting is ***La ronda di notte***: a *ronda* is the night
patrol of a city's guard, walking its rounds with a lantern. Ronda is that patrol, for your apps.

## How it works

One container image, three processes, one database:

- **`ingest`** (pure Go, standard library and `pgx` only) receives the SDKs' envelopes, parses,
  scrubs and fingerprints them, and writes them in batches.
- **`web`** is the dashboard ([Laravel for Go](https://go.laravel.com) with Inertia and Vue), with the
  MCP server on `/mcp`.
- **`worker`** runs alerts, monitor states and maintenance, with no open ports.
- **PostgreSQL with TimescaleDB** stores telemetry in hypertables with continuous aggregates,
  compression and retention.

The design and every decision behind it are in [`docs/architecture.md`](docs/architecture.md).

## Status

Early: a one-person project, used by its author. The data model and migrations are stable (only
additive changes from here), but expect rough edges. React Native events are accepted and labelled, with
no dedicated views.

## Self-hosting

The supported deployment is [Coolify](https://coolify.io), step by step in
[`docs/deploy.md`](docs/deploy.md), with the day-to-day operations in
[`docs/operations.md`](docs/operations.md). The image is published to
`ghcr.io/jennoramcaj/ronda`.

To try the production setup on your machine:

```sh
docker build -f deploy/Dockerfile -t ronda:local .
cp deploy/local.env.example deploy/local.env
# set APP_KEY: docker run --rm ronda:local ronda-web key:generate --show
docker compose -p ronda-local -f deploy/compose.yml -f deploy/compose.local.yml --env-file deploy/local.env up -d
```

The dashboard is on http://localhost:18080: the first account registers with the setup token that `web`
prints in its log (`docker compose -p ronda-local logs web`). Ingest listens on 127.0.0.1:18090.

## Sending data

Create a project in the dashboard and copy its DSN: the project page shows the setup for its platform.
For Laravel:

```sh
composer require sentry/sentry-laravel
```

```php
// bootstrap/app.php
use Sentry\Laravel\Integration;

->withExceptions(function (Exceptions $exceptions): void {
    Integration::handles($exceptions);
})
```

```dotenv
SENTRY_LARAVEL_DSN=https://<key>@ingest.example.com/<project>
SENTRY_TRACES_SAMPLE_RATE=1.0
SENTRY_SEND_DEFAULT_PII=false
```

For the browser, `@sentry/browser` (or `@sentry/vue`) with the same DSN, and the site's origin in the
project's allowed origins.

## Development

Requirements: Go 1.27+, Node 22+, Docker.

```sh
# Database (TimescaleDB on 127.0.0.1:5433) and Mailpit (http://127.0.0.1:8025)
docker compose -f deploy/compose.dev.yml up -d --wait

# Dashboard and worker on http://localhost:8000: the first account is the instance admin
cd apps/web
cp .env.example .env && laravel key:generate
npm ci
laravel migrate
laravel dev

# Ingest on http://127.0.0.1:8090, from the root (once: alter role ronda_ingest login password 'ronda_ingest';)
RONDA_DATABASE_URL=postgres://ronda_ingest:ronda_ingest@127.0.0.1:5433/ronda go run ./apps/ingest/cmd/ingest

# Tests (apps/web and the ingest integration tests use the development database)
go test app/... ronda/...
RONDA_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5433/ronda go test ronda/ingest/...
cd apps/web && npm run types:check && npm run check
```

The layout, the rules and every other command (fuzzing, benchmarks, schema snapshot, the sandboxes
that capture real SDK envelopes) are in [`CLAUDE.md`](CLAUDE.md).

## Documentation

| Document | For |
|---|---|
| [`docs/architecture.md`](docs/architecture.md) | how it is built and why: the source of every decision |
| [`docs/deploy.md`](docs/deploy.md) | the first deploy on Coolify, step by step |
| [`docs/operations.md`](docs/operations.md) | upgrades, rollback, backups, retention, troubleshooting |
| [`docs/gates.md`](docs/gates.md) | what to verify after the first deploy, in order |
| [`docs/gate-phase-2.md`](docs/gate-phase-2.md) | the comparison with Nightwatch |
| [`docs/mcp.md`](docs/mcp.md) | API keys, Claude Code and Codex, the MCP server's tools |
| [`docs/security-review.md`](docs/security-review.md) | the security reviews, phase by phase |
| [`apps/ingest/README.md`](apps/ingest/README.md) | ingest's configuration, endpoints and database grants |
| [`fixtures/README.md`](fixtures/README.md) | how real SDK envelopes are captured and reviewed |

## Contributing

Issues and pull requests are welcome. For anything larger than a fix, open an issue first:
[`docs/architecture.md`](docs/architecture.md) is the source of the decisions, and it changes before the
code does.

## Security

Please report vulnerabilities privately through GitHub's
[private vulnerability reporting](https://github.com/Jennoramcaj/ronda/security/advisories/new), not in
public issues.

## License

Ronda is released under the [GNU Affero General Public License v3.0](LICENSE).

Ronda is not affiliated with Laravel Holdings or Functional Software (Sentry). Laravel, Nightwatch and
Sentry are trademarks of their respective owners.
