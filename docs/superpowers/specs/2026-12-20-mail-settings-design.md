# Mail settings from the admin area

Status: design, approved approach (2026-12-20). The decisions here go into `docs/architecture.md`
("Mail") before the code, as the project's rule requires.

## Intent

Someone who installs Ronda from the public repository should get working email without editing a
`.env` file or the Compose resource: they open `/admin`, pick a provider, paste its credentials,
send a test mail, done. Today mail is configured only through `MAIL_*` variables read at startup,
and an instance without them silently writes every mail (password resets and invitation links
included) to the log.

## Goals

- The instance admin configures outgoing mail in `/admin` → **Mail**: the provider, its
  credentials, the sender address and name.
- Providers: **SMTP**, **Amazon SES**, **Cloudflare** (Email Service REST API), **Mailgun**,
  **Postmark**, **Mailjet**, **Resend**; plus **None** (mail goes to the log, as today).
- A change applies to `web` and `worker` within seconds, without a restart.
- A **Send test mail** button sends to the admin's own address and shows the outcome on the page.
- When mail is not configured, the instance admin sees a warning in the dashboard.
- Existing installations configured through the environment keep working unchanged.

## Non-goals

- Mail settings per organization or per project: one sender for the whole instance.
- Failover between providers, bounce or delivery webhooks, sending statistics, hosted templates.
- Help with DNS (SPF, DKIM): the panel links to the provider's documentation, nothing more.
- Moving any other environment setting into the UI.

## Anti-goals (a failure even if it works)

- A secret (password, API key, secret key, token) that can be read back from the UI, the API, the
  logs, an error message or the Inertia props once saved.
- Two sources of truth: the panel editable while the environment also configures mail.
- An existing environment-configured deployment that changes behaviour after the upgrade.
- An SMTP host typed in the panel used to reach private or internal addresses (the database, the
  Coolify network, cloud metadata).
- A new Go or npm dependency.

## Constraints (from the project rules)

- Migrations additive only: new columns, nothing renamed or removed; rolling back to the previous
  image must keep working (the old image ignores the new columns and uses the environment).
- Secrets stored only encrypted with `APP_KEY` (`crypt.Encrypted`), never hashed-and-shown,
  never in props.
- Sensitive actions behind `middleware.RequirePassword` (server) and `ConfirmsPassword` (UI).
- Every new route goes into `tests/feature/access_matrix_test.go`.
- Domain logic in `actions/`, thin handlers; selects are `SelectField`; no `v-html`.
- Laravel Go APIs only from the bundled docs at the pinned version (`go.laravel.com` v0.4.0).
- The phase closes with a security review (`docs/security-review.md`).
- Every production variable in `deploy/ronda.env.example` and `deploy/compose.yml`; the README
  Quick start must still come up from an empty folder with `docker compose up -d --wait`.

## Approaches considered

1. **One dynamic mailer, configuration read from the database at send time** (chosen). At
   startup Ronda registers a single mailer whose `Send` loads the current mail settings and hands
   the email to the transport of the chosen provider. `web` and `worker` both see a change on the
   next mail, without a restart, and queued mails go out with the settings current when the worker
   sends them.
2. **Settings in the database, read once at startup.** Simpler, but every change needs a restart
   of `web` and `worker`, which is exactly what the person this is for cannot or does not want to
   do. Rejected.
3. **One mailer per provider registered at startup.** Each needs its credentials when it is
   registered, that is from the environment again. Rejected.

## Design

### Two modes, decided at startup

