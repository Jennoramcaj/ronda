# Deploying Ronda on Coolify

A guide to follow in order: the short sequence is the first section, the details follow. The decisions behind each step are in
[`docs/architecture.md`](architecture.md#deploying-on-coolify); everything that can be tried without
Coolify has been tried locally with `deploy/compose.local.yml` and `deploy/restore-test.sh`. What
depends on Coolify is marked with **Verify** and listed at the end.

Three services in one Docker Compose resource, with the same image:

| Service | Command | Network |
|---|---|---|
| `ingest` | `ronda-ingest` | public domain over HTTPS through the Coolify proxy |
| `web` | `ronda-web ronda:web` | public domain over HTTPS through the Coolify proxy: the dashboard and the MCP server on `/mcp` |
| `worker` | `ronda-web ronda:worker` | no port |

The database is a separate Coolify resource. Everything is public, behind the Coolify proxy: no
VPN, no port published on the host.

## The first deploy, in order

The complete sequence; each step points to the section with the details. The order matters: the Compose
resource pulls an image that the CI must already have published, and the deploy variables in the CI
exist only after the resource.

1. **GitHub: repository and image.**
   - The repository on GitHub, this one or your fork (`git@github.com:<owner>/ronda.git`). The `ci` workflow
     (`.github/workflows/ci.yml`) runs on GitHub's runners on every push: tests with TimescaleDB,
     govulncheck, frontend checks, `npm audit`, and on a push the image
     `ghcr.io/<owner>/ronda:<sha>` plus `:latest` on `main`, in the GitHub Container Registry with the
     workflow's `GITHUB_TOKEN` (no secrets to configure).
   - Wait for the workflow to go green in Actions. The `ronda` package (profile → Packages) is linked to the
     repository; a package is private when first published, and a private one needs the read token of step 2.
2. **GitHub: read token** for the server, if the package is private: a personal access token (classic) with only the
   `read:packages` scope, and the server's login to `ghcr.io` ([1. Requirements](#1-requirements)).
3. **Coolify: database resource** with the pinned image, `PGDATA` and `--user root`, the memory, the
   setup with `deploy/db-setup.sql` and the persistence test ([2. Database resource](#2-database-resource)).
4. **Coolify: Compose resource** with `deploy/compose.yml`, "Connect To Predefined Network", the
   variables from `deploy/ronda.env.example` and the domains of the dashboard and of ingest
   ([3. Compose resource](#3-compose-resource)). On first start `web` and `worker` run the migrations;
   `ingest` waits for step 6.
5. **Public dashboard and first user:** as soon as `web` is `healthy`, check the domain and register the
   first user, who becomes the instance admin, with the setup link that `web` writes to its log
   ([4. Public dashboard](#4-public-dashboard)).
6. **First start:** `ronda_ingest` password and restart of `ingest`, organization, 2FA, mail
   provider and test mail ([5. First start](#5-first-start)).
7. **Trusted proxies:** narrow `RONDA_INGEST_TRUSTED_PROXIES` and `RONDA_WEB_TRUSTED_PROXIES` to the IP of the
   Coolify proxy (step 3.5), then Redeploy.
8. **Smoke test** with the sandbox ([6. Smoke test](#6-smoke-test)) and **monitoring** with Uptime Kuma
   ([7. Monitoring](#7-monitoring)).
9. **Backup** to S3 and a restore test of the first backup ([8. Backup and restore](#8-backup-and-restore)).
10. **GitHub: deploy secrets** in the `production` environment (Settings → Environments → New
    environment `production`; if you want, "Required reviewers" and "Deployment branches: main"):
    `COOLIFY_WEBHOOK` (Coolify → Compose resource → Webhooks; an `https` URL) and `COOLIFY_TOKEN` (Coolify
    → Keys & Tokens → API tokens, deploy permission). Try the manual **deploy** workflow (Actions →
    deploy → Run workflow, on `main`) ([9. Updates and rollback](#9-updates-and-rollback)).
11. **Projects and SDKs:** limits, SDKs, retention, disk space ([9b](#9b-projects-sdks-and-disk-space)), then the apps,
    one at a time ([10. Migrating from GlitchTip](#10-migrating-from-glitchtip)).
12. **To verify on Coolify:** the list [at the end](#to-verify-on-coolify), during the steps above.
13. **The gates**, in order: [`docs/gates.md`](gates.md).

The recurring operations after the first deploy (updates, rollbacks, backups, retention, what to
look at when something goes wrong) are in [`docs/operations.md`](operations.md).

## 1. Requirements

- A server connected to Coolify (v4), with at least 2 GB of RAM: 1 GB for the database, the rest for the services.
- The repository on GitHub with the `ci` workflow green on `main` (the image `ghcr.io/<owner>/ronda`).
- A **personal access token (classic)** with only the `read:packages` scope (GitHub → Settings →
  Developer settings → Personal access tokens → Tokens (classic); fine-grained tokens cannot read the
  Container Registry), with an expiry to remember. On the server, as the user that runs Docker for
  Coolify:

  ```sh
  docker login ghcr.io -u <github-user> --password-stdin   # paste the token, then Ctrl-D
  ```

  **Verify** that Coolify uses these credentials to pull the image (otherwise add them in
  Coolify, if the version has a section for private registries).
- Two domains with a DNS record pointing to the server: one for the dashboard (e.g. `ronda.example.com`, which
  also serves the MCP server on `/mcp`) and one for ingest (e.g. `ingest.example.com`, the host of the DSNs).
- An account with a mail provider (resets, invitations, alerts): SMTP, Amazon SES, Cloudflare Email Service,
  Mailgun, Postmark, Mailjet or Resend, with the sending domain verified; and an S3 bucket for backups.

## 2. Database resource

1. **New Resource → Databases → PostgreSQL.** In the configuration:
   - **Image**: `timescale/timescaledb-ha:pg17.12-ts2.32.3-r638.1@sha256:92e315f96bfcaa0cf2a9d59040c92529fb7960d457a6485b6e9df7b45a72de14` (tag and digest pinned: change them only with a
     planned upgrade, after a backup; if Coolify does not accept the form with `@sha256:`, set only the
     tag and compare the digest with `docker image inspect --format '{{index .RepoDigests 0}}'`);
   - **Username** `postgres` (superuser), a long random **Password**, **Initial Database** `ronda`;
   - no published port, **Make it publicly available** off.
2. **Volume and user.** Coolify mounts the volume on `/var/lib/postgresql/data`. The image, however, keeps the
   data in `/home/postgres/pgdata/data`, outside the volume: with the default configuration the data
   would end up in the container and be lost at the first re-creation (tried locally). And the image
   runs as `postgres` (uid 1000), which cannot write to the freshly created volume, owned by
   `root` (tried locally: Postgres does not start). So:
   - variable `PGDATA=/var/lib/postgresql/data/pgdata` (in the resource's Environment Variables section,
     if there is one, or in **Custom Docker Options** with `--env PGDATA=/var/lib/postgresql/data/pgdata`);
   - in **Custom Docker Options** add `--user root`: the image's entrypoint creates `PGDATA` for
     `postgres` and starts the server as `postgres`, not as `root`.

   **Tried on Coolify 4.7:** the `PGDATA` variable gets through, but `--user root` in the Custom Docker Options
   is ignored (the container runs as `postgres` and the log says `mkdir: cannot create directory
   '/var/lib/postgresql/data/pgdata': Permission denied`). So use the fallback image
   `deploy/db.Dockerfile` (same image, with the volume folder already owned by `postgres` and `PGDATA`
   set): the manual **db-image** workflow (Actions → db-image → Run workflow) publishes it as
   `ghcr.io/<owner>/ronda-db:pg17.12-ts2.32.3`, with the same visibility as the other one and pulled with the same
   server login. Set it as the resource's **Image**, without the options above.
3. **Memory.** In the resource limits set 1 GB (or 512 MB on a small server) and in **Custom
   PostgreSQL Configuration**:

   ```ini
   # Coolify mounts this file in place of the image's postgresql.conf: without the first two lines
   # Postgres listens only on the socket and TimescaleDB is not loaded (tried on Coolify 4.7.12: the
   # image's init fails with `extension "timescaledb" must be preloaded`). Set it before the first start.
   listen_addresses = '*'
   shared_preload_libraries = 'timescaledb'
   # 1 GB (in parentheses: 512 MB)
   shared_buffers = 256MB            # (128MB)
   effective_cache_size = 768MB      # (384MB)
   work_mem = 4MB                    # (2MB)
   maintenance_work_mem = 64MB       # (32MB)
   max_connections = 50
   max_worker_processes = 16
   timescaledb.max_background_workers = 8
   ```

   The connections are used by `web`, `worker` (their pools) and `ingest` (at most 4).
4. **Start** the resource and note the container name (the resource's UUID): it is also the hostname the
   Compose reaches it by.
5. **Setup, once.** Copy `deploy/db-setup.sql` to the server and, with a new password for the owner
   (read without echo, so it does not stay in the shell history):

   ```sh
   DB=<database-container>
   read -rs RONDA_PASSWORD   # the ronda password, then Enter
   docker exec -i $DB psql -U postgres -d ronda -v ronda_password="$RONDA_PASSWORD" -f - < db-setup.sql
   unset RONDA_PASSWORD
   ```

   It creates the `timescaledb` and `timescaledb_toolkit` extensions, the `ronda` role (owner of the database,
   `LOGIN`, neither superuser nor `CREATEROLE`) and the `ronda_ingest` role (`NOLOGIN` until the first start).
   It can be run again.
6. **Persistence test, right away:**

   ```sh
   docker exec $DB psql -U postgres -d ronda -Atc "show data_directory"   # /var/lib/postgresql/data/pgdata
   docker exec $DB psql -U postgres -d ronda -c "create table persistence_check(x int); insert into persistence_check values (1)"
   ```

   Then **Restart** the resource, and also **Redeploy** it (which re-creates the container), and after each one:

   ```sh
   DB=<new-name-if-it-changes>
   docker exec $DB psql -U postgres -d ronda -Atc "select count(*) from persistence_check"   # 1
   docker exec $DB psql -U postgres -d ronda -c "drop table persistence_check"
   ```

   If the table disappears, the data is not in the volume: do not go any further.

## 3. Compose resource

1. **New Resource → Docker Compose Empty** and paste `deploy/compose.yml` (or **Public/Private
   Repository** with the **Docker Compose** build pack and path `/deploy/compose.yml`: the Compose uses only
   `image`, so Coolify builds nothing).
2. In the resource settings turn on **Connect To Predefined Network**: the services reach the
   database by its container's hostname.
3. **Environment Variables**: copy all the variables from `deploy/ronda.env.example` with the real values:
   - `RONDA_IMAGE=ghcr.io/<owner>/ronda:latest`;
   - `APP_KEY`, generated once and kept safe (changing it makes the 2FA secrets and the alert
     channels unreadable):

     ```sh
     docker run --rm ghcr.io/<owner>/ronda:latest ronda-web key:generate --show
     ```

   - `DATABASE_URL` with `ronda` and `RONDA_DATABASE_URL` with `ronda_ingest`, both pointing to
     `<database-container>:5432/ronda`;
   - `APP_URL=https://ronda.example.com` (without a trailing `/`); `RONDA_INGEST_URL=https://ingest.example.com`;
   - `RONDA_INGEST_TRUSTED_PROXIES` and `RONDA_WEB_TRUSTED_PROXIES`, required: on first start set
     the subnet from step 5 temporarily, then narrow it.
4. **Public domains**: in the `web` service set the domain `https://ronda.example.com`
   (`SERVICE_FQDN_WEB_8080` tells Coolify the port 8080), the same as `APP_URL`, the only host
   `web` answers to in production; in the `ingest` service the domain `https://ingest.example.com`
   (`SERVICE_FQDN_INGEST_8090`, port 8090). `worker` stays without a domain. If Coolify does not read the port
   from the variable, write it in the domain: `https://ronda.example.com:8080` and
   `https://ingest.example.com:8090` (Coolify routes to that port and publishes the domain on 443).
5. **Trusted proxies**, for both services only the Coolify proxy (without them, every browser shares a
   single per-IP limit in ingest, and every user a single limit for logins and for failed attempts on `/mcp`
   in web). On first start the subnet of the Coolify network, then (sequence, step 7) the IP of the proxy
   container as `/32`, so no other container on the Coolify network can pose as a client:

   ```sh
   docker network inspect coolify -f '{{range .IPAM.Config}}{{.Subnet}}{{end}}'                  # first start
   docker inspect coolify-proxy -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}'   # then: the IP on the coolify network, as /32
   ```

   **Tried on Coolify 4.7.12:** Traefik reaches the services from the resource's own network
   (`traefik.docker.network` is the resource's UUID), not from `coolify`: the proxy's IP to trust is
   the one on that network, from the start (`docker inspect coolify-proxy -f '{{(index .NetworkSettings.Networks "<resource-uuid>").IPAddress}}'`).

   The proxy's IP can change when Coolify re-creates it (one of its updates): the dashboard then no
   longer sees the clients' IPs, everyone shares the login limits and the HSTS header is missing. Check it again
   after every Coolify update (`docs/operations.md`).

6. The first start of `ingest` waits for step 5 (`ronda_ingest` password): until it manages to
   connect it stays `unhealthy` and retries on its own.

## 4. Public dashboard

`web` publishes no ports on the host: only the Coolify proxy reaches it, from the domain of step 3.4.
As soon as `web` is `healthy`, from your computer:

```sh
curl -s https://ronda.example.com/healthz                                   # {"status":"ok"}
curl -sI https://ronda.example.com/login | grep -i strict-transport-security  # HSTS: the proxy is trusted
```

Then **register the first user**, who becomes the instance admin: open
`https://ronda.example.com/register`. In production the page asks for the setup link: `web` writes it
to its log (Coolify → `web` service → Logs, the `registration is open` line, with the URL
`https://ronda.example.com/register?token=…`) and it changes on every restart. Open it and create the account: whoever
does not have the log cannot register, even if they get there before you. After the first user, registration is
closed and people get in only by invitation.

The dashboard is on the internet: login and the 2FA challenge have limits per IP (30 failed logins a minute, per /64
in IPv6), per email (20 an hour: the browser that has already logged in with that email does not count towards it, so someone who
knows the email cannot lock you out) and per user; password resets 3 an hour per email; sessions
expire after 7 days without requests. Turn on **2FA** (step 5.4) for the admin and ask it of the people you
invite.

No CDN in proxy mode in front of the domains (for example Cloudflare's orange cloud): the Coolify
proxy would see the CDN's IPs, and all the clients would share the per-IP limits. DNS only.

The Coolify proxy passes `X-Forwarded-For` and `X-Forwarded-Proto`: with the right `RONDA_WEB_TRUSTED_PROXIES`
the dashboard sees HTTPS (`Secure` cookies, HSTS) and the client's IP for the rate limits. The running
version can be read in the dashboard footer, after login, and in the first log line of `web`
(`ronda starting`); `/healthz`, which is public, does not show it.

## 5. First start

1. When `web` and `worker` are `healthy`, the migrations have run (only once, even if they
   start together) and `ronda_ingest` has its permissions. Give it login and a password, in an interactive
   session (`\password` asks for the password without echo and does not write it to the logs):

   ```sh
   docker exec $DB psql -U postgres -d ronda -c "alter role ronda_ingest login"
   docker exec -it $DB psql -U postgres -d ronda -c '\password ronda_ingest'
   ```

   The same password goes into `RONDA_DATABASE_URL`. Restart `ingest` and wait for `healthy`.
2. You registered the first user in step 4 (if you have not, do it now from
   `https://ronda.example.com/register`).
3. After registration the dashboard asks for the first **organization**: create it.
4. Turn on **2FA** from the account menu (Two-factor authentication → Set up): it asks for the password,
   then the code from the app; keep the recovery codes.
5. **Mail:** in **Admin → Mail** choose the provider, the sender (an address of the verified domain) and its
   credentials, save (it asks for the password) and press **Send a test mail**: it must arrive. Until then the
   dashboard shows a warning and mails go only to `web`'s log. The SMTP server typed there must be public
   and encrypted; for a relay on the server's own network set `MAIL_MAILER=smtp` and the `MAIL_*`
   variables of `deploy/ronda.env.example` in the resource instead, which locks the page.
6. In **Alert channels** there is the "Owners and admins" channel: press **Send test notification**, the mail
   must arrive.

## 6. Smoke test

1. Create a project (Laravel) from the dashboard and copy the DSN, `https://<key>@ingest.example.com/<id>`.
   Ingest reloads the keys every 30 seconds: wait half a minute before sending.
2. From your machine, with the repository's sandbox (Docker; the Laravel app with MySQL and Postgres, jobs,
   commands, scheduler and logs):

   ```sh
   SANDBOX_DSN=https://<key>@ingest.example.com/<id> tools/sandbox/capture-laravel.sh
   ```

   For a frontend, a JavaScript project with the origin `http://127.0.0.1:4173` among the allowed ones and
   the Vue sandbox (Playwright; `SANDBOX_LARAVEL_DSN` sends the Laravel part to the Laravel project, for a
   distributed trace across the two projects):

   ```sh
   cd tools/sandbox && SANDBOX_DSN=https://<js-key>@ingest.example.com/<id-js> \
     SANDBOX_LARAVEL_DSN=https://<key>@ingest.example.com/<id> node capture-vue.mjs
   ```

3. Check: the issues on the project page; the alert mail (within 20 seconds, the digest of the
   new issues); and

   ```sh
   curl -s https://ingest.example.com/metrics | grep -v '^#'   # events_written > 0, dropped 0
   ```

4. Resolve an issue and run the sandbox again: the regression mail must arrive.

## 7. Monitoring

With Uptime Kuma, from anywhere (all the URLs are public):

| Monitor | Type | URL | Alarm |
|---|---|---|---|
| Ingest | HTTP(s) | `https://ingest.example.com/healthz` | not 200: ingest down or database unreachable |
| Dashboard and MCP server | HTTP(s) | `https://ronda.example.com/healthz` | not 200: web down or database unreachable |
| Lost events | HTTP(s) - Keyword | `https://ingest.example.com/metrics`, keyword `ronda_ingest_events_dropped_total 0` | the keyword is missing: ingest has lost events |

Interval 60 seconds. Notes:

- Ingest's `/healthz` reports the database only after a failed write (without traffic it does not
  query it); this is why the dashboard monitor is needed too, which queries the database on every
  check.
- The `/metrics` counters restart from zero when ingest restarts: an event lost before a
  restart stays in the logs (`dropping batch after retries`, or `dropping rows the database refused` for
  the rows the database refuses). `/metrics` is public and contains only five counters (rows
  written and lost): they reveal the traffic volume, nothing else.
- The worker has no ports: its status is the container's healthcheck (tick heartbeat older than
  2 minutes → `unhealthy`), visible in Coolify.

- The **Usage** page of each project (Settings → Usage) says what arrived and what was lost
  before reaching the database: the items saved per category and those dropped, by reason and source
  (the SDKs with their client reports, or ingest: `rate_limited`, `too_old`, …), with a warning at the top if
  in the last 24 hours ingest has dropped data because of the per-minute limit or because of timestamps that were too old.
  `/metrics` counts the batches lost after acceptance; Usage the intentional drops, before.

**Phase 1 gate:** two weeks without lost events, with the "Lost events" monitor always green;
what to look at every day is in [`docs/gates.md`](gates.md).

## 8. Backup and restore

The database is backed up with the scheduled backups of the Coolify database resource, to an S3 storage.
TimescaleDB wants the restore to be wrapped between `timescaledb_pre_restore()` and
`timescaledb_post_restore()`: Coolify does not do this on its own, so the restore is done by hand, with the
commands below. `deploy/restore-test.sh` tests the same procedure locally.

### Configuring backups

1. Prepare a dedicated bucket: a dump contains password hashes, emails, sessions, alert channels
   and all the telemetry. The bucket is private (**Block Public Access**), encrypted server-side, with
   versioning (or object lock), and the access key is valid only for that bucket, with read and write but
   no delete: a stolen key does not empty the backups. `APP_KEY` is not in the bucket: keep it
   elsewhere (a password manager), because without it the encrypted secrets of a backup are unreadable.
2. In Coolify, **Settings → S3 Storages → Add**: endpoint, bucket, region, access key and secret of the
   bucket. Press **Validate Connection**.
3. In the database resource, **Backups → Add** tab:
   - **Frequency**: `0 3 * * *` (every night at 3);
   - **Databases to backup**: `ronda` (a specific database, not "All": Coolify then uses
     `pg_dump --format=custom`, which is restored with `pg_restore`);
   - **Save to S3** on, with the storage from point 1;
   - **Number of backups to keep**: 14 locally and 30 on S3 (data older than 30 days has already
     been deleted by the TimescaleDB retention).
4. Press **Backup Now** and check in the list that the backup is `success` and has a plausible
   size.
5. **Test the restore of the first backup right away** (below, into a `ronda_restored` database) and check
   that the `GRANT`s of `ronda_ingest` are there (step 6 of the restore). If they are missing, Coolify runs
   `pg_dump` with `--no-acl --no-owner`: in that case stop, because a restore would lose the
   permissions of `ronda_ingest` and the ownership of the tables by `ronda`, and the backup has to be done another
   way (see "To verify on Coolify").

### Restoring a backup

Always restore into a new database (`ronda_restored`), check it, and only then swap the
names: the database in use stays intact until the restore is verified.

1. **Download the backup** into a folder readable only by you. From the Backups tab copy the path
   of the file on S3, then on the server:

   ```sh
   umask 077; RESTORE=$(mktemp -d)
   aws s3 cp s3://<bucket>/<path>/pg-dump-ronda-<date>.dmp $RESTORE/ronda.dmp \
     --endpoint-url <endpoint>
   ```

   (or download it from the S3 storage console, or take the latest local backup from the path that
   Coolify shows in the same tab).

2. **Copy it into the database container** (the name is the resource's UUID, `docker ps` shows it):

   ```sh
   DB=<database-container>
   docker cp $RESTORE/ronda.dmp $DB:/tmp/ronda.dmp
   docker exec -u root $DB chmod 600 /tmp/ronda.dmp
   ```

3. **Create the target database and prepare TimescaleDB** (as superuser):

   ```sh
   docker exec -i $DB psql -U postgres -v ON_ERROR_STOP=1 <<'SQL'
   drop database if exists ronda_restored with (force);
   create database ronda_restored owner ronda;
   \c ronda_restored
   create extension if not exists timescaledb;
   select timescaledb_pre_restore();
   SQL
   ```

4. **Restore:**

   ```sh
   docker exec $DB pg_restore -U postgres -d ronda_restored --exit-on-error /tmp/ronda.dmp
   ```

   The `pg_dump`/`pg_restore` warnings about the circular constraints of `continuous_agg` are normal for
   TimescaleDB. The restore must be done as superuser: TimescaleDB does not let the `ronda` role re-create
   the chunks (tried: `permission denied for schema _timescaledb_internal`). The dump's functions and indexes
   therefore run as superuser: after a suspected compromise of the dashboard, restore a
   backup from before it.

5. **Close the restore and give back the permissions on the database**, which a content-only dump does not carry:

   ```sh
   docker exec -i $DB psql -U postgres -d ronda_restored -v ON_ERROR_STOP=1 <<'SQL'
   select timescaledb_post_restore();
   grant connect, temporary on database ronda_restored to ronda_ingest;
   SQL
   ```

6. **Check** (the same checks as `deploy/restore-test.sh`):

   ```sh
   docker exec -i $DB psql -U postgres -d ronda_restored -At <<'SQL'
   select hypertable_name, compression_enabled from timescaledb_information.hypertables;
   select proc_name, hypertable_name, next_start from timescaledb_information.jobs where hypertable_name is not null;
   select count(*) from information_schema.column_privileges where grantee = 'ronda_ingest';
   select pg_get_userbyid(relowner), count(*) from pg_class where relnamespace = 'public'::regnamespace group by 1;
   select (select count(*) from events) as events, (select count(*) from issues) as issues, (select count(*) from users) as users;
   SQL
   ```

   There must be 8 hypertables (all with compression except `client_outcomes`), 60 jobs (for each
   hypertable compression and retention, for each of the 15 aggregates refresh, compression and retention,
   plus the retention of `client_outcomes`) with a `next_start`, about 220 column permissions for
   `ronda_ingest`, all the tables owned by `ronda`, and plausible counts.

7. **Put the restored database into use.** Stop the Ronda Compose resource (Stop), then:

   ```sh
   docker exec -i $DB psql -U postgres -v ON_ERROR_STOP=1 <<'SQL'
   alter database ronda rename to ronda_broken;
   alter database ronda_restored rename to ronda;
   grant connect, temporary on database ronda to ronda_ingest;
   SQL
   ```

   Restart the Compose resource (Start): `web` and `worker` run the missing migrations, if the backup
   was from an earlier version. When everything works, delete `ronda_broken` and the dump, in the
   container and on the host:

   ```sh
   docker exec $DB rm /tmp/ronda.dmp; rm -r $RESTORE
   ```

The events received between the backup and the restore are lost; the SDKs do not resend them.

### Local test

The same configuration, on this machine, with the image built here (`deploy/compose.local.yml`:
database like the Coolify resource, Mailpit, dashboard on http://localhost:18080, ingest on
127.0.0.1:18090; webhooks can reach a local receiver over http, which production refuses).
From an empty database, the same steps as sections 2 and 5:

```sh
C="docker compose -p ronda-local -f deploy/compose.yml -f deploy/compose.local.yml --env-file deploy/local.env"
cp deploy/local.env.example deploy/local.env
$C build                                                    # the ronda:local image
sed -i '' "s|^APP_KEY=$|APP_KEY=$(docker run --rm ronda:local ronda-web key:generate --show)|" deploy/local.env   # GNU sed: -i without ''
$C up -d --wait db mailpit
$C exec -T db psql -U postgres -d ronda -v ronda_password=local-ronda-password -f - < deploy/db-setup.sql
$C up -d                                                    # web and worker migrate
$C exec -T db psql -U postgres -d ronda -c "alter role ronda_ingest login password 'local-ingest-password'"
$C restart ingest
deploy/restore-test.sh
```

The passwords are those in `deploy/local.env.example`, local only. The script runs `pg_dump -Fc` on the local database, restores it into `ronda_restored` with steps 3-5,
compares counts, hypertables, compressed chunks, policies and the permissions of `ronda_ingest`, and starts an ingest
on the restored database to verify that it writes.

## 9. Updates and rollback

**Update.** Every push to `main` runs the `ci` workflow: tests, image tagged with the commit
sha and `latest`. The **deploy** workflow is manual: start it from Actions → deploy → Run workflow, on
`main`, **when the latest `ci` run on `main` is green**. It calls the Coolify webhook, which pulls
`RONDA_IMAGE` (`latest`, i.e. the latest image from `main`) and re-creates the services; `web` and `worker` run the new migrations
at startup. A **Redeploy** done from Coolify for other reasons also pulls the latest `latest`: to
pin a version, put its sha tag in `RONDA_IMAGE`. `COOLIFY_WEBHOOK` is an `https` URL (the
workflow refuses `http`, which would send the token in clear text). The Coolify API must be reachable
from GitHub's runners, hence from the internet: the token has only the deploy permission, and the secrets live
in the `production` environment, readable only by the deploy workflow on `main`. **Verify** at the first release that Coolify really pulls the new image
with the same `latest` tag (otherwise put the sha tag in `RONDA_IMAGE` at every release).

Before a release with migrations, check that the nightly backup is recent or press **Backup
Now**.

**Rollback.** Put the previous sha tag in `RONDA_IMAGE` (`ghcr.io/<owner>/ronda:<sha>`, you find it in the
`ronda` package on GitHub or in the `main` commit) and **Redeploy**. Migrations only go forward: the old
code runs on the new schema. This works when the release only added tables or columns
(the rule for every migration); if a release removed or renamed something, rolling back the code
is not enough and a restore of an earlier backup is needed (section 8), losing the data received after it.

Migrations are only additive between two releases (the chain was last rewritten before the
first deploy), and that is what makes rolling back the code possible.

## 9b. Projects, SDKs and disk space

The first deploy installs phases 1–4 together: no upgrade steps between the phases. After the first
start:

1. **Verify** the aggregates and their jobs:

   ```sh
   docker exec $DB psql -U postgres -d ronda -Atc "select count(*) from timescaledb_information.continuous_aggregates where view_schema = 'aggregates'"   # 15
   docker exec $DB psql -U postgres -d ronda -Atc "select j.hypertable_name, s.last_run_status, s.total_failures from timescaledb_information.jobs j join timescaledb_information.job_stats s using (job_id) where j.proc_name like 'policy_refresh%'"
   ```

   The jobs start one interval after the migrations (one minute for the per-minute refreshes, one hour for the hourly ones):
   after a few minutes they are `Success` and without failures. If `timescaledb_toolkit` is missing, `web` and `worker`
   stay `unhealthy` with `the timescaledb_toolkit extension is missing: run deploy/db-setup.sql ...`:
   run `db-setup.sql` (section 2) and restart the Compose resource.
2. **Project limits**, in each project's settings: `Errors per minute` (default 1,000),
   `Transactions per minute` (default 60,000, above the app's peak of requests per minute) and
   `Logs per minute` (default 120,000). Items over the limit are dropped and show up on the project's
   **Usage** page, with a warning. `RONDA_IP_PER_MINUTE` applies only to requests from browsers.
   `RONDA_MAX_SPAN_GROUPS` (default 20,000) caps the span groups per project: a DSN key that ends up in the
   wrong hands cannot make `span_groups` grow without end. Over the cap, new spans end up
   in "(group limit reached)" and are counted as `span_group_limit` (Usage page):

   ```sh
   docker exec $DB psql -U postgres -d ronda -Atc "select project_id, count(*) from span_groups group by 1 order by 2 desc limit 5"
   ```
3. **SDKs.**
   - Laravel: `Integration::handles($exceptions)` in `->withExceptions(...)` of `bootstrap/app.php`
     (Laravel 11+): without it, requests and jobs arrive as transactions (failed jobs included) but no
     exception becomes an issue. `SENTRY_TRACES_SAMPLE_RATE` (for example `1.0`, or less with high traffic: the counts are
     extrapolated); `SENTRY_TRACE_MISSING_ROUTES_ENABLED=true` to get the 404s without a route among the
     requests; `->sentryMonitor('<slug>')` on the scheduled commands to watch (`checkInMargin` and
     `maxRuntime` in minutes; without them, 1 and 30); `SENTRY_ENABLE_LOGS=true` and the `sentry_logs` channel in the
     stack for logs. Queued jobs arrive on their own with tracing on. The variables to copy
     are on the project page (DSN, `SENTRY_SEND_DEFAULT_PII`, `SENTRY_TRACES_SAMPLE_RATE`,
     `SENTRY_TRACE_MISSING_ROUTES_ENABLED`, `SENTRY_ENVIRONMENT`). **After every change to the `SENTRY_*` variables**
     `php artisan config:cache` is not enough: PHP-FPM (with opcache and `validate_timestamps=0`) or Octane and the
     queue workers keep the old configuration until they are reloaded, and the symptom is that
     only a few requests arrive (`config:show` from the console already reads the new one). So
     `sudo systemctl reload php8.x-fpm` (or `php artisan octane:reload`) and `php artisan queue:restart`.
   - JavaScript: `tracePropagationTargets` with the backend's domain, so the trace goes from the browser to the
     server.
4. **Worker.** The monitors' status is computed by the `monitors.evaluate` tick (every 30 s): without a worker the
   monitors stay `unknown` and no alert arrives. The worker also prunes span groups no longer
   used, once a week.
5. **Clocks.** Ingest corrects a host's clock with the envelope's `sent_at` (beyond 55 minutes
   of difference, like Relay, up to 30 days). Beyond 24 hours after the correction, events take the time of
   receipt and the rest is dropped as `too_old`, visible on the Usage page.

6. **Retention and disk space**, in the admin area (`/admin`, account menu; only for the instance
   admin, the first registered account). **Retention** sets the days per data type, for the whole
   instance (default: spans 7, events, transactions, logs, check-ins and per-minute aggregates 30, hourly
   and daily aggregates 395) and updates the TimescaleDB policies; lowering it asks for the password and shows
   how much the next run of the policies will delete (within a day). There are no environment
   variables for retention: `RONDA_EVENTS_RETENTION` no longer exists, ingest reads the value from the
   database every 30 seconds. **Storage** shows the space of each hypertable and aggregate (total,
   compressed, uncompressed, ratio, chunks and period covered) and of the database; **Users** the accounts
   with organizations, last access and 2FA.
7. **Release health.** The JavaScript SDKs send sessions on their own with a `release`
   set: a project's **Releases** tab shows crash-free, adoption and new issues per release.
   Laravel does not send sessions: the tab shows the releases known from the issues.
8. **Notifications.** The organization's channels (Alerts) remain the place for everyone's alerts; a
   project can have its own webhooks (Project settings → Notifications: Discord, Slack or signed
   JSON, "new issue" always, and optionally regressions, assignments and status changes). The personal
   mails for assignments and status changes go out on their own with the SMTP already configured; everyone
   can turn them off from Account → Notifications.
9. **MCP server** (optional). Everyone creates their own keys in Settings → API keys (mandatory expiry,
   read-only or read and write, all organizations or some) and connects Claude Code or Codex with
   the commands in the dialog (the address is `https://ronda.example.com/mcp`): [`docs/mcp.md`](mcp.md). Try
   `list_projects` from a client; the admin sees all the keys in `/admin/api-keys`.

**Disk space.**
- A span takes about 300 bytes with its indexes until its chunk is compressed (the first
  day), about 30 after; the per-minute aggregates, compressed after two days, are of the same order
  as the compressed spans. With 50 transactions a second of 30 spans each that is about 40 GB for the current day
  and 4 GB for each of the following 6 days.
- A log takes about 570 bytes with the indexes on the first day, 135 after compression: 10 million
  logs a day are ~5.4 GB for the current day and ~1.3 GB for each of the following 29.

**Dry run (4C)** on `compose.local.yml`, from an empty database, following this guide: database
setup, persistence test (restart and re-creation of the container), 16 migrations at first start (21 since 4D, which ran its 5 on the same database as an update; 22 since 4E), first
user, 2FA, organization, one project per platform, the Laravel sandboxes (MySQL and Postgres, jobs,
commands, scheduler, logs) and Vue (static, streaming, distributed), data in every tab, a trace across
two projects, alerts by mail (new issues, `failed` and `missed` monitors) and by signed webhook,
`restore-test.sh` green with 6.4 million spans, redeploy of the same image without migrations or
data loss, rollback to an earlier image with the same schema (sessions included). The per-minute
aggregates absorb a backfill in batches of 3 hours per run: 23 hours that arrived before the first refresh are
complete after 13 runs (13 minutes); before that, `restore-test.sh` can see different hourly counts between
original and copy, because the copy recomputes the watermark.

## 10. Migrating from GlitchTip

Ronda receives the same Sentry SDKs: for each app it is enough to change the DSN.

1. In Ronda create a project for the app, with the right platform; for a frontend add the
   **allowed origins** (e.g. `https://app.example.com`) in the project settings. Without them, ingest
   saves the data but does not send the CORS headers: the browser does not read the responses and the SDK counts everything as
   lost (`network_error` on the Usage page).
2. In the app replace the GlitchTip DSN with the Ronda one:
   - Laravel: `SENTRY_LARAVEL_DSN` in `.env` and `Integration::handles($exceptions)` in
     `bootstrap/app.php`, then `php artisan config:cache`, the reload of PHP-FPM (or
     Octane) and `php artisan queue:restart` (SDK section above);
   - JavaScript/Vue: the build's DSN variable (e.g. `VITE_SENTRY_DSN`), then a new build;
   Also check the settings on the project page (`SENTRY_SEND_DEFAULT_PII`, on only if
   the app is fine with sending the user's id and email; `dataCollection` restricted).
3. Release the app and verify that the events arrive (project page and `/metrics`).
4. Move on to the next app. GlitchTip issues are not migrated: keep GlitchTip read-only
   as long as you need it, then shut it down when all the apps send to Ronda and the gate is passed.

## To verify on Coolify

Not testable locally; to check at the first deploy, in this order:

1. The database resource accepts `PGDATA` and `--user root` (step 2.2); otherwise the fallback image.
2. The persistence test (step 2.6) passes after Restart **and** after Redeploy.
3. Coolify pulls the image from `ghcr.io` with the `read:packages` token (step 1).
4. **Connect To Predefined Network** makes the database hostname resolve from the Compose services.
5. `SERVICE_FQDN_WEB_8080` (written in map form, `SERVICE_FQDN_WEB_8080:`, because `web` merges
   the common variables) and `SERVICE_FQDN_INGEST_8090` route the two domains to ports 8080 and 8090 with
   HTTPS (Coolify's certificate), and `worker` does not get a domain; otherwise the port in the domain
   (step 3.4). From your computer `https://ronda.example.com/healthz` is `200`,
   `…/.well-known/oauth-authorization-server` is `404` and `curl -s -o /dev/null -w '%{http_code}' -X POST
   https://ronda.example.com/mcp` is `401`.
6. No `web` port on the host: `http://<server-public-ip>:8080/healthz` does not answer, the
   dashboard can be reached only from the domain over HTTPS.
7. The trusted proxies (step 3.5): with the dashboard on HTTPS the response has the
   `Strict-Transport-Security` header, ingest's rate limit sees the client's IP and not the proxy's, and
   the last IP of a key in Settings → API keys is that of your computer. The proxy reaches the
   services from the resource's own network on Coolify 4.7.12 (step 3.5), not from `coolify`.
7b. Coolify does not give every service all the variables of the resource: `ingest` must have only its own,
   without `APP_KEY` or `DATABASE_URL` (`docker inspect <ingest-container> --format '{{.Config.Env}}'`).
   **Tried on Coolify 4.7.12: it does.** `ingest` receives every variable of the resource, `APP_KEY` and
   `DATABASE_URL` included: a compromised `ingest` would have the dashboard's key and the owner role.
   Open: to be resolved before relying on the separation between the two roles.
7c. The Coolify proxy neither buffers nor truncates the responses of `/mcp` (JSON, up to a few tens of KB):
   `claude mcp list` from your computer shows `ronda` connected, and a call to `list_issues` answers.
8. The binaries' healthchecks show up in Coolify and the services become `healthy`.
9. The scheduled backups preserve owners and `GRANT`s (step 8.4): the restore test of the first
   backup must pass.
10. The deploy webhook with `COOLIFY_TOKEN` re-creates the services with the new image (section 9).
