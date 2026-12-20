# Ronda

Self-hosted alternative to Laravel Nightwatch: error tracking and performance monitoring that receives its
data from the official Sentry SDKs (sentry-laravel, sentry-javascript).

**`docs/architecture.md` is the source of every decision.** Read it before working on a new
area; if the code has to diverge, update the document first.

**Status: ready for the first deploy** (tag `v0.1.0`). Phases 0–4 are complete on `main`; Ronda is not
in production yet. The first deploy follows `docs/deploy.md` (the sequence at the top); afterwards the
gates of phases 1, 2 and 3 are verified in order (`docs/gates.md`), and the recurring operations are in
`docs/operations.md`. Open source under AGPL-3.0 (`LICENSE`), public repository on GitHub; docs, comments and commits in English. Work happens on `main`, with one
commit per step; no branches for the phases.

What's there: errors, issues (merging included) and alerts; transactions and spans with continuous aggregates, performance
views and traces (`apps/web/telemetry`, `Range` picks the aggregates); jobs, commands, scheduler (monitor
state only from the worker's `monitors.evaluate` tick) and logs; release health from sessions (`did` only
as a hash with the project); the latest event of each issue is kept past the retention (`issue_last_events`,
written by ingest at most once an hour, with a cap per project); admin area `/admin` (instance retention, Storage, Users). **Old
timestamps:** after the clock correction with `sent_at` (beyond 55 minutes), an event or a session older
than 24 hours (`store.LateAfter`) is saved at receive time, rows of the other hypertables are
dropped (`too_old`), span by span too: no row ends up in a compressed chunk. **Batches:** the
rows the database rejects (SQLSTATE 22, 23, 54) cost only their own envelope, not the batch of the
other projects; a project beyond a quarter of the buffer adds only below three quarters.
**People:** invitations with a chosen expiry and a regenerable link; group assignment too
(`issues.assigned_by`); manual assignments and status changes write `issue_activity` (with `actor_id` and
`data`) in the action's transaction, and the outbox tick sends them to project webhooks
(`alert_channels.project_id`, with a rule tied to the channel, "new issue" always on) and as personal
mails (`alert_deliveries.user_id`, only to members, preferences in `notification_settings`). **Period:**
`from`/`to` chosen by dragging on the charts (`telemetry.CustomRange`, rounded like the presets).
**MCP server** (4E, `docs/mcp.md`): the `POST /mcp` route of `web` (`routes.MCP`, `Bare`: no
session, cookies or CSRF), on the same domain as the dashboard; stateless SDK
`github.com/modelcontextprotocol/go-sdk`, no OAuth. **Everything public** (4F): dashboard and
ingest behind Coolify's proxy, no VPN and no ports on the host; in production the first user
registers with the setup token that `web` writes to the log (`services.SetupToken`); logins also limited per
address, and a browser that has already signed in with an email (cookie `ronda_device`) skips the per-email limit. Personal API keys (`api_keys`,
sha256 only, mandatory expiry, permissions = key ∩ current user on every request), log in
`api_key_calls` (30 days, tick `api.prune`). Tools in `apps/web/mcp`, writes with the same actions
as the UI (`actions.Actor` carries "via API key" and the note in the history).

4C closed the preparation: architecture document rewritten as the current state with the decision
log, migration chain rewritten (identical schema, `docs/notes/migrations-4c.md`) and from here on
additive only, dependencies updated, independent security review (`docs/security-review.md`),
deploy dress rehearsal. 4E added the MCP server with its review (`docs/security-review.md`,
4E). 4D added, before the deploy, Laravel Go 0.3.0, the features above
on people and on the period, and their review (`docs/security-review.md`, 4D); no dedicated support for
React Native (the platform label stays). Don't get ahead with new work without a phase prompt.

## Layout

```
apps/web/            Laravel Go (module `app`): Inertia + Vue dashboard and worker. Has its own CLAUDE.md/AGENTS.md
apps/ingest/         pure Go (module `ronda/ingest`): cmd/ingest and internal/ by domain; cmd/recorder, cmd/fixtures and cmd/replay development only
pkg/telemetry/       pure Go (module `ronda/telemetry`): envelope, event (parsing, scrubbing, fingerprint)
fixtures/            real envelopes from the SDKs (see fixtures/README.md)
tools/sandbox/       sandbox apps and fixture capture runners: test code, never in builds or images
deploy/              Dockerfile, compose for Coolify and for the local rehearsal, db-setup.sql, restore-test.sh
.github/workflows/   CI (tests, checks, image on ghcr.io) and manual deploy to Coolify
docs/                architecture (the source of decisions), deploy, operations, gates, security reviews, notes
go.work              joins the three modules
```

