# Laravel Go for phase 1: survey

Source: documentation bundled in `go.laravel.com@v0.2.0` (`docs-path.sh` →
`$GOMODCACHE/go.laravel.com@v0.2.0/docs/`). References are `file.md` § section. Where the
documentation says nothing, this is stated explicitly: it is not inferred from the code or from Laravel PHP.

| # | Item | Outcome |
|---|---|---|
| 1 | Email + password authentication | supported (routes and pages up to the app) |
| 2 | TOTP 2FA | not supported; the pieces to build it are there |
| 3 | SMTP mailer | not supported (providers only, a custom transport is possible) |
| 4 | Queues on Postgres | supported; `SKIP LOCKED` not documented |
| 5 | Scheduler | supported (`schedule:run` from cron) |
| 6 | Several roles from the same binary | supported; no single queue + scheduler command |
| 7 | Migrations | partial |
| 8 | Several DB connections or users | supported |
| 9 | Invitations | partial |
| 10 | HTTP security | partial |
| 11 | Authorization on nested resources | partial |
| 12 | Tests on real Postgres | supported |
| 13 | Inertia: deferred, polling, partial reload | supported |
| 14 | `/healthz` with a DB check | partial |

## 1. Email + password authentication — supported

- **Login**: `auth.Session[models.User]{}` in the `web` group, then `auth.Attempt(r, email, password, remember)`
  in the handler; a 422 validation error/redirect if the credentials are wrong. Bcrypt with automatic rehash
  on login. `auth.Validate` + `auth.Login` to handle failed logins yourself (e.g. suspended
  users). Logout with `auth.Logout`, also of other devices.
  → `authentication.md` § Setting up, § Attempting a login, § Handling a failed login yourself, § Logging out.
- **Registration**: no ready-made flow. "leaving the login, registration, and logout routes up to
  your application": you create the user and log them in with `auth.Login`.
  → `authentication.md` § Setting up, § Logging in a user you already have.
- **Password reset**: `auth.SendResetLink`, `auth.ValidateResetToken`, `auth.ResetPassword`.
  Four routes; the form route is named `password.reset` and must have `{token}`. The tokens live
  in the default cache (with several servers a shared store is needed, `database`). The emails are sent
  queued, so a worker is needed.
  → `passwords.md` § Preparing your application, § Routing, § Sending reset links, § Resetting the password.
- **Email verification**: `auth.SendVerificationLink` at registration, `auth.VerifyEmail` on the
  signed link (`verification.verify` with `{id}` and `{hash}`), middleware `auth.RequireVerifiedEmail`.
  → `verification.md` § Setting up verification, § Sending verification links, § Requiring a verified email.
- Login throttling: see item 2.

## 2. TOTP 2FA — not supported

The documentation does not mention TOTP, 2FA or OTP (the only mention is an example of an encrypted column
with the "two-factor recovery codes"). Useful pieces to build it:

- **Encrypted secrets**: a `crypt.Encrypted[string]` field on the model, `text` column; AES-256 with MAC,
  key `APP_KEY`, rotation with `APP_PREVIOUS_KEYS`. The recovery codes as
  `crypt.Encrypted[[]string]`. → `encryption.md` § Encrypting model columns, § Lists and structs, § Rotating your encryption key.
- **Rate limit on attempts**: `rate.Check` first, `rate.Hit` only on failure, `rate.Clear` on
  success, with a per-user/IP key. → `rate-limiting.md` § Counting only some attempts.
- **Two-step login**: `auth.Validate` checks the password without logging in; `auth.Login` after the
  second factor. → `authentication.md` § Handling a failed login yourself, § Logging in a user you already have.
- The TOTP algorithm (RFC 6238) and QR codes are not documented: they have to be written or taken from a library.

## 3. Mailer — not supported for SMTP

Included mailers: `resend`, `ses`, `log` (default), `failover`. SMTP does not appear in the documentation.
A transport can be written: any type with `Send(ctx, *mail.Email) error`, registered with
`app.Mailer("name", transport)` in the `Register` of `bootstrap/app.go`. The example uses Postmark via an
HTTP client; for SMTP the transport would have to be written.
→ `mail.md` § Mailers, § Defining your own mailers, § Writing a transport, § Queueing mail.

## 4. Queues on Postgres — supported (`SKIP LOCKED` not documented)

- **`database` driver**: tables `jobs`, `failed_jobs`, `job_batches`, `job_batch_jobs` created by
  `queue.CreateTables(ctx)` in a migration. → `queues.md` § Drivers, § The jobs table.
- **Concurrency**: "each job is claimed by only one worker", with several processes or `--concurrency=N`.
  How the job is claimed (`FOR UPDATE SKIP LOCKED` or otherwise) **is not documented**.
  → `queues.md` § Worker concurrency.
