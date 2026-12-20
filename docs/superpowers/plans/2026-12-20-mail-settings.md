# Mail settings from the admin area Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The instance admin configures outgoing mail (SMTP, SES, Cloudflare, Mailgun, Postmark, Mailjet, Resend) in `/admin/mail`; the environment keeps precedence and locks the panel.

**Architecture:** A `panel` mailer registered at startup reads the settings row of `instance_settings` on every send and delegates to the chosen provider's transport. `MAIL_MAILER` set (or inferred from `MAIL_HOST`) means environment mode, exactly as today, and the page is read-only. Provider fields are described once (`actions.MailProviders`) and drive validation, storage and the Vue form.

**Tech Stack:** Laravel Go v0.4.0 (`mail`, `httpclient`, `crypt`, `rate`, `inertia`), go-mail v0.8.2 (existing), Vue 3 + Inertia, TimescaleDB/Postgres.

**Spec:** `docs/superpowers/specs/2026-12-20-mail-settings-design.md`

## Global Constraints

- No new Go or npm dependency.
- Migrations additive only; `instance_settings` gets new columns, nothing renamed or dropped; no `GRANT` to `ronda_ingest`.
- Secrets only inside `crypt.Encrypt(ctx, …)` output; never in props, logs, flash messages or error strings.
- Panel SMTP: encryption `starttls` or `tls` only; connection refused unless the resolved IP is `webhook.Public`; `RONDA_WEBHOOK_ALLOW_PRIVATE` does not apply.
- `MAIL_MAILER` non-empty → environment mode; empty with `MAIL_HOST` set → environment mode `smtp` plus a log line recommending `MAIL_MAILER=smtp`; otherwise panel mode.
- Environment mode with a mailer other than `log` refuses to start without `MAIL_FROM_ADDRESS`.
- Admin routes behind `middleware.InstanceAdmin`; save behind `middleware.RequirePassword` / `ConfirmsPassword`; every new route in `tests/feature/access_matrix_test.go`.
- UI copy in English; selects are `SelectField`; no `v-html`.
- Docs before code: `docs/architecture.md` "Mail" is updated in Task 1.
- Commits in Conventional Commits style, ending with the `Co-Authored-By` line.

## Review Focus

- A secret field left empty on save with the **same** provider keeps the stored value; with a **different** provider it is gone (tested in Task 4).
- A host name that resolves to a private address (e.g. `localhost`) is refused at dial time for panel SMTP, while environment SMTP to `127.0.0.1` keeps working (Task 2).
- A provider `4xx` error string carries the provider's message but no token or key, including when the provider echoes the request (Task 3: assert the token is absent from `err.Error()`).
- `instance_settings.mail_config` that no longer decrypts (APP_KEY changed) shows the page with `unreadable: true` instead of a 500, and sending fails with a clear error (Task 4).
- A mail queued with mailer name `smtp` before switching to panel mode is delivered through the panel (Task 5).

---

### Task 1: Schema and architecture

**Files:**
- Modify: `docs/architecture.md` ("Mail" section, ~line 1280)
- Create: `apps/web/database/migrations/2026_12_21_100000_add_instance_mail_settings.go`
- Modify: `apps/web/database/migrations/migrations.go` (append entry)
- Modify: `docs/notes/schema-snapshot.txt` (regenerated)

**Interfaces:**
- Produces: columns on `instance_settings`: `mail_provider text null check (mail_provider in ('none','smtp','ses','cloudflare','mailgun','postmark','mailjet','resend'))`, `mail_from_address text`, `mail_from_name text`, `mail_config text` (ciphertext of a JSON `map[string]string`), `mail_updated_by bigint references users(id) on delete set null`, `mail_updated_at timestamptz`.

