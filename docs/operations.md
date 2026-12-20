# Operations

Recurring operations on a production instance. The first deploy and the Coolify details are in
[`deploy.md`](deploy.md); the decisions in [`architecture.md`](architecture.md).

In the commands, `$DB` is the container of the database resource (the resource's UUID, `docker ps` shows it),
`$WEB`, `$WORKER` and `$INGEST` the containers of the three services of the Compose resource.

## Updating Ronda

1. Push to `main`: the `ci` workflow runs the tests and publishes the image tagged with the commit sha and
   `latest` (`ghcr.io/<owner>/ronda`).
2. If the release has migrations, check that the nightly backup is recent (database resource →
   Backups) or press **Backup Now**.
3. Start the **deploy** workflow by hand (Actions → deploy → Run workflow, on `main`): it calls the Coolify webhook, which pulls
   `RONDA_IMAGE` and recreates the services. `web` and `worker` run the new migrations at startup, only
   once even if they start together.
4. Check: the three services `healthy` in Coolify; the dashboard footer (after login) shows the new
   sha; the first log line of each service has the version.

Migrations are additive only: they add tables and columns, never drop or rename them in the
same release as the code that stops using them. This is what makes rollback possible.

## Rollback

1. In the `ronda` package on GitHub (or in the history of `main`) find the sha of the previous image.
2. In the Compose resource set `RONDA_IMAGE=ghcr.io/<owner>/ronda:<sha>` and do **Redeploy**.
3. The old code runs on the new schema: migrations are not undone, and those already run
   stay. It works because releases only add; if a release had dropped or renamed
   something, rolling back the code would not be enough and restoring a backup (below) would be needed,
   losing the data received since.
4. To go forward again: `RONDA_IMAGE=…:latest` (or the new sha) and Redeploy.

Going back to an image from before 4D (assignments, project webhooks, personal mails), the old
code ignores the new columns: user activities still in the outbox match none of its rules'
triggers and are discarded, personal mails still queued fail ("the channel was
deleted"), and project webhooks show up among the organization's channels until you go forward again.

Going back to an image from before the mail settings of Admin → Mail, with `MAIL_MAILER` empty: the old
code finds no mailer and mails fail. Set `MAIL_MAILER` (and the `MAIL_*` variables of the provider) in the
resource for as long as the old image runs; the settings saved in the dashboard stay in the database.

Going back to an image from before 4E (MCP server), `/mcp` answers `404`: keys and their
log stay in the database, unused; history rows written via API key show the action
without "via API key" or the note.

## Mail

Mail is configured in **Admin → Mail**, unless the environment sets `MAIL_MAILER` (or `MAIL_HOST`
alone, read as SMTP): then the page is read only and says so. **Send a test mail** works in both cases
and shows the provider's error. The settings are encrypted with `APP_KEY`: after changing it the page
asks for the provider's fields again.

To move an installation from the environment to the page: paste the current `deploy/compose.yml` into the
Compose resource (the old one requires `MAIL_FROM_ADDRESS` and defaults `MAIL_MAILER` to `smtp`), remove
`MAIL_MAILER`, `MAIL_HOST`, `MAIL_USERNAME`, `MAIL_PASSWORD`, `MAIL_FROM_ADDRESS` and `MAIL_FROM_NAME`
from its variables, Redeploy, then configure the provider in Admin → Mail and send the test. Until you
save it, mails go to the log: do it right after the redeploy.

## API keys and MCP server

- **Emergency revocation of a key** (lost, ended up in a repository, a client doing strange things): the
  owner revokes it from Settings → API keys, the instance admin from `/admin/api-keys`; the revocation applies
  from the next request. If the dashboard is not reachable, from the key itself:

  ```sh
  docker exec -it $DB psql -U postgres -d ronda   # then, pasting the key in place of <key>:
  update api_keys set revoked_at = now() where token_hash = encode(sha256('<key>'::bytea), 'hex');
  ```

  All of a user's keys: `update api_keys set revoked_at = now() where revoked_at is null and
  user_id = (select id from users where email = '<email>');`. To close the MCP server to everyone, revoke
  all keys: `update api_keys set revoked_at = now() where revoked_at is null;` (the dashboard
  keeps working).
- **Call log**: everyone sees the last 100 calls of their keys in Settings → API keys →
  Activity; the worker keeps 30 days (`api.prune`). For one key, with the outcome of each call
  (`ok`, `error` for wrong input or not found, `denied` for permission, `limited` for rate limit):

  ```sh
  docker exec $DB psql -U postgres -d ronda -c "select c.ts, c.tool, c.outcome, c.duration_ms, p.slug
    from api_key_calls c left join projects p on p.id = c.project_id
    where c.api_key_id = (select id from api_keys where name = '<name>' and user_id = (select id from users where email = '<email>'))
    order by c.ts desc limit 50"
  ```

  Changes to issues made via a key are in the issue's history ("via API key <name>", with
  the note); requests without a valid key have no rows (there is no key): the in-memory per-IP
  limit counts them, and the `401`s are in the `web` logs.

## Updating the database

The `timescale/timescaledb-ha` image is pinned by tag and digest. For a TimescaleDB update
(a patch or minor version, same Postgres):

1. Backup (**Backup Now**) and a restore test of the backup (below) if the update is minor.
2. Change the image of the database resource and restart it.
3. Update the extensions, as superuser, with a new connection (`-X`: no `.psqlrc`; `ALTER
   EXTENSION timescaledb UPDATE` must be the first command of the session):

   ```sh
   docker exec $DB psql -X -U postgres -d ronda -c "alter extension timescaledb update"
   docker exec $DB psql -X -U postgres -d ronda -c "alter extension timescaledb_toolkit update"
   docker exec $DB psql -U postgres -d ronda -Atc "select extname, extversion from pg_extension"
   ```

4. Restart the Compose resource. A major Postgres version change (17 → 18) is another matter:
   dump and restore into a new resource, to be planned separately.

## Backup and restore

Backups are the scheduled ones of the Coolify database resource (every night, to S3; configuration
in [`deploy.md`](deploy.md), Backup and restore). Every so often, and after every database update:

- check in the Backups tab that the latest is `success` and has a plausible size;
- **test a restore** into `ronda_restored` with the procedure in `deploy.md` (steps 1–6), without putting it
  in use, then drop `ronda_restored`.

A real restore follows the same procedure up to step 7, which swaps the database names. Events
received between the backup and the restore are lost.

## Retention, Storage and Usage

**Retention** (admin area, `/admin/retention`, instance admin only): days per data type,
for the whole instance.

| Data | Default | Limits |
|---|---|---|
| Span | 7 | 1–30 |
| Events and sessions, transactions, logs, check-ins, per-minute aggregates | 30 | 7–90 |
| Hourly aggregates | 395 | 30–400 |
| Daily aggregates | 395 | 90–800 |

- Each aggregate level lasts at least as long as the one below it.
- **Lengthening it** deletes nothing and applies to the policies immediately; data already deleted does not come back.
- **Shortening it** asks for the password and first shows how much the next run of the
  policies (within a day) will delete: the estimate comes from the size of the chunks beyond the new limit. It cannot
  be undone.
- There is no per-project retention: to free up space from a single project, delete the project.

**Storage** (`/admin/storage`): space of each hypertable and aggregate (total, compressed, uncompressed,
ratio, chunks and period covered) and of the database. To be checked once a week:

- the **uncompressed** size of a hypertable should be roughly one day of data: if it grows, the
  compression is not running (below, jobs);
- the **period covered** by a hypertable must not exceed its retention by more than a day: if
  it does, the retention is not running;
- the database's space against the server's disk: at the current growth, how many days are left.

**Usage** (Settings → Usage of each project): items stored and discarded, by reason and source. A warning
at the top says that in the last 24 hours ingest discarded data because of the per-minute limit (`rate_limited`:
raise the category's limit in the project settings, or lower the app's sampling) or
because of timestamps that are too old (`too_old`: the host's clock or an offline queue flushed late).

## When something goes wrong

| Symptom | Where to look | What to do |
|---|---|---|
| `ingest` `unhealthy` | ingest logs; `/healthz` is `503` before schema and keys are loaded and after a failed write | database unreachable or wrong `ronda_ingest` password (`RONDA_DATABASE_URL`); `schema not ready, missing or not granted: …` means a migration not run or a missing `GRANT` |
| `web` or `worker` `unhealthy` at first startup | the service's logs | `the timescaledb_toolkit extension is missing`: run `db-setup.sql`; a migration error: read which one and stop before retrying |
| `worker` `unhealthy` after hours | worker logs | the ticks' heartbeat is older than 2 minutes: the process is stuck or the database is not responding; restarting the service gets it going again |
| SDKs receiving `429` | the project's Usage | the category's per-minute limit is too low: raise it in the project settings |
| SDKs receiving `503` | ingest logs, `/metrics` | buffer full or slow database: look at the database load and the jobs (below). A project that on its own takes three quarters of the buffer gets the `503`s itself, the others carry on: if it is a real project with spikes, raise `RONDA_BUFFER_ROWS` |
| Lost events (`ronda_ingest_events_dropped_total` > 0) | ingest logs, `dropping batch after retries` | the database was unreachable for longer than the retries: look at the database logs for that interval |
| `dropping rows the database refused` in the ingest logs | the project and the error on the same line | the database refused the rows of an envelope (an oversized value, a project just deleted): only that envelope is lost. Repeated for the same project, look at what its SDK sends |
| A user cannot log in: "Too many login attempts" | — | 20 failed logins in an hour for that email, from any address (the browser from which they already logged in with that email does not count them: have them use that one), or 30 a minute from their address: wait, or look for whoever is trying their password |
| Everyone gets "Too many login attempts", the HSTS header is missing, the keys' IPs are all the same | `docker inspect coolify-proxy -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}'` | the Coolify proxy's IP has changed (a Coolify update recreates it): update `RONDA_WEB_TRUSTED_PROXIES` and `RONDA_INGEST_TRUSTED_PROXIES` and Redeploy |
| A user does not receive assignment or status change mails | deliveries with `user_id` (`select status, last_error from alert_deliveries where user_id = <id> order by id desc limit 5`) | their preferences (Account → Notifications), the organization's muting, or they are no longer a member: `last_error` says so. Whoever performs the action never receives their own |
| A project webhook receives nothing | Project settings → Notifications, latest deliveries | as for channels: `last_error`, "Send test notification"; the chosen events decide what it receives, "new issue" always |
| Empty or stuck charts, full lists | aggregate jobs (below) | a failing refresh: the message is in `job_errors` |
| No alerts | the organization's Alerts and the project's rule; `failed` deliveries | the delivery's `last_error` says why (URL refused, SMTP, webhook 4xx); "Send test notification" tests the channel |
| Monitor always `unknown` | worker | without a worker the states are not computed |
| An MCP client receives `401` | Settings → API keys: the key is revoked or expired | a new key; with Claude Code, `claude mcp remove ronda` and the command from the dialog. If the client asks for an OAuth login, the `Authorization` header is not getting through: check the configuration (`docs/mcp.md`) |
| An MCP client receives `429` | `web` logs, the key's log | 120 calls a minute per key, 20 writes; 20 failed attempts a minute per IP: a client in a loop, or an untrusted proxy (`RONDA_WEB_TRUSTED_PROXIES`) that makes everyone look like the same IP |
| Disk filling up | Storage | compression or retention stalled (jobs), or a project sending more than expected (Usage) |

**TimescaleDB jobs** (aggregate refresh, compression, retention):

```sh
docker exec $DB psql -U postgres -d ronda -c "select j.proc_name, j.hypertable_name, s.last_run_status, s.last_successful_finish, s.total_failures
  from timescaledb_information.jobs j join timescaledb_information.job_stats s using (job_id)
  where s.last_run_status <> 'Success' or s.total_failures > 0 order by 1, 2"
docker exec $DB psql -U postgres -d ronda -c "select job_id, proc_name, finish_time, err_message from timescaledb_information.job_errors order by finish_time desc limit 10"
```

A row in the first query is a failing job; the second says why.

**Logs:** JSON on stdout, in Coolify (Logs of each service) or with `docker logs`. The first line of
each process has the version.

## Console commands

From the `web` container (same binary for `worker`):

```sh
# Organization, project and DSN key, with the same code as the UI (--owner for a new organization)
docker exec $WEB ronda-web ronda:project:create --org=Acme --owner=tu@example.com --project=Shop --platform=laravel [--origins=https://app.example.com]

# Merge issues of a project: they end up in the oldest one
docker exec $WEB ronda-web ronda:issues:merge --project=<id> --issues=<id>,<id>

# One round of monitor evaluation, outbox and alert deliveries, right away
docker exec $WORKER ronda-web ronda:alerts:run

# Migration status
docker exec $WEB ronda-web migrate:status

# Failed queue jobs (mails, project deletion) and retrying them
docker exec $WORKER ronda-web queue:failed
docker exec $WORKER ronda-web queue:retry all
```

From the database:

```sh
# Projects with the most span groups (cap RONDA_MAX_SPAN_GROUPS)
docker exec $DB psql -U postgres -d ronda -Atc "select project_id, count(*) from span_groups group by 1 order by 2 desc limit 5"

# ronda_ingest password (the same goes into RONDA_DATABASE_URL, then restart ingest)
docker exec $DB psql -U postgres -d ronda -c "alter role ronda_ingest login password '<new-password>'"
```

**Users:** Users (`/admin/users`) lists the accounts with organizations, last sign-in and 2FA. A
user gets in only by invitation to an organization; to remove them, remove them from the organizations.