- **Retry and backoff**: `JobOptions()` method with `Tries` (default 1, no retry), `Backoff`
  (`[]time.Duration`, the last one repeats), `Timeout` (default 60 s, cancels the `ctx`), `RetryFor`,
  `MaxErrors`. → `queues.md` § Retries and timeouts, § Limiting errors.
- **Failed jobs**: `failed_jobs`, `Failed` method on the job, `queue:failed`, `queue:retry <id>|all`,
  `queue:forget`, `queue:flush --hours=48` (also schedulable). → `queues.md` § Failed jobs, § Handling failures.

## 5. Scheduler — supported (`schedule:run` from cron)

- **Production**: a cron entry every minute, `./app schedule:run`. Due tasks start together and
  the command waits for them to finish. Missed minutes are not caught up. `schedule:work` keeps
  running, but it is documented only for local development.
  → `scheduling.md` § Running the scheduler, § Running the scheduler locally; `deployment.md` § Queue workers and the scheduler.
- **Overlaps**: `WithoutOverlapping()` (lock in the cache, 24 h expiry, or
  `WithoutOverlappingFor(d)`). A store shared between processes (`database`) is needed, possibly
  with `s.UseCache(cache.Use("database"))`. With several servers, `OnOneRunner()`. Locks left after a
  crash: `schedule:clear-cache`. → `scheduling.md` § Preventing overlap, § Running on one runner.
- In-process periodic work: *ticks* (`Options.Ticks`) run in every server and worker, do not
  overlap and can be filtered by host. → `tasks.md` § Ticks, § Choosing where ticks run.

## 6. Several roles from the same binary — supported

The binary without arguments runs `serve`. With a command name it runs that command, with the same
configuration: `./app` (web), `./app queue:work`, `./app schedule:run`, `./app migrate --force`.
The app's commands are registered in `commands.All`. The server listens on `127.0.0.1:8000`; in a
container `SERVER_HOST=0.0.0.0` is needed. Shutdown with `SIGTERM` and `SERVER_SHUTDOWN_TIMEOUT`.
The documentation **does not describe** a single command that does both `queue:work` and the scheduler:
the `worker` role needs two processes (the worker under a process manager, the scheduler from cron),
or a custom long-running command whose behavior with queue and scheduler is not documented.
→ `lifecycle.md` § Running a command; `deployment.md` § Running the server, § Stopping gracefully, § Queue workers and the scheduler; `console.md` § Registering commands, § Long-running commands.

## 7. Migrations — partial

- **Raw SQL**: inside a migration `db.Exec(ctx, ...)` can be used. Each migration runs in
  a transaction together with its row in `migrations`; on Postgres an error rolls back cleanly.
  For statements that cannot run in a transaction, `NoTransaction: true` is used
  in the `All` entry. The documentation does not mention TimescaleDB.
  → `migrations.md` § Migration structure, § Running a migration without a transaction, § Registering migrations.
- **At startup**: not documented as automatic. `./app migrate --force` is run as a deploy
  step, before the new version starts: in production without `--force` it asks for confirmation and fails.
  → `deployment.md` § Running migrations; `migrations.md` § Running migrations in production.
- **Concurrent runs**: "`migrate` holds a database lock while it runs, so each migration still
  runs only once". → `migrations.md` § Running migrations in production.
- **Schema version**: only `migrate:status` (status per migration and batch). Each connection
  has its own `migrations` table, but the table's schema is not documented and there is no
  documented API to ask "are there pending migrations?". For `ingest` and `worker`, which have to
  wait, a criterion of our own is needed. → `migrations.md` § Checking which migrations have run, § Choosing a connection.

## 8. Several DB connections or users — supported

Named connections in `cfg.Database.Connections` (in the `configure` function), each with its own
URL, and therefore its own user, and `MaxConnections`. They are used with `db.Connection(ctx, "name")`, which
works for raw SQL, the query builder and models. Connections are opened on first use.
`migrate --database=name`. In tests, assertions on a named connection use
`OnConnection`; what `RefreshDatabase` does with a named connection (test DB or real URL)
**is not documented**.
→ `database.md` § Defining more connections, § Using more than one database; `migrations.md` § Choosing a connection; `testing.md` § Database assertions.

## 9. Invitations — partial

Signed URLs with expiry: `urls.TemporarySignedRoute(r, "name", 72*time.Hour, params...)` or
`TemporarySignedRouteUntil`; on the route the `middleware.ValidateSignature{}` middleware (403 if the
signature is missing, invalid or expired) or `r.HasValidSignature()`. Signed with `APP_KEY`;
`signature` and `expires` are reserved parameters. **Single use and revocation are not documented**:
an invitations table and the check in the handler are needed.
→ `urls.md` § Signed URLs, § Validating signed route requests, § Responding to invalid signed routes.