The Laravel Go skills live in `apps/web/.agents/skills` (linked in `.claude/skills`).

## Commands

```sh
# All Go modules, from the root (./... doesn't work: the root is not a module)
go build app/... ronda/...
go vet app/... ronda/...
go test app/... ronda/...          # the apps/web tests need the development DB

# Development database (TimescaleDB, 127.0.0.1:5433, db `ronda`) and Mailpit (SMTP 127.0.0.1:1025,
# mail at http://127.0.0.1:8025)
docker compose -f deploy/compose.dev.yml up -d --wait

# apps/web
cd apps/web && laravel migrate     # or go run . migrate
cd apps/web && npm run types:check && npm run check && npm run build

# Dashboard: http://localhost:8000 (the first registered account is the instance admin).
# `laravel dev` also starts the worker (`queue:work`), where the alert ticks run.
# To send mail to Mailpit: MAIL_MAILER=smtp MAIL_HOST=127.0.0.1 MAIL_PORT=1025 MAIL_ENCRYPTION=none MAIL_FROM_ADDRESS=ronda@localhost
# (from Admin → Mail the panel can't reach Mailpit: it refuses local SMTP servers)
cd apps/web && laravel dev

# Worker on its own (queued jobs + ticks alerts.outbox, alerts.deliver, alerts.prune, monitors.evaluate)
cd apps/web && go run . queue:work
# One round of monitor evaluation, outbox and deliveries, right away (debug)
cd apps/web && go run . ronda:alerts:run

# Merge issues from the console (same action as the UI: they end up in the oldest)
cd apps/web && go run . ronda:issues:merge --project=<id> --issues=<id>,<id>

# MCP server: the dashboard's /mcp (the key from Settings → API keys, the commands for the clients in the
# dialog). Claude Code: claude mcp add --transport http ronda http://localhost:8000/mcp --header "Authorization: Bearer <key>"

# Project and DSN key from the console (same code as the UI; --owner is needed for a new organization)
cd apps/web && go run . ronda:project:create --org=Acme --owner=tu@example.com --project=Shop --platform=laravel [--origins=https://app.example.com]

# Ingest (http://127.0.0.1:8090). ronda_ingest is created NOLOGIN: in development, once,
#   alter role ronda_ingest login password 'ronda_ingest';
RONDA_DATABASE_URL=postgres://ronda_ingest:ronda_ingest@127.0.0.1:5433/ronda go run ./apps/ingest/cmd/ingest

# Snapshot of the schema produced by the migrations on an empty database (it recreates it), to compare with
# docs/notes/schema-snapshot.txt after a new migration
tools/schema-snapshot.sh ronda_snapshot > /tmp/schema.txt && diff docs/notes/schema-snapshot.txt /tmp/schema.txt

# Dashboard event normaliser: fuzzing
cd apps/web && go test ./telemetry -run '^$' -fuzz FuzzEventView -fuzztime 30s

# Ingest integration tests: they recreate the ronda_ingest_test db, apply the apps/web migrations
# with `go run . migrate` and connect with role=ronda_ingest. Without the variable they are skipped.
# The end-to-end alert test uses Mailpit, and is skipped if Mailpit doesn't answer.
RONDA_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5433/ronda go test ronda/ingest/...

# pkg/telemetry: parser fuzzing
go test ./pkg/telemetry/envelope -run '^$' -fuzz FuzzParse -fuzztime 30s
go test ./pkg/telemetry/event -run '^$' -fuzz FuzzParseEvent -fuzztime 30s

# CI (GitHub Actions, .github/workflows/ci.yml): on every push gofmt, vet, tests with TimescaleDB, frontend,
# govulncheck and npm audit; if they pass, the image ghcr.io/jennoramcaj/ronda:<sha> (and :latest on main).
# The same checks locally before pushing. CI has no .env or public/build: tests must not
# depend on either (APP_URL comes from the defaults of tests.New).
test -z "$(gofmt -l apps/web apps/ingest pkg | grep -v node_modules)"
go vet app/... ronda/...
RONDA_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5433/ronda go test app/... ronda/... -count=1
for m in apps/web apps/ingest pkg/telemetry; do (cd $m && go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...); done
(cd apps/web && npm audit --audit-level=low)
GOWORK=off go run github.com/rhysd/actionlint/cmd/actionlint@latest   # after touching the workflows
# Outcome of the runs and logs of the failed jobs
gh run list --limit 5
gh run watch <id> --exit-status
gh run view <id> --log-failed
# Deploy to Coolify (.github/workflows/deploy.yml): manual, only from main and after a green ci run;
# secrets COOLIFY_WEBHOOK and COOLIFY_TOKEN in the production environment
gh workflow run deploy.yml --ref main

# Image and production rehearsal locally (dashboard http://localhost:18080, ingest 127.0.0.1:18090,
# MCP http://localhost:18080/mcp, Mailpit http://127.0.0.1:18025). The Coolify deploy guide is docs/deploy.md.
docker build -f deploy/Dockerfile --build-arg VERSION=$(git rev-parse --short HEAD) -t ronda:local .
cp deploy/local.env.example deploy/local.env   # once, then APP_KEY
docker compose -p ronda-local -f deploy/compose.yml -f deploy/compose.local.yml --env-file deploy/local.env up -d --build
deploy/restore-test.sh                          # backup and restore with pre/post restore

# Envelope recorder (DSN: http://public@127.0.0.1:8099/1)
go run ./apps/ingest/cmd/recorder

# Ingest benchmark: transactions at a steady rate (apps/ingest/README.md); the aggregates are in the
# `aggregates` schema (for example `aggregates.transaction_stats_1m`)
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <key> -rate 800 -spans 30
# Data for the views: a fixture with its spans (-spans -1), variable durations
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <key> -rate 3 -spans -1 \
  -fixture fixtures/envelopes/sentry.php.laravel/4.31.0/n-plus-one-transaction.envelope -duration 10m
go test ./pkg/telemetry/normalize -run '^$' -fuzz FuzzNormalizeSQL -fuzztime 30s
go test ./pkg/telemetry/normalize -run '^$' -fuzz FuzzNormalizeURL -fuzztime 30s
cd apps/web && go test ./telemetry -run '^$' -fuzz FuzzBuildTrace -fuzztime 30s   # waterfall with hostile parents
go test ./pkg/telemetry/event -run '^$' -fuzz FuzzParseTransaction -fuzztime 30s
go test ./pkg/telemetry/event -run '^$' -fuzz FuzzParseCheckIn -fuzztime 30s
go test ./pkg/telemetry/event -run '^$' -fuzz FuzzParseLogs -fuzztime 30s
# Logs at a steady rate: envelopes with an item of 100 logs (body ~200 bytes, 5 attributes)
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <key> -rate 200 -logs 100 -duration 60s
```