- **Environment mode**: `MAIL_MAILER` is set and not empty. Everything works as today (`smtp`
  with its checks, `log` with the production warning, `resend`, `ses` through the framework's own
  variables). The panel is **read-only** and says why, for example:

  > Mail is configured by the server's environment (`MAIL_MAILER=smtp`), which takes precedence
  > over this page. To manage it from here, remove the `MAIL_*` variables from the environment
  > (Coolify: the resource's Environment Variables) and restart Ronda.

  It shows the provider and the sender only, never the host's credentials. The test button stays
  available, so an environment configuration can be tested too.
- **Panel mode**: `MAIL_MAILER` is unset or empty. Ronda registers its dynamic mailer and makes
  it the default mailer (through the `Configure` hook in `bootstrap/app.go`, `cfg.Mail.Mailer`).
- **`MAIL_MAILER` empty but `MAIL_HOST` set**: environment mode with `smtp`, as with today's
  compose default (`${MAIL_MAILER:-smtp}`), plus a startup log line recommending
  `MAIL_MAILER=smtp`. A deployment that relied on that default keeps sending through its SMTP
  server after the upgrade instead of falling silently to the log.
- **Environment mode with a real provider requires `MAIL_FROM_ADDRESS`**: startup refuses without
  it, now that the compose file no longer requires it (otherwise every mail would go out from the
  framework's `hello@example.com`).
- **Mails queued before a switch of mode**: a queued mail keeps the name of the mailer it was
  queued with. In panel mode the dynamic mailer is also registered under `smtp`, so mails queued
  under that name before the switch go out with the panel's settings instead of failing. The
  builder checks in the framework that the queued job does store the name.

### Storage

Additive columns on the existing single-row `instance_settings` table (exact names are the
builder's call):

- `mail_provider` text, null = not configured; a check constraint on the known values
  (`none`, `smtp`, `ses`, `cloudflare`, `mailgun`, `postmark`, `mailjet`, `resend`);
- `mail_from_address`, `mail_from_name` text;
- `mail_config` text holding a `crypt.Encrypted` JSON document with the provider's fields,
  secrets included (one encrypted blob, so no secret ever sits in a plain column);
- `mail_updated_by` (references `users`, `on delete set null`) and `mail_updated_at` timestamptz.

No `GRANT` for `ronda_ingest`: ingest never sends mail.

### Providers and their fields

Secret fields are marked (secret). Non-secret fields are returned to the page; secret ones only as
"set / not set".

| Provider | Fields | Transport |
|---|---|---|
| SMTP | host, port, username, password (secret), encryption `starttls` or `tls` | the existing `support/smtp` transport, with a dial check (below) |
| Amazon SES | region, access key ID, secret access key (secret), configuration set (optional) | the framework's `mail/ses` (`ses.New(config.SES{...})`); the endpoint override is not exposed |
| Cloudflare | account ID, API token (secret) | new, `POST https://api.cloudflare.com/client/v4/accounts/{account_id}/email/sending/send`; the panel marks it as beta |
| Mailgun | API key (secret), sending domain, region `us` or `eu` | new, `api.mailgun.net` or `api.eu.mailgun.net`, `/v3/{domain}/messages` |
| Postmark | server token (secret) | new, `https://api.postmarkapp.com/email` |
| Mailjet | API key, secret key (secret) | new, `https://api.mailjet.com/v3.1/send` |
| Resend | API key (secret) | the framework's `mail/resend` |

- The new transports follow the framework's "Writing a transport" docs (`Send(ctx, *mail.Email)`
  with `go.laravel.com/httpclient`), so their tests use the HTTP client fake. Their hosts are
  fixed, not chosen by the user, so they do not go through `support/webhook`. The values that
  end up in a URL (Mailgun domain, Cloudflare account ID) are validated (hostname, 32 hex
  characters) and path-escaped.
- The request bodies follow each provider's current API reference; the builder checks them there
  (Cloudflare's API is in beta: read its reference, do not guess).
- Errors: return the provider's failure so the queue retries, following the framework's rule on
  `4xx`. An error never contains a credential (the Authorization header and the request URL with
  secrets stay out of it).
- Sender: the dynamic mailer sets the email's `From` to the panel's sender (Ronda's mailables
  never set their own).

### SMTP from the panel

- Encryption `starttls` or `tls` only: no plaintext from the panel.
- The connection is checked at dial time on the **resolved IP**, with the same rule as webhooks
  (`webhook.Public`): private, loopback, link-local and similar addresses are refused, so a name
  that resolves to an internal address is refused too. Whoever needs a local relay configures it
  through the environment, where today's rules apply.
- The refusal message says the address is not public, without the resolved IP.
- `RONDA_WEBHOOK_ALLOW_PRIVATE` does not apply to mail: it is about webhooks only.

### The dynamic mailer

- Reads the settings row on every send (one indexed single-row query; mail volume is low), builds
  the provider's transport and sends. No cache: nothing to invalidate.
- `mail_provider` null or `none`: behaves like `log`, and logs a warning that mail is not
  configured, at most once per process.
- A row that cannot be decrypted (for example after an `APP_KEY` change) fails the send with a
  clear error in the logs and on the page. The panel then shows the provider and sender (plain
  columns) and asks for all of the provider's fields again, since they live in the same encrypted
  document.

### The page: `/admin` → Mail

- Instance admin only (`middleware.InstanceAdmin`), a new entry next to Retention, Storage, Users
  and API keys.
- A provider `SelectField`, then the fields of that provider, then sender address and name.
- Secret fields are empty inputs with a "set" hint: left empty, the stored value is kept;
  switching provider drops the old provider's secrets.
- **Save** goes through `RequirePassword` / `ConfirmsPassword`. Validation: required fields per
  provider, valid email for the sender, port 1–65535, region and encryption from fixed lists.
- **Send test mail** sends synchronously (not queued) through the current mode to the admin's
  address and shows "sent" or the error (provider status and message, truncated, no secrets).
  Limited per user (a few per minute) so it cannot be used to spam or to probe.
- Below the form: when and by whom it was last changed.

### Warning when mail is not configured

The instance admin sees a banner in the dashboard layout, with a link to `/admin/mail`, when:
panel mode and no provider (or `none`), or environment mode with `MAIL_MAILER=log` in
production. Other users see nothing.

### Deploy files and documentation

- `deploy/compose.yml`: `MAIL_MAILER` defaults to empty (panel mode) instead of `smtp`, and
  `MAIL_FROM_ADDRESS` is no longer required; the other `MAIL_*` keep their defaults.
- `deploy/ronda.env.example`: the `MAIL_*` block commented out, with a note that it locks the
  panel.
- README Quick start: no mail variables; a line that mail is configured in `/admin` → Mail.
- `docs/architecture.md` ("Mail"), `docs/deploy.md` (first start: configure mail and send the
  test), `docs/operations.md` (where to change mail, how to move from environment to panel).
- `docs/security-review.md`: the review of this change.

### Rollout on the existing instances

- Work Coolify (`MAIL_MAILER` set): environment mode, nothing changes.
- Personal Coolify (`MAIL_MAILER=log`): environment mode with the panel locked. Its compose was
  pasted into the resource (not read from the repository), so the old file still has
  `MAIL_FROM_ADDRESS:?` and `MAIL_MAILER:-smtp`. To use the panel: paste the new
  `deploy/compose.yml` into the resource, remove `MAIL_MAILER`, `MAIL_FROM_ADDRESS` and
  `MAIL_FROM_NAME`, redeploy. `docs/operations.md` gets the same steps for any pasted compose.
- Rollback to the previous image: it ignores the new columns and uses the environment as before.

## Tests (what must be covered)

- Feature: access matrix for the new routes; admin-only; save requires password confirmation;
  secrets never in props (kept when the field is left empty, dropped on provider change);
  environment mode makes save refuse and the page read-only; the warning banner conditions.
- Each new transport against the HTTP client fake: URL, auth, body; an error without secrets;
  `4xx` vs `5xx` behaviour.
- SMTP dial check: a name resolving to a private address is refused; a public one is allowed (as
  in the existing `support/webhook` tests).
- The dynamic mailer picks up a change between two sends without a restart; `none` behaves like
  `log`; an undecryptable row fails with a clear error.
- Test mail rate limit.

## Left to the builder

Column names; handler layout inside `handlers/admin` following its existing pattern; how the page
is split into components; the exact wording of messages (English, like the rest of the UI); the
test-mail rate limit value; whether the per-process "not configured" warning lives in the mailer
or at startup.