## 10. HTTP security — partial

- **CSRF**: `ValidateCSRFToken` in the `web` group. It accepts requests with `Sec-Fetch-Site`
  same-origin, otherwise it requires the session token (419 if missing). The token changes at login and
  logout. With Inertia it is already handled. → `csrf.md` § How Laravel protects your application, § JavaScript and Inertia.
- **Session cookies**: `SESSION_SECURE_COOKIE` (default: yes if the request is HTTPS),
  `SESSION_SAME_SITE` (default `lax`), `SESSION_DOMAIN`, `SESSION_LIFETIME`, `SESSION_ENCRYPT`.
  Cookies are encrypted and `HttpOnly` by default. Behind a load balancer `m.Proxies` is needed.
  → `session.md` § Configuration; `cookies.md` § Cookie attributes, § Cookies and encryption; `deployment.md` § Behind a load balancer.
- **Security headers**: the global `SecurityHeaders` middleware adds only
  `X-Frame-Options: SAMEORIGIN` and `X-Content-Type-Options: nosniff`. **HSTS, Referrer-Policy and
  Permissions-Policy are not documented**: they have to be added with a middleware of our own.
  → `middleware.md` § Security headers.
- **CSP**: no header by default. There is an example middleware with a nonce (`rand.Text()`,
  `vite.WithCSPNonce`) and the Vite/Inertia tags use it. → `vite.md` § Content Security Policy.
- **Per-route rate limiting**: `middleware.ThrottlePerMinute(n)` (also per second, hour, day or
  `ThrottlePer`), `.WithBucket(...)`, on routes, groups or middleware groups; token bucket.
  → `rate-limiting.md` § Throttling routes, § Several limits, § Choosing a limit for each request.

## 11. Authorization on nested resources — partial

Policies as functions returning `auth.Ability[models.User]`, checked with
`auth.Authorize(r, policies.X(&record))`. They can query the DB because they receive the `ctx`.
`auth.DenyAsNotFound()` answers 404 instead of 403 ("another team's private project"), useful
against IDOR. `auth.AuthorizeFor(r, &team, ability)` to decide on a type other than
the user. For nested routes there is no automatic scoping of the binding: the documentation says to
find the child through the parent ("find the post through its user"), that is, in the query. Tests
use `ActingAs` with different users.
→ `authorization.md` § Writing policies, § Policy responses, § Abilities that query the database, § Checking types other than users, § Testing; `routing.md` § Models in route parameters, § Nested resources.

## 12. Tests on real Postgres — supported

`laraveltest.RefreshDatabase` in `tests/tests.go`. Each test package uses a numbered copy of the DB
(`<db>_test_1`, `_2`…) built from the migrations and rebuilt when they change. Each client runs in
a transaction that is never committed, and the app's transactions become savepoints. Documented
consequences:
- auto-increment IDs do not restart;
- rows written by the test are not visible to other connections (for example a worker started
  separately);
- `.env.testing` replaces `.env`;
- `DB_CONNECTION` is ignored in tests.

Seeding is done with `Seed` or `SeedOnce`; `t.Parallel()` is supported.
→ `testing.md` § Configuring your tests, § Refreshing the database, § Seeding the database, § Database assertions; `database.md` § Testing.

## 13. Inertia: deferred props, polling, partial reload — supported

- **Deferred props**: `inertia.Defer(fn)`, groupable (`inertia.Defer(fn, "group")`) and with
  `.Rescue()`. On the client side the `<Deferred>` component, or `<WhenVisible>` to load when
  the element is visible.
- **Partial reload**: `router.reload({ only: [...] })` with `inertia.Lazy`, `Optional`, `Always`,
  `Merge` (`.MatchOn("id")` to replace the elements already present), `Once`, `Scroll`.
- **Polling**: `usePoll(ms, { only: [...] })` with `start` and `stop`. Alternatively *live props*
  updated by broadcast events.
- Tests of partial reloads are documented.

The documentation's examples are in React; the Vue API of `usePoll` and `<Deferred>` is not shown.
→ `inertia.md` § Deferred props, § Load when visible, § Lazy and other props, § Polling, § Live props, § Testing partial reloads.

## 14. Healthcheck — partial

`/up` (the `Health` option in `laravel.Routes`) answers 200 before any middleware and **does not
check the DB**. A `/healthz` route that checks the DB is not documented as a feature, but it
is an ordinary route. It has to be registered among the `Bare` routes (no session or CSRF) and runs a query
with `db.Select`/`db.Exec`, or `db.From(r).Pool()` for a `*sql.DB`. Connections are opened on first
use, so startup does not check the DB.
→ `routing.md` § The health route, § The default route files (`Bare` routes); `deployment.md` § Health checks; `database.md` § Defining more connections, § Using database/sql directly.