- [ ] **Step 1:** Rewrite the "Mail" section of `docs/architecture.md` with the spec's two modes, providers, storage, SMTP dial rule, test mail and warning, and add a decision-log entry dated 2026-12-20.
- [ ] **Step 2:** Write the migration `addInstanceMailSettings(ctx) error` (one `alter table … add column` statement per column) and register `{Name: "2026_12_21_100000_add_instance_mail_settings", Run: addInstanceMailSettings}`.
- [ ] **Step 3:** Run `cd apps/web && go run . migrate` then `tools/schema-snapshot.sh ronda_snapshot > /tmp/schema.txt && diff docs/notes/schema-snapshot.txt /tmp/schema.txt`. Expected: only the six new columns and the check/foreign key. Copy `/tmp/schema.txt` over the snapshot.
- [ ] **Step 4:** `go test ./tests/feature -run AdminArea -count=1` passes (the chain applies on a fresh test DB).
- [ ] **Step 5:** Commit `feat(web): instance_settings columns for the mail settings`.

### Task 2: Panel SMTP refuses private addresses

**Files:**
- Modify: `apps/web/support/webhook/webhook.go` (export the dial check)
- Modify: `apps/web/support/smtp/smtp.go`
- Test: `apps/web/support/smtp/smtp_test.go`

