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

## Quick start

Try Ronda on your machine with Docker. Save this as `compose.yml` in an empty folder:

```yaml
name: ronda

x-ronda: &ronda
  image: ${RONDA_IMAGE:-ghcr.io/jennoramcaj/ronda:latest}
  restart: unless-stopped
  read_only: true
  tmpfs: [/tmp, /app/storage]
  depends_on:
    db:
      condition: service_healthy

x-web-env: &web-env
  APP_ENV: production
  APP_KEY: ${APP_KEY:?set APP_KEY in .env, see the README}
  APP_URL: ${APP_URL:-http://localhost:8080}
  RONDA_INGEST_URL: ${RONDA_INGEST_URL:-http://localhost:8090}
  DATABASE_URL: postgres://ronda:ronda@db:5432/ronda?sslmode=disable
  SERVER_HOST: 0.0.0.0
  SERVER_PORT: "8080"
  SESSION_DRIVER: database
  SESSION_ENCRYPT: "true"
  SESSION_SECURE_COOKIE: "false"
  CACHE_STORE: database
  QUEUE_CONNECTION: database
  LOG_CHANNEL: stdout
  MAIL_MAILER: log
  MAIL_FROM_ADDRESS: ronda@localhost

services:
  db:
    image: timescale/timescaledb-ha:pg17.12-ts2.32.3-r638.1@sha256:92e315f96bfcaa0cf2a9d59040c92529fb7960d457a6485b6e9df7b45a72de14
    user: root
    environment:
      POSTGRES_PASSWORD: postgres
      POSTGRES_DB: ronda
      PGDATA: /var/lib/postgresql/data/pgdata
    volumes:
      - db:/var/lib/postgresql/data
    configs:
      - source: db-setup
        target: /docker-entrypoint-initdb.d/ronda.sql
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U postgres -d ronda"]
      interval: 5s
      retries: 20
    restart: unless-stopped

  web:
    <<: *ronda
    command: ["ronda-web", "ronda:web"]
    environment: *web-env
    ports: ["8080:8080"]
    healthcheck:
      test: ["CMD", "/usr/local/bin/ronda-web", "ronda:healthcheck", "--web"]
      interval: 10s
      start_period: 60s

  worker:
    <<: *ronda
    command: ["ronda-web", "ronda:worker"]
    environment: *web-env

  ingest:
    <<: *ronda
    command: ["ronda-ingest"]
    environment:
      RONDA_DATABASE_URL: postgres://ronda_ingest:ronda_ingest@db:5432/ronda?sslmode=disable
      RONDA_INGEST_ADDR: 0.0.0.0:8090
    ports: ["8090:8090"]
    depends_on:
      web:
        condition: service_healthy

configs:
  db-setup:
    content: |
      create extension if not exists timescaledb;
      create extension if not exists timescaledb_toolkit;
      create role ronda login password 'ronda';
      create role ronda_ingest login password 'ronda_ingest';
      alter database ronda owner to ronda;
      grant all on schema public to ronda;

volumes:
  db:
```

Then generate the encryption key, start everything and get the link that creates the first account:

```sh
echo "APP_KEY=base64:$(openssl rand -base64 32)" > .env
docker compose up -d --wait
curl -s localhost:8080/register > /dev/null
docker compose logs web | grep -o 'http://[^"]*register?token=[A-Z0-9]*'
```

Open the link and create the first account, the instance admin, then an organization and a project: the
project page shows its DSN (`http://<key>@localhost:8090/<id>`) and the setup for its platform. From an
app running in Docker itself (Laravel Sail, for example) the DSN's host is `host.docker.internal:8090`;
to use other addresses, set `APP_URL` and `RONDA_INGEST_URL` in `.env`. Emails are written to `web`'s
log. `docker compose down -v` removes everything, data included.

This setup is for trying Ronda: plain HTTP and fixed database passwords. For anything else see
[Self-hosting](#self-hosting).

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

For a real deployment, with HTTPS, SMTP, backups and a database of its own, follow
[`docs/deploy.md`](docs/deploy.md): it is written for [Coolify](https://coolify.io), and the steps carry
over to any Docker host. The day-to-day operations are in [`docs/operations.md`](docs/operations.md).
The image is `ghcr.io/jennoramcaj/ronda`.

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