## Non-negotiable rules

- `apps/ingest` and `pkg/telemetry`: only the standard library plus `pgx`; in `apps/ingest` also the decoders
  `andybalholm/brotli` and `klauspost/compress/zstd` (the standard library has neither `br` nor `zstd`). No frameworks.
- `ronda_ingest` has only the permissions listed, with their reason, in `apps/ingest/README.md`: every new column
  read or written by ingest needs its `GRANT` in the migration and its row in that table
  (`TestIntegrationIngestGrants` compares them).
- Laravel Go only in `apps/web`. For its APIs use the documentation bundled in the module at the pinned
  version (`.claude/skills/writing-laravel-go-apps/scripts/docs-path.sh`), never memory or Laravel PHP.
  Don't change the `go.laravel.com` version without asking.
- Migrations only in `apps/web`, including the TimescaleDB ones in SQL.
- Time columns always `timestamptz`: the schema builder writes `timestamp`, so after `schema.Create`
  call `withTimeZone` (except for the framework's internal tables: cache, queues, sessions).
- Telemetry in hand-written SQL behind the `EventStore` interface: queries always parameterised,
  sort columns and filters from a whitelist, never interpolated.
- Every query on telemetry filters by `project_id`.
- `web` never writes to telemetry: it reads aggregates and details, it manages the metadata.
- Frontend: never `v-html`; messages, stack traces and SQL always as text.
- Hostile input by construction: buffers, readers and decompression always bounded; no unbounded queues.
- Fixtures first, then code: parsers and views are tested on real envelopes in `fixtures/envelopes/`.
  In the ingest tests fixtures are read with `readFile`, which shifts them as a block to "now" (`retime`):
  the production rules on old rows, retention and clock stay active in all tests.
- SQL normalisation and fingerprints with table-driven tests in `pkg/telemetry`.
- Every phase closes with a security review of the code.
- No new dependencies (Go or npm) without asking.
- Never commit `.env`, `deploy/local.env` or unreviewed captures (`fixtures/_captured/`).
- The image stays distroless, nonroot and without a shell: healthcheck and startup are subcommands of the binaries
  (`ronda:web`, `ronda:worker`, `ronda:healthcheck`, `ronda-ingest healthcheck`). Every new production
  variable goes in `deploy/ronda.env.example` and in `deploy/compose.yml`, and a required one also in the
  README's Quick start compose (try it from an empty folder: `docker compose up -d --wait`).
- Migrations **additive only**, from here on: the chain was rewritten clean in 4C, before the
  first deploy, and existing ones are no longer corrected. A new migration adds tables and columns,
  never removes or renames them together with the code that stops using them (they are removed in a later
  release), because rolling back to the previous image must remain possible. A new column read
  or written by ingest carries its `GRANT` in the same migration. `tools/schema-snapshot.sh` takes a snapshot of
  the schema produced by the chain (comparison in `docs/notes/migrations-4c.md`).
- Commits in Conventional Commits style.

## Dashboard conventions (`apps/web`)

- Domain logic in `actions/` (used by handlers and commands); thin handlers in `handlers/<resource>`.
- Policies in the model file (`models/organization.go`): `404` (`auth.DenyAsNotFound`) to non-members,
  `403` to a member without the role. The `/orgs/{organization}` routes go through the
  `middleware.Organization` middleware, which applies `ViewOrganization`; every handler that modifies also checks
  its ability. Children are always looked up through the parent (`projects.Find`, keys by `project_id`).
- Sensitive actions sit behind `middleware.RequirePassword` on the server and `ConfirmsPassword` in the UI.
- Every new route must be added to the matrix in `tests/feature/access_matrix_test.go`.
- Every new telemetry table must also be deleted by `jobs.DeleteProject`.
- Telemetry is read only from `apps/web/telemetry`: hand-written SQL, `project_id` in every query,
  sorts and filters from a whitelist (a value outside the whitelist falls back to the default). Issues are looked up
  through the project (`issues.Find`), events through the issue's fingerprint.
- An event reaches the frontend only as `telemetry.EventView`, a fixed and truncated structure: never the
  payload or parts of it in other props. New event fields are added there, with a limit.
- Selects are always `SelectField` (shadcn-vue's Select, `components/ui/select`), never a native `<select>` or
  NativeSelect.
- Layout: shadcn-vue sidebar (`components/ui/sidebar`, collapsible to icons, state in the `sidebar_state` cookie);
  the view filters (`ViewFilters`) go with a `Teleport` into `#page-filters`, in the top bar. A new shadcn-vue
  component is added by checking `package.json` after the CLI: the sidebar's registry declares the
  npm package `cn` (wrong: it is `cn` from `@/lib/utils`), not to be installed.
- Charts use ECharts with targeted imports (`resources/js/lib/echarts.ts`), loaded asynchronously;
  dimensions go on a container, because the style of `vue-echarts` wins over Tailwind utilities.
- Tests that need events insert them from the real fixtures with `storeEvent`
  (`tests/feature/telemetry_helpers_test.go`), which goes through `ronda/telemetry/event`.
- Periodic work is a tick in `commands/alerts.go` with `When: host.IsWorker()`: never in `web`.
  Rows shared between workers are taken with `FOR UPDATE SKIP LOCKED`. The ticks' time comes from
  `date.Now(ctx)` passed as a parameter, never `now()` in the SQL, so tests use the fake clock.
- Monitor state is written only by the worker (`actions.EvaluateMonitors`); ingest has `GRANT`s only
  for configuration and last check-in. Monitor and issue activities become separate deliveries.
- Dashboard tests run in a transaction (`RefreshDatabase`): concurrency between workers is
  tested in the ingest integration tests, with real `ronda:alerts:run` processes.
- **MCP server** (`apps/web/mcp`): every tool registers with `addTool` (write permission,
  call log, errors without details); projects are resolved only among the key's
  organizations (`call.project`), issues always through the project (`call.issue`). Any text that comes from an
  SDK (or a note written via the API) goes out with `sdkText`/`sdkBlock`, never concatenated by hand; user and
  project names with `plain`. Writes go through the UI's actions with `actions.Actor` and their limits
  (`actions.CountIssueChange`); mails are sent by the worker. `/mcp` stays sessionless: no
  `ActingAs`/`auth.Session` on its path, the identity is only the key (`mcp.Access`), with a test in
  `mcp_endpoint_test.go`.
- HTTP requests to URLs chosen by users go only through `services.From(ctx).Webhooks`
  (`support/webhook`): resolved IP checked at connection time, no redirects, no proxy. Errors
  and `last_error` never contain a webhook's URL (`actions.MaskURL`).
- Text that comes from the SDKs (titles, culprits) never goes into a mail header; Slack and Discord
  receive it neutralised (`slackEscape`, `discordEscape`).
- New mails: mailable in `mails/`, view in `resources/views/mails/` on top of `mails.base`.
- Tokens and secrets from `crypto/rand`; in the database only hashes (sha256) or encrypted values (`crypt.Encrypted`).
- Never `web.Redirect` to URLs taken from input; `web.Back` uses the Referer, which `middleware.SameOriginReferer`
  accepts only from the same host.