**Interfaces:**
- Produces: `webhook.RefusePrivate(network, address string, c syscall.RawConn) error` (the body of today's `Client.control` without the `AllowPrivate` branch; `Client.control` calls it).
- Produces: `smtp.Transport.PublicOnly bool`; when true, `Send` passes `gomail.WithDialContextFunc` with a `net.Dialer{Timeout: t.timeout(), Control: webhook.RefusePrivate}` and `Check` rejects `Encryption None`.

- [ ] **Step 1: Failing tests** in `smtp_test.go`:
  - `TestPublicOnlyRefusesPrivateAddresses`: `Transport{Host: "localhost", Port: <port of a local test listener>, Encryption: StartTLS, PublicOnly: true}.Send(…)` returns an error wrapping `webhook.ErrForbiddenAddress`, and the listener receives no connection.
  - `TestPublicOnlyRefusesPlaintext`: `Transport{Host: "smtp.example.com", Encryption: None, AllowPlaintext: true, PublicOnly: true}.Check()` is an error.
  - The existing tests against the local server (PublicOnly false) still pass.
- [ ] **Step 2:** `go test ./support/smtp -count=1` fails.
- [ ] **Step 3:** Implement as in Interfaces.
- [ ] **Step 4:** `go test ./support/smtp ./support/webhook -count=1` passes.
- [ ] **Step 5:** Commit `feat(web): smtp transport that reaches only public addresses`.

### Task 3: Postmark, Mailgun, Mailjet and Cloudflare transports

**Files:**
- Create: `apps/web/support/mailproviders/mailproviders.go` (shared helpers), `postmark.go`, `mailgun.go`, `mailjet.go`, `cloudflare.go`
- Test: `apps/web/support/mailproviders/mailproviders_test.go` (package `mailproviders_test`, `tests.New(t)` + `httpclienttest.New(client)`, transports called with `client.Context()`)

**Interfaces:**
- Produces (all with `Send(ctx context.Context, email *mail.Email) error`, built on `go.laravel.com/httpclient` with `EnsureSuccessful()`):
  - `Postmark{Token string}` → `POST https://api.postmarkapp.com/email`, header `X-Postmark-Server-Token`, JSON `From`, `To` (comma-joined), `Cc`, `Bcc`, `ReplyTo`, `Subject`, `HtmlBody`, `TextBody`, `Headers` (`[{Name, Value}]`), `MessageStream: "outbound"`.
  - `Mailgun{Key, Domain, Region string}` (`Region` `us` → `api.mailgun.net`, `eu` → `api.eu.mailgun.net`) → `POST https://<host>/v3/<url.PathEscape(Domain)>/messages.mime`, basic auth `api:<Key>`, multipart form fields `to` (one per To/CC/BCC address) and `message` (file, from `email.MIME(ctx)`).
  - `Mailjet{Key, Secret string}` → `POST https://api.mailjet.com/v3.1/send`, basic auth `Key:Secret`, JSON `{"Messages":[{From{Email,Name}, To[{Email,Name}], Cc, Bcc, ReplyTo, Subject, TextPart, HTMLPart, Headers}]}`.
  - `Cloudflare{AccountID, Token string}` → `POST https://api.cloudflare.com/client/v4/accounts/<AccountID>/email/sending/send`, `Authorization: Bearer <Token>`, JSON `from {address,name}`, `to`/`cc`/`bcc` arrays of `{address,name}`, `reply_to`, `subject`, `html`, `text`, `headers`.
  - `ValidDomain(s string) bool` (hostname syntax) and `ValidAccountID(s string) bool` (`^[0-9a-f]{32}$`), used by Task 4's validation and checked again in `Send`.
  - All four return an error for attachments (`"<provider>: attachments are not supported"`); Ronda's mails have none.
- Errors: a non-2xx becomes the framework's error from `EnsureSuccessful`; wrap it as `fmt.Errorf("<provider>: %w", err)` and make sure neither the token nor the Authorization header is in the message.

- [ ] **Step 1: Failing tests**, one per provider, each with a fake on the provider's URL pattern:
  - `TestPostmarkSends`: one request to `api.postmarkapp.com/email`, header `X-Postmark-Server-Token: tok`, body `To == "a@example.com"`, `Subject`, `HtmlBody`, `TextBody`, `MessageStream == "outbound"`.
  - `TestMailgunSendsMIME`: EU region hits `api.eu.mailgun.net/v3/mg.example.com/messages.mime`, basic auth user `api`, form has `to` and a `message` part containing `Subject:`.
  - `TestMailjetSends`: basic auth `key:secret`, `Messages[0].To[0].Email == "a@example.com"`, `HTMLPart`, `TextPart`.
  - `TestCloudflareSends`: URL with account `0123456789abcdef0123456789abcdef`, `Authorization: Bearer tok`, `from.address`, `to[0].address`, `html`, `text`.
  - `TestProviderErrorsHaveNoSecrets`: each provider faked with a `401` whose body echoes `"tok"`; the returned error is non-nil and `strings.Contains(err.Error(), "tok")` is false.
  - `TestMailgunRejectsBadDomain`: `Domain: "evil.com/../x"` returns an error and sends nothing.
- [ ] **Step 2:** `go test ./support/mailproviders -count=1` fails (package missing).
- [ ] **Step 3:** Implement the four transports and the two validators.
- [ ] **Step 4:** Tests pass.
- [ ] **Step 5:** Commit `feat(web): Postmark, Mailgun, Mailjet and Cloudflare mail transports`.

### Task 4: Mail settings actions and the panel mailer

**Files:**
- Create: `apps/web/actions/mail_settings.go`
- Create: `apps/web/mails/test_mail.go`, `apps/web/resources/views/mails/test.html` (on `mails.base`, like the other mail views)
- Test: `apps/web/tests/feature/mail_settings_test.go`

**Interfaces:**
- Consumes: Task 1 columns; Task 2 `smtp.Transport.PublicOnly`; Task 3 transports and validators; framework `resend.Transport{Key}`, `ses.New(config.SES{Region, Credentials: config.AWSCredentials{AccessKeyID, SecretAccessKey}, ConfigurationSet})`, `mail.LogTransport`.
- Produces:
  - `type MailField struct { Key, Label, Hint string; Secret, Required bool; Options []string }` and `type MailProvider struct { Name, Label, Docs string; Beta bool; Fields []MailField }`; `var MailProviders []MailProvider` in this order and with these field keys:
    - `smtp` SMTP: `host`, `port`, `username`, `password` (secret), `encryption` (options `starttls`, `tls`)
    - `ses` Amazon SES: `region`, `access_key_id`, `secret_access_key` (secret), `configuration_set` (optional)
    - `cloudflare` Cloudflare (Beta): `account_id`, `api_token` (secret)
    - `mailgun` Mailgun: `api_key` (secret), `domain`, `region` (options `us`, `eu`)
    - `postmark` Postmark: `server_token` (secret)
    - `mailjet` Mailjet: `api_key`, `secret_key` (secret)
    - `resend` Resend: `api_key` (secret)
    - `none` None (mail written to the log): no fields
  - `type MailSettings struct { Provider string; FromAddress, FromName string; Fields map[string]string; Unreadable bool; UpdatedBy *string; UpdatedAt *time.Time }`
  - `CurrentMailSettings(ctx context.Context) (MailSettings, error)`: `Provider` "" when null; decryption failure → `Unreadable: true`, empty `Fields`, no error.
  - `type MailInput struct { Provider, FromAddress, FromName string; Fields map[string]string }` and `(MailInput) Errors() map[string]string` (keys `provider`, `from_address`, `fields.<key>`): known provider, required non-secret fields, required secret fields unless already stored for the same provider (checked in `SaveMailSettings`), valid email, `port` 1–65535, option fields within `Options`, `ValidDomain`, `ValidAccountID`.
  - `SaveMailSettings(ctx context.Context, in MailInput, userID int64) error`: keeps a stored secret when the input's is empty and the provider is unchanged; drops every other field of the old provider; stores `crypt.Encrypt(ctx, fields)`; sets `mail_updated_by/at` (`date.Now(ctx)`).
  - `MailTransportFor(s MailSettings) (mail.Transport, error)` (SMTP always `PublicOnly: true`).
  - `type PanelMailer struct{ Logger *slog.Logger }` with `Send(ctx, *mail.Email) error`: loads settings; `Unreadable` → error `"mail: the mail settings can't be decrypted (was APP_KEY changed?): save them again in /admin/mail"`; provider "" or `none` → `mail.LogTransport` and a one-time warning (`sync.Once`); otherwise sets `email.From` to the panel sender and sends.
  - `MailPage(s MailSettings) map[string]any` for props: `provider`, `from_address`, `from_name`, `fields` (non-secret values only), `secrets_set` (`map[string]bool`), `unreadable`, `updated_by`, `updated_at`.
  - `EnvMailer(env *config.Env) (mailer string, inferred bool)`.
  - `MailNeedsSetup(ctx context.Context, envMailer string, production bool) (bool, error)`.
  - `SendTestMail(ctx context.Context, user *models.User) error` → `mail.To(user).Send(ctx, mails.TestMail{Name: user.Name})`.

- [ ] **Step 1: Failing tests** in `mail_settings_test.go`:
  - `TestSaveMailSettingsKeepsSecretForSameProvider`: save postmark with `server_token: "a"`, save again with empty token and a new sender → `CurrentMailSettings().Fields["server_token"] == "a"`, sender updated.
  - `TestSaveMailSettingsDropsSecretsOnProviderChange`: postmark then mailjet with `api_key` and `secret_key` → no `server_token` in `Fields`.
  - `TestMailInputErrors`: table: unknown provider; smtp without host; smtp `encryption: "none"`; port `0`; bad sender email; mailgun domain `a/b`; cloudflare account `xyz` → the expected key in `Errors()`.
  - `TestMailSettingsAreEncrypted`: after save, `select mail_config from instance_settings` does not contain the token.
  - `TestUnreadableMailSettings`: `update instance_settings set mail_provider='postmark', mail_config='garbage'` → `CurrentMailSettings` returns `Unreadable: true`, nil error; `PanelMailer.Send` returns the APP_KEY error.
  - `TestPanelMailerPicksUpChanges`: with `httpclienttest` faking postmark and mailjet, send via `PanelMailer{}.Send(client.Context(), email)` after saving postmark → one postmark request; save mailjet, send again → one mailjet request; `From` of both is the panel sender.
  - `TestEnvMailer`: `MAIL_MAILER=ses` → (`ses`, false); empty with `MAIL_HOST` → (`smtp`, true); both empty → (`""`, false).
- [ ] **Step 2:** `go test ./tests/feature -run 'MailSettings|MailInput|PanelMailer|EnvMailer|Unreadable' -count=1` fails.
- [ ] **Step 3:** Implement `actions/mail_settings.go`, `mails.TestMail` (subject `Ronda test mail`, body: this address receives Ronda's mail) and its view.
- [ ] **Step 4:** Tests pass.
- [ ] **Step 5:** Commit `feat(web): mail settings stored encrypted and the panel mailer`.

### Task 5: Startup wiring

**Files:**
- Modify: `apps/web/bootstrap/app.go` (`Configure`, `register`, `share`)
- Modify: `apps/web/services/services.go` (`MailFromEnv string`)
- Test: `apps/web/tests/feature/mail_settings_test.go` (append)

**Interfaces:**
- Consumes: `actions.EnvMailer`, `actions.PanelMailer`, `actions.MailNeedsSetup`.
- Produces: `bootstrap.CheckMailEnv(env *config.Env) error` (the environment-mode startup checks: `MAIL_FROM_ADDRESS` required unless `log`, and today's `smtp.FromEnv(env).Check()` for `smtp`), called from `register`;
  `services.Services.MailFromEnv string` (the effective environment mailer, "" in panel mode); `cfg.Mail.Mailer = "panel"` in panel mode; mailers `panel` and `smtp` → `actions.PanelMailer` in panel mode; shared prop `mailNeedsSetup bool` for instance admins only.

- [ ] **Step 1: Failing tests**:
  - `TestPanelModeIsTheDefaultMailer`: `tests.New(t, laraveltest.Env(map[string]string{"MAIL_MAILER": ""}))`, `mailtest`-free: save postmark with a fake, `actions.SendTestMail` → one postmark request.
  - `TestQueuedSMTPMailGoesThroughThePanel`: same client; `mail.Use("smtp").To(user).Send(…)` → one postmark request.
  - `TestEnvModeRequiresFromAddress`: `bootstrap` register with `MAIL_MAILER=resend`, no `MAIL_FROM_ADDRESS` → `tests.New` fails to boot (assert through `laraveltest` boot error helper or by calling the exported check `bootstrap.CheckMailEnv(env)` returning an error).
  - `TestMailNeedsSetupProp`: panel mode, instance admin sees `mailNeedsSetup: true`, a non-admin sees no such prop; after saving a provider, `false`.
- [ ] **Step 2:** Run, fails.
- [ ] **Step 3:** Implement; keep today's `smtp.FromEnv` + `Check()` path for environment `smtp`, and log `slog.Warn("MAIL_MAILER is empty but MAIL_HOST is set: sending through SMTP from the environment; set MAIL_MAILER=smtp")` when inferred.
- [ ] **Step 4:** `go test ./tests/feature -count=1` passes (the whole feature suite: env mode stays the default in tests via `MAIL_MAILER=log`).
- [ ] **Step 5:** Commit `feat(web): panel mailer as the default when the environment sets no mailer`.

### Task 6: The /admin/mail page

**Files:**
- Modify: `apps/web/handlers/admin/admin.go` (or a new `apps/web/handlers/admin/mail.go` in the same package)
- Modify: `apps/web/routes/web.go`
- Modify: `apps/web/tests/feature/access_matrix_test.go`
- Create: `apps/web/resources/js/pages/admin/Mail.vue`
- Modify: `apps/web/resources/js/types/admin.ts` (tab `{ label: 'Mail', href: '/admin/mail' }`), `apps/web/resources/js/layouts/AppLayout.vue` (icon `Mail` from lucide for the new tab; banner when `page.props.mailNeedsSetup`)
- Test: `apps/web/tests/feature/mail_settings_test.go` (append)

**Interfaces:**
- Consumes: Task 4 actions, Task 5 `services.MailFromEnv`.
- Produces: `GET /admin/mail` (`admin.mail`), `PUT /admin/mail` (RequirePassword), `POST /admin/mail/test` (`rate.PerMinute(5)` keyed `mail-tests:<user id>`). Page `admin/Mail` props: `providers` (`actions.MailProviders`), `settings` (`actions.MailPage`), `env` (`{mailer string, inferred bool}` or null).

- [ ] **Step 1: Failing tests**:
  - Access matrix rows: `GET /admin/mail`, `PUT /admin/mail`, `POST /admin/mail/test` → `toLogin, notFound, notFound, notFound, notFound`.
  - `TestMailPageHidesSecrets`: after saving postmark, `GET /admin/mail` has `settings.secrets_set.server_token == true` and the token string appears nowhere in the response body.
  - `TestMailPageLockedByEnvironment`: default test env (`MAIL_MAILER=log`) → prop `env.mailer == "log"`; `PUT /admin/mail` (password confirmed) → 403 and nothing saved.
  - `TestMailSaveNeedsPassword`: panel mode, `PUT` without confirmation → the RequirePassword response; with `client.ConfirmPassword`-style helper used elsewhere in the suite → redirect to `/admin/mail`, settings saved.
  - `TestTestMailRateLimited`: sixth `POST /admin/mail/test` within a minute flashes `Too many test mails: try again in a minute.`
  - `TestTestMailReportsFailure`: panel postmark faked with `422` → flash starts with `The test mail failed:` and has no token.
- [ ] **Step 2:** Run, fails.
- [ ] **Step 3:** Implement handlers (`Mail`, `UpdateMail`, `TestMail`), routes, Vue page (provider `SelectField`, fields from `providers`, secret inputs `type="password"` empty with hint `Saved — leave empty to keep it`, Beta badge, docs link, sender fields, last change line, read-only card with the spec's environment message when `env` is set, test button), tab, banner (`Mail isn't configured: password resets and invitations are only written to the log. Configure mail` → `/admin/mail`).
- [ ] **Step 4:** `go test ./tests/feature -count=1` and `cd apps/web && npm run types:check && npm run check && npm run build` pass.
- [ ] **Step 5:** Commit `feat(web): /admin/mail to configure outgoing mail`.

### Task 7: Deploy files and documentation

**Files:**
- Modify: `deploy/compose.yml`, `deploy/ronda.env.example`, `README.md` (Quick start), `docs/deploy.md`, `docs/operations.md`

- [ ] **Step 1:** `compose.yml`: `MAIL_MAILER: ${MAIL_MAILER:-}`, `MAIL_FROM_ADDRESS: ${MAIL_FROM_ADDRESS:-}`; `ronda.env.example`: the `MAIL_*` block commented out with a note that setting `MAIL_MAILER` locks `/admin/mail`; README Quick start without mail variables and one line pointing to `/admin` → Mail.
- [ ] **Step 2:** `docs/deploy.md` (first start: configure mail in `/admin/mail` and send the test; the old SMTP-from-env path as the alternative) and `docs/operations.md` (moving a pasted compose from environment to panel mode: paste the new compose, remove `MAIL_MAILER`, `MAIL_FROM_ADDRESS`, `MAIL_FROM_NAME`, redeploy).
- [ ] **Step 3:** Verify the Quick start from an empty folder: copy the README compose to a temp dir with an image built from the branch (`docker build -f deploy/Dockerfile -t ronda:local .`, image overridden to `ronda:local`), `docker compose up -d --wait` succeeds; then `docker compose down -v`.
- [ ] **Step 4:** Commit `docs: mail configured from the admin area`.

### Task 8: Security review and full checks

**Files:**
- Modify: `docs/security-review.md` (new section for this change)

- [ ] **Step 1:** Review the branch diff for: secrets in props/logs/errors, SSRF through panel SMTP and through URL parts (Mailgun domain, Cloudflare account), admin-only and password confirmation, rate limit of the test mail, header injection (sender name from the panel goes through each transport's encoding), rollback to the previous image. Record findings and fixes in `docs/security-review.md`.
- [ ] **Step 2:** Run the CI checks from `CLAUDE.md`: gofmt, `go vet app/... ronda/...`, full `go test app/... ronda/...` with `RONDA_TEST_DATABASE_URL`, govulncheck for the three modules, `npm audit --audit-level=low`, frontend checks. All green.
- [ ] **Step 3:** Commit `docs: security review of the mail settings`. Push the branch (no merge).
