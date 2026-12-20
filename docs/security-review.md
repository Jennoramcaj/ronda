# Independent security review (4C)

Before the first deploy. The code had been written and reviewed by the same agent: this review was
done by seven subagents with a fresh context, one per area. Each one received only the code paths,
the "Security" section of `docs/architecture.md` and the list of things to look for, not the history of how
the code was built; it worked read-only and reported every problem with severity, file,
line and scenario.

Each finding was then verified in the code before touching it. The real ones were fixed with a
test that fails before the fix (run against the old code) and passes after; the others are
accepted or rejected with the reason.

**Outcomes:** **C** fixed · **A** accepted (residual risk, with the reason) · **F** false positive.

**Commits of the fixes:**
- `aaf15de` fix(ingest);
- `aa5fc01` fix(web);
- `9dc6148` fix(deploy);
- the commit of this document, for the encrypted session (auth 6).

## Summary

| Area | Critical | High | Medium | Low | Info | Fixed |
|---|---|---|---|---|---|---|
| 1 · Ingest | 0 | 4 | 2 | 3 | 4 | 9 |
| 2 · Authentication | 0 | 0 | 2 | 3 | 4 | 6 |
| 3 · Authorization | 0 | 0 | 0 | 2 | 2 | 4 (+1 bug found by the matrix) |
| 4 · Data and queries | 0 | 0 | 1 | 3 | 2 | 5 |
| 5 · Frontend | 0 | 0 | 0 | 2 | 1 | 2 |
| 6 · Outbound | 0 | 1 | 1 | 5 | 1 | 7 |
| 7 · Deploy | 0 | 0 | 2 | 7 | 4 | 8 |

No critical findings. The five high ones (four in ingest, one in outbound) are all fixed.
No finding is entirely a false positive; two are partly (data 4, auth 5).

## 1 · Ingest (public surface)

Code: `apps/ingest`, `pkg/telemetry`, permissions of `ronda_ingest`. Threat: anyone on the internet, with the
public DSN key of a project.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | High | A value that Postgres rejects makes the whole shared batch fail: JSON numbers that `jsonb` cannot hold (`1e200000`), `http_status` beyond `smallint`, a `user.id` of a few KB beyond the width of the user filter index. The batch of all projects is retried and then lost, and meanwhile ingest answers `503` to everyone. | **C** `aaf15de`. A database error on the rows (SQLSTATE 22, 23, 54) while the database answers the ping is the batch's fault: it is written in pieces, halving down to the rejected event or envelope, and only that one is lost. Missing permissions, deadlocks and connections remain outages (`503`). In addition, `http_status` outside 100–599 is not kept and `user.id` is cut to 200 characters. Tests: `TestIntegrationARefusedRowCostsOnlyItsEnvelope` (project 2 lost its event and ingest stayed in `503`), `TestTransactionValuesFitTheirColumns`. |
| 2 | High | The 32 decode slots are taken before reading the body: 32 slow uploads hold the slots for 30 s and everyone else gets `503`. | **C** `aaf15de`. The body (at most 1 MB) is read before the slot, within 10 s; the slots limit only decompression and parsing. Test: `TestSlowUploadsDontTakeTheDecodeSlots` (`503` behind 8 slow uploads, now `200`). |
| 3 | High | `span` items without a segment cost no tokens, and the buffer is shared: one key fills it and everyone gets `503`. | **C** `aaf15de`. A `span` item without a segment costs a transaction token. Beyond a quarter of the buffer, a project adds only while the buffer is below three quarters: the last quarter stays with the others, and the `503` goes to whoever floods. Tests: `TestSpanItemsWithoutSegmentCostAToken`, `TestAProjectLeavesAQuarterOfTheBufferToTheOthers`. The first version (a quarter per project, always) gave 7% `503` to a single project at 800 transactions/s in the dress rehearsal; with this rule and `RONDA_BUFFER_ROWS` raised to 15,000 (a project on its own has the previous 10,000 rows) three 30 s rounds gave 0, 71 (0.3%) and 0 `503`, against 0 and 0 for the image from before the fixes. |
| 4 | High | The timestamps of child spans are not checked: spans from days earlier end up in compressed chunks (the writer block that the 24-hour rule avoids), spans in the future create chunks that retention never removes. | **C** `aaf15de`. Every span and every segment is checked against the accepted window (no older than the accepted rows, at most one minute in the future); the others are counted (`too_old`, or `span_limit_or_invalid` in the future). Test: `TestIntegrationChildSpansOutsideTheWindowAreDropped` (3 spans and 2 chunks outside the day; now 1 and 0). |
| 5 | Medium-high | Client reports create unbounded keys in `client_outcomes` (categories and reasons are SDK text): 10,000 rows per request. | **C** `aaf15de`. Categories and reasons from the protocol's list, the others become `other`; an unknown item type is `other`. Test: `TestClientReportsHaveBoundedKeys` (5,001 keys from one request, now 2). |
| 6 | Medium | `normalizeFunction` is quadratic: names full of `{closure:}` cost 100 times the CPU, before the rate limit. | **C** `aaf15de`. A single pass. Test: `TestNormalizeFunctionIsLinear` (1,614 allocations for 1,600 closures, now a handful). |
| 7 | Low | The span group cap is checked every 30 s. | **A**. It is documented as a soft cap. The rate limits and the buffer quota limit how much a project adds in 30 s, and fix 4 removes groups with `first_seen` in the future, which the cleanup would never have removed. |
| 8 | Low | Outcome quantities can exceed `bigint`. | **C** `aaf15de`. Quantities saturate at 2⁵⁰, in the buffer and in the SQL. Covered by `TestClientReportsHaveBoundedKeys`. |
| 9 | Low | `sentAt` is corrected inside the item loop: the second check-in of an envelope gets the correction twice. | **C** `aaf15de`. Test: `TestIntegrationEveryCheckInOfAnEnvelopeGetsOneCorrection` (1 check-in out of 2, now 2). |
| 10a | Info | CORS: a project without origins accepts POSTs from any `Origin`. | **A**. Server-side SDKs need it, and the key is public anyway. |
| 10b | Info | `/metrics` is public. | **A**. It has five volume counters and the dropped-events monitor uses it; the guide says so. |
| 10c | Info | The `did` hashed without a salt can be inverted for guessable values, by whoever reads the database. | **A**. Whoever reads the database already reads the emails in the events. An HMAC with an instance secret in ingest remains an idea for later. |
| 10d | Info | Trusted proxies are empty by default. | **C**, see deploy 1. |

## 2 · Authentication

Code: registration, login, 2FA, reset, invitations, email change, sessions, password confirmation.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | Medium | The login and 2FA challenge limits are per IP: whoever has the password tries all the TOTP codes by changing address. | **C** `aa5fc01`. On top of the per-address limits: wrong codes 20 per hour per user, failed logins 20 per hour per email, from any address. Tests: `TestTwoFactorCodesAreLimitedPerUserOnAnyIP`, `TestLoginFailuresAreLimitedPerEmailOnAnyIP`. The price: whoever knows the email can block that account's logins for an hour; the dashboard is on the tailnet. |
| 2 | Medium | The password change and "log out other sessions" check the current password without a limit: with a stolen session the password is guessed, then the 2FA is turned off. | **C** `aa5fc01`. The two forms and the password confirmation use a single counter (5 errors per minute per user, `middleware.CheckPassword`). Test: `TestFormsThatCheckThePasswordAreLimited`. |
| 3 | Low | Turning 2FA on does not ask for the password: a session thief takes the second factor and locks the owner out. | **C** `aa5fc01`. `POST`/`PUT /settings/two-factor` are behind `RequirePassword`, and the UI asks for the password. Test: `TestTurningTwoFactorOnNeedsThePassword`. |
| 4 | Low | Email changes have no limits: the instance sends mail to addresses chosen by the user. | **C** `aa5fc01`. 3 per hour per user. Test: `TestEmailChangesAreLimited`. |
| 5 | Low | The inviter has the same link as the invitee: they can create the account themselves, with the email marked as verified. | **C**, partly **F** `aa5fc01`. `email_verified_at` decides no access, so "verified" was only a false statement: now it is not set. The inviter can still create the account for the address they invited, in their organization; the real owner takes it back with a password reset. Invitations of whoever is removed: authorization 1. Test: `TestANewPersonJoinsThroughTheLink` (assertion inverted). |
| 6a | Info | Turning 2FA on or off does not close the other sessions. | **A**. A changed password closes them, and so does "log out other sessions". |
| 6b | Info | No absolute session lifetime, only 7 days of inactivity. | **A**. A documented choice; the dashboard is on the tailnet. |
| 6c | Info | `SESSION_ENCRYPT` is not set: recovery codes and flashed invitation links stay in plain text in `sessions.payload` for one request. | **C**, commit of this document. `SESSION_ENCRYPT=true` in the production Compose; verified in the dress rehearsal. |
| 6d | Info | The password reset takes a different time for existing and non-existing emails. | **A**. A few milliseconds, at 5 requests per minute per IP. |

## 3 · Authorization

Code: every `web` route, policies, middleware, access matrix.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | Low | Pending invitations survive the removal or demotion of whoever sent them: a departing owner keeps a link to become owner again. | **C** `aa5fc01`. Removing or demoting a member revokes the invitations their role can no longer send. Test: `TestInvitationsGoWithTheirSendersRole`. |
| 2 | Low | The logs of a trace and the "View trace" link also read projects being deleted. | **C** `aa5fc01`. Test: `TestTraceLogsAndLinksSkipDeletedProjects`. |
| 3 | Info | Revoking an invitation looks up the row before the role: a member can tell existing ids apart (403 versus 404). | **C** `aa5fc01`. Test: `TestMembersCantProbeInvitations`. |
| 4 | Info | The access matrix does not have the account routes. | **C** `aa5fc01`: eleven rows. The matrix then found a bug: asking for the recovery codes without 2FA answered `500`, now a validation error. |

Checks with no findings in the review: routes one by one, children looked up through the parent, ids from the body, roles
(last owner, invitations, role changes), `/admin`, traces across organizations, issue merging.

## 4 · Data and queries

Code: `apps/web/telemetry`, `actions`, `jobs`, `commands`, the ingest store.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | Medium | Deleting a project makes the batches with its events fail (foreign key of `issues` and `monitors`) for the 30 s of the key cache: loss of the other projects' data and `503` to everyone. | **C** `aaf15de`, with ingest 1: the foreign key violation (class 23) costs only the envelope of the deleted project. Test: `TestIntegrationARefusedRowCostsOnlyItsEnvelope`. |
| 2 | Low-medium | Monitors with a run in progress are taken at every tick until `max_runtime` (up to 7 days) and fill the batch of 1,000: the other monitors, including those of other organizations, are not evaluated and their missed runs give no alert. | **C** `aa5fc01`. A run in progress is taken only when it can time out, and a past deadline does not take it again while it runs (the evaluation would not change it). The tick evaluates batches until one comes back short, within 15 s. Test: `TestRunningMonitorsDontTakeTheBatch` (verified against the old query). |
| 3 | Low-medium | Log searches by attribute do not take a slot, and without an index they read the whole period. | **C** `aa5fc01`. Test: in `TestLogSearchesRunningAtOnce`. |
| 4 | Low | Raw reads without `statement_timeout`: users view, filter by user, trace without a time hint. | **C** for the users view and its activity `aa5fc01`, which now read `READ ONLY` with a 10 s timeout. Test: `TestUsersViewsHaveATimeout`. **F** for the filter by user and the trace: the filter uses the partial index `(project_id, "user"->>'id', ts)` and reads only that user's rows; the trace uses the unique key `(project_id, trace_id, …)` (measured: 50 ms over 7 days). |
| 5a | Info | Logs of a trace from projects being deleted. | **C**, see authorization 2. |
| 5b | Info | The retention estimate takes unvalidated values. | **C** `aa5fc01`. Outside the limits nothing is estimated. Test: `TestTheRetentionEstimateTakesOnlyValidValues`. |

Checks with no findings in the review:
- no SQL concatenation of input: only constants or whitelisted values;
- `project_id` in every query;
- `ILIKE` always escaped;
- merging and actions on issues within the project;
- rule channels within the organization;
- no telemetry writes from `web` outside the worker.

## 5 · Frontend

Code: `resources/js`, server views, Inertia props, headers.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | Low | Pages do not have `Cache-Control: no-store`: after a logout, the browser history can show a page from the cache (including the TOTP secret during activation). | **C** `aa5fc01`. Every response without its own `Cache-Control` has `no-store`; assets keep theirs. Test: `TestPagesAreNotStored`. |
| 2 | Low | Turning 2FA on without a password. | **C**, it is authentication 3. |
| 3 | Info | The document says nothing about `style-src 'unsafe-inline'` or the exceptions to "no secrets in props". | **C**, in the architecture document (this commit). |

Checks with no findings in the review:
- no `v-html`, `innerHTML` or `eval`;
- titles, ECharts tooltips and links built without hostile data as HTML;
- props without secrets beyond the one-time uses;
- CSP with nonce and `strict-dynamic`.

## 6 · Outbound

Code: `support/webhook`, `support/smtp`, alerts, mail.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | High | An IPv6 address with a zone (`[::1%25x]`, `[fe80::1%25eth0]`) passes the SSRF filter: `netip.Prefix.Contains` is false for every address with a zone. The review proved it with a real connection to loopback. | **C** `aa5fc01`. Addresses with a zone are never public; `::/96` and `fec0::/10` are blocked too (item 8). Test: in `TestPrivateAddressesAreRefused` (with the old code: `connection refused` on `[::1%x]`, that is, the connection went out). |
| 2 | Low-medium | Delivery errors, read by all members, contain the resolved addresses and tell whether an internal name exists. | **C** `aa5fc01`. A failed delivery keeps an error class. Test: `TestWebhookErrorsAreClasses`. |
| 3 | Low | Test notifications without a limit, each with a connection held for 5 s. | **C** `aa5fc01`. 5 per minute per user. Test: in `TestTestNotificationsSendAtOnce`. |
| 4 | Low | The slow webhooks of one organization delay the alerts of the others. | **A**. At most 25 deliveries per tick, 5 s each; only admins and owners create channels. A per-channel cap gets added if needed. |
| 5 | Low | Newlines in the SDK text forge whole lines in Slack and Discord messages. | **C** `aa5fc01`. The SDK text goes on one line (control characters, U+2028, U+2029). Test: in `TestWebhookFormatsSignAndNeutralize`. |
| 6 | Low | Slack previews the links in alerts. | **C** `aa5fc01`. `unfurl_links` and `unfurl_media` false. Same test. |
| 7 | Low | If the worker takes the test delivery first, the handler panics on a nil pointer. | **C** `aa5fc01`. The test delivery is not due for the worker for one minute, and the handler handles the case. |
| 8 | Info | `::/96` and `fec0::/10` not blocked. | **C**, with item 1. |

Checks with no findings in the review:
- redirects and proxies;
- DNS rebinding;
- IP notations;
- time and size limits;
- URLs never in errors or in props;
- signing secrets;
- mail headers;
- plain-text SMTP refused.

## 7 · Deploy

Code: Dockerfile, Compose, `db-setup.sql`, CI, guide.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | Medium | `RONDA_TRUSTED_PROXIES` empty by default. Ingest sees only Coolify's proxy, so anyone exhausts the per-IP limit of all browsers of all projects; `web` sees only the gateway. | **C** `9dc6148`. Two required variables, one per service, each with only its own proxy (`RONDA_INGEST_TRUSTED_PROXIES`, `RONDA_WEB_TRUSTED_PROXIES` /32). |
| 2 | Medium | The deploy job sends the Coolify token without requiring HTTPS, and requires Coolify's API to be reachable from the runners. | **C** `9dc6148`. `curl --proto '=https' --proto-redir '=https'`; the guide asks for an `https` webhook and recommends a runner in the tailnet. |
| 3 | Low | The deploy always pulls `latest`, not the approved commit. | **A**, with the rule in the guide: deploy from the latest `main` pipeline, sha tag to pin a version. Checking from the job that the pipeline is the latest would require the GitLab API. |
| 4 | Low | `ronda` has `CREATEROLE` at runtime. | **C** `9dc6148`. `db-setup.sql` creates `ronda_ingest`, and `ronda` cannot create roles; the migration creates the role only where it is missing. The schema snapshot does not change. |
| 5 | Low | The restore runs as superuser on objects that `ronda` can write. | **A**. TimescaleDB does not let `ronda` restore the chunks (tested: `permission denied for schema _timescaledb_internal`). The guide says so: after a suspected compromise, a backup from before is restored. |
| 6 | Low | Build and CI images not pinned by digest; `govulncheck@latest`. | **C** `9dc6148`. |
| 7 | Low | The guide puts passwords on the command line and leaves the dump in `/tmp`. | **C** `9dc6148`. `--password-stdin`, `read -s`, `\password`; dump in a private folder, deleted at the end. |
| 8 | Low | The backup bucket is not required to be private and encrypted. | **C** `9dc6148`. The guide asks for a private, encrypted bucket, with versioning and a key without delete, and `APP_KEY` kept separately. |
| 9 | Low | `web` is reachable from all containers on Coolify's network. | **C** partly `9dc6148`. `web` trusts only the gateway (/32), so another container cannot pretend to be a client. Reaching it remains possible, as with every service on the network; login and CSRF apply anyway. |
| 10a | Info | Does Coolify give every service all the variables of the resource? | Added to the Coolify checks in the guide (`docker inspect` of ingest: without `APP_KEY` or `DATABASE_URL`). |
| 10b | Info | Port 8080 is fixed in `tailscale serve` and may be taken. | **C** `9dc6148`. The guide checks that the port is free and uses `RONDA_WEB_PORT`. |
| 10c | Info | `/metrics` has five counters, not three. | **C**, in the guide. |
| 10d | Info | Who on the tailnet reaches the dashboard. | **C**, in the guide: Tailscale ACLs restrict the host. |

## Tools

| Tool | Outcome |
|---|---|
| `govulncheck` v1.11.0 (three modules) | no vulnerabilities |
| `npm audit` | 0 vulnerabilities |
| Trivy on `ronda:local` | clean binaries; 4 Debian advisories of unknown severity (`ca-certificates`, `tzdata`) on the distroless base image, already at the latest published digest |
| fuzzing of `ParseEvent` and `ParseTransaction` | 15 s each, after the parser fixes, no crashes |

All tests of `app/...` and `ronda/...` pass after the fixes.

## 4D: the new parts before the deploy

Invitations with expiry and a regenerable link, group assignment, user activity in the outbox,
project webhooks, personal mail, custom period. A subagent with a fresh context read
read-only `git diff v0.1.0..HEAD -- apps/web` with the rules of `CLAUDE.md` and the "Security"
and "Alerts" sections, and a list of things to look for: mail recipients, isolation of project channels, rate
limit on resends, `from`/`to` and the new filters never interpolated, neutralization of the new messages,
authorization of the new routes. No high or medium findings. The fixes are in the commit of
this section, each with a test that fails on the previous code.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| L1 | Low | Status changes and assignments without a limit: a member can assign and unassign 100 issues to someone in a loop, and every tick becomes a personal mail and a message per project webhook; `issue_activity` grows with the requests. | **C**. 30 changes per minute per user, across status and assignee (`issues.Throttle`). Test: `TestIssueChangesAreLimitedPerUser`. |
| L2 | Low | The resend limit is bypassed by revoking and inviting the same address again: unlimited invitation mails. | **C**. Invitations have a limit too: 20 per hour per user. Test: `TestInvitationsAreLimitedPerUser`. |
| L3 | Low | A custom range widens the raw-row reads without a timeout (transactions and issues of a route, filter by user, affected users of an issue) from the 30 days of the longest preset up to the retention. | **C**. Those reads cover at most the last 30 days of the range (`Range.raw`, `MaxRawRange`); the totals still come from the aggregates over the whole range, and the affected users card says so. Test: `TestRawReadsCoverAtMostThirtyDays`. |
| I1 | Info | With the check on `kind` widened, a compromised ingest could write `resolved` activity and trigger mails and messages. | **C**. Additive migration `issue_activity_data_of_users`: user activity always has `data`, which `ronda_ingest` cannot write. Test: `TestOnlyUsersActivityCarriesData`. |
| I2 | Info | In the personal mail, the counts ("And N more", the title) come from the outbox even if at send time the preference removes some rows. | **A**. Only the numbers can be stale, never the content, and only if the preference changes in the seconds between outbox and send. |
| I3 | Info | The recipients of a status change are the assignee and `assigned_by` at outbox time, not at action time. No limit on the number of webhooks of a project. | **A**. They are checked twice as members; webhooks are created only by those who manage alerts, like organization channels. |

Checked with no findings:
- **Recipients:** never the actor; only current members, not muted, with the preference, on projects not being
  deleted, at outbox and at send. A deleted user takes deliveries and preferences away with them.
- **Project channels:** reachable only through their project; excluded from the organization's channels, secrets,
  tests and rules and from the outbox join for the other projects. "New issue" always
  put back; URL and secret never in props after creation.
- **Invitations:** role checked before any effect, token replaced only on a pending invitation.
- **SQL:** `from`/`to` read with `time.Parse` and bound as parameters; fixed-text conditions;
  assignee from the members whitelist.
- **Messages:** names and titles go through `slackEscape`, `discordEscape` and `flat`, or stay inside
  JSON strings and `html/template`; the mail subject has only the project and the change.
- **Routes and frontend:** every new route has its ability and is in the access matrix; no
  `v-html`, the chart tooltip escapes everything.

| Tool (4D) | Outcome |
|---|---|
| `govulncheck` v1.11.0 (three modules) | no vulnerabilities |
| `npm audit` | 0 vulnerabilities |
| Trivy on `ronda:local` | clean binaries; the same 4 Debian advisories of the distroless base image (`ca-certificates`, `tzdata`) |

## 4E: the MCP server

Public MCP server (`ronda:mcp`) with personal API keys, read tools, `update_issues` and the
two prompts. A subagent with a fresh context read read-only `git diff v0.1.0..HEAD` with the
rules of `CLAUDE.md`, the "MCP server" and "API keys" sections and the SDK sources, looking in order at:
key authentication, isolation between users, organizations and projects, surface of the public
service, injection in SDK texts, rate limits, SQL, cost of the tools. It proved item M1
with a program of its own against the SDK. One medium finding and one medium-low, the others low or
informational. The fixes are in the commit of this section; those with a test made it fail on the
previous code.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| M1 | Medium | The limit of 120 per minute counted HTTP requests, but the SDK still accepts JSON-RPC batches under the `2025-06-18` protocol (and without a header it assumes `2025-03-26`): a 256 KB request carried about 3,000 calls, executed in parallel; with `get_performance_hotspots` over 30 days, dozens of queries each on the database shared with ingest. | **C**. Batches answer `400` before the SDK (`noBatches`), and every tool call also counts 120 per minute per key (`countCall`). Tests: `TestMCPRefusesJSONRPCBatches`, `TestMCPCountsToolCallsPerKey`. |
| L1 | Medium-low | The event's trace id came out of the payload, outside the delimiters and without neutralization: whoever has a DSN (a frontend's is public) could fit 64 bytes with newlines and instructions in it. | **C**. It comes out only if it is hexadecimal (`eventID`). Test: `TestMCPShowsAPayloadsTraceIDOnlyWhenItIsOne`. |
| L2 | Low | Look-alike delimiters not neutralized: `<` with a non-breaking space, the Unicode hyphen, full-width `<`. | **C**. Every `<`, `＜` or `﹤` followed, after only characters that are not letters or digits, by `sdk` (also full-width) becomes `‹`. Test: `TestNeutralize`. |
| L3 | Low | The cut at 96 KB could fall inside an `<sdk-data>` block, leaving it open with Ronda's note inside. | **C**. The cut closes the block before the note (`capOutput`). Test: `TestCapOutputClosesAnOpenBlock`. |
| L4 | Low | Per-IP limit: concurrent requests pass the check together before the first failure; an IPv6 client changes address within its /64; an exhausted IP also blocks the valid keys behind the same NAT. | **C** partly: in IPv6 counting is per /64. Test: `TestFailuresCountPerAddressOrIPv6Network` (since 4F `TestNetworkIsTheAddressOrTheIPv6Slash64`, in `support/clientip`). **A** the rest: the race is limited by concurrency and a 256-bit key cannot be guessed; letting valid keys through from an exhausted IP would mean querying the database for every request of the attacker. |
| L5 | Low | `get_performance_hotspots` runs dozens of queries without `statement_timeout`, limited only by the route's 30 s. | **C**. It runs in a read-only transaction with 5 s per query (`telemetry.ReadOnly`), like log searches. |
| I1 | Info | The documentation said `403` also for `Sec-Fetch-Site`, the code checks only `Origin`. | **C**. The document says only `Origin`: browsers send it in every `POST`, Node clients can send `Sec-Fetch-*`. |
| I2 | Info | The `/healthz` of `mcp`, public, showed the version. | **C**. It says only whether the database answers. Test: `TestMCPHealthCheckShowsNoVersion` (since 4F `TestPublicPagesShowNoVersion`, on the dashboard's `/healthz`). |
| I3 | Info | Names of users, organizations, projects and keys come out outside the delimiters: a member can give themselves a name that looks like an instruction. | **A**. They are texts of Ronda's users, not of the monitored apps: on one line, without control characters, with the delimiters neutralized (`plain`). |
| I4 | Info | A database error in the role check of `update_issues` became "denied". | **C**. Only a refusal is `denied` (`auth.Allows`); an error is an error. |

Checked with no findings:
- **Keys:** 32 bytes from `crypto/rand` in base62, only the sha256 in a unique column, lookup always
  performed and checks in Go afterwards (same cost and same `401` for unknown, expired,
  revoked keys), re-read at every request; limit of 20 without races (`FOR UPDATE` on the user); the token never
  in logs or in props outside the creation flash, which requires the confirmed password.
- **Isolation:** organizations rebuilt at every request from `organization_user`; projects per
  organization and not being deleted; issues by `project_id`; URLs and `org/project#id` resolved again
  among the key's organizations; `update_issues` on a single project, with the role re-read and
  the assignee a member; traces and logs per organization.
- **Surface:** `mcp.Only` lets through only `POST /mcp` and `GET /healthz`; no session, CSRF or
  Inertia; `TrustHosts` on the host of `RONDA_MCP_URL`; the client IP is the rightmost untrusted entry of
  `X-Forwarded-For`; body at 256 KB, server timeout, internal errors without details.
- **SQL:** parameters only; sorting, statuses and periods from whitelists; validated cursors; `escapeLike`.
- **Writes:** 20 per minute per key and 30 changes per minute per user (with the UI), counted per
  call after the role check; the note is text in the UI and `<sdk-data>` in the MCP, never in mail or
  webhooks.

Tools: `govulncheck` with no vulnerabilities in the three modules (the SDK included), `npm audit` 0, Trivy
on the image: clean binaries, the same 4 Debian `UNKNOWN` advisories (`ca-certificates`, `tzdata`).

## 4F: everything public

The dashboard leaves Tailscale: it is public behind Coolify's proxy like ingest, without a VPN, and the MCP
server becomes the `POST /mcp` route of `web` (no longer a service with a domain of its own). A subagent with a
fresh context read read-only the phase's commits and the code for authentication, sessions,
registration, reset, middleware, Compose and guide, looking for: what of the browser session can
reach `/mcp`, the global middleware on `/mcp`, the account flows on the internet, the findings
accepted earlier "because the dashboard is on the tailnet", the exposure of the deploy and the information
in public pages. No high findings; three medium, all on the account flows, now
public. The fixes are in the commit of this section, with their tests.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | Medium | As long as the instance has no users, whoever does `POST /register` first becomes admin. The domain's certificate appears in the Certificate Transparency logs within minutes, and new names get scanned; `/register` (200) and the login's `canRegister` say that the instance is free. | **C**. In production registration requires the setup token (`services.SetupToken`, `crypto/rand.Text`, per process), compared in constant time; `web` writes the link with the token in its log the first time `/register` is opened without a token, and the page says to look for it there. In development and in tests it is not needed. Test: `TestTheFirstRegistrationNeedsTheSetupToken`. |
| 2 | Medium | No address-only limit on logins: with a new email at every request, a client does one bcrypt per request without limit (even for non-existent users) and fills the cache with keys; a few dozen per second saturate the CPU of `web`, dashboard and `/mcp` together. | **C**. 30 failed logins per minute per address (per /64 in IPv6), checked before the password and never reset by a successful login. `support/clientip.Network` is the grouping that `/mcp` already used. Test: `TestLoginFailuresAreLimitedPerAddressOnAnyEmail`. |
| 3 | Medium | The limit of 20 failed logins per hour per email (auth 1, accepted "because the dashboard is on the tailnet") is now reachable from the internet: whoever knows the admin's email (from alert and invitation mails) locks them out with 20 requests per hour, forever. | **C**. Device cookie (as in OWASP): after a complete login (password, and the 2FA if there is one) the browser receives `ronda_device` with the email, encrypted by `EncryptCookies`, for 400 days; a login from that browser with that email skips the per-email limit (the per-email-and-address and per-address limits remain). Other browsers stay limited. Test: `TestAKnownBrowserSkipsTheLimitPerEmail`. |
| 4 | Low | Password reset: only 5 per minute per address; by changing IPv6 address one mail per minute is sent to a mailbox (about 1,400 per day), also harming the sender's reputation. | **C**. 3 per hour per email, with or without an account (the response does not say whether the account exists); the address counts per /64. Test: `TestResetLinksAreLimitedPerEmail`. |
| 5 | Low | Whoever has the password gets 20 TOTP codes per hour (with the one-step tolerance, 3 valid codes per attempt): about a 40% probability in a year, without the owner knowing. Sessions have no absolute lifetime (auth 6b). | **A**. The password is needed; the guide asks for 2FA for the admin and for invitees. Warning by mail about wrong codes, or an absolute session lifetime, are in the known limits of `architecture.md`. |
| 6 | Low | `RONDA_WEB_TRUSTED_PROXIES` is the whole Coolify subnet: another container on that network reaches `web:8080` with a forged `X-Forwarded-For` and skips the per-address limits (deploy 9 trusted only the gateway). | **C**, in the guide: the subnet only at the first start, then the proxy container's IP as `/32` (step 7 of the sequence); `docs/operations.md` says what happens and what to do when Coolify recreates the proxy with a new IP. |
| 7 | Info | A CDN in proxy mode in front of the domains makes Coolify see the CDN's IPs: shared per-address limits, and with item 3 easier lockouts. | **C**, in the guide: DNS only. |
| 8 | Info | Deploy 10d (Tailscale ACLs restrict who reaches the dashboard) no longer holds. | Superseded: the dashboard is public, the login protects it (items above). Deploy 10b (the `tailscale serve` port) no longer applies either. |

Checked with no findings:
- **`/mcp` in `web`:** a `Bare` route, so no session, CSRF or `auth.Session`; no response
  with `Set-Cookie`, with or without a key; a session cookie without a key gets `401`; a browser
  (`Origin`) `403`; `/.well-known/oauth-*` `404`; `GET` and `DELETE` `405`. Test:
  `TestMCPIsARouteWithoutSessionOrOAuth`.
- **Global middleware:** `TrimStrings` and `ConvertEmptyStrings` do not touch the raw body that the
  SDK reads (256 KB, `413`); CORS only on `api/*`; `TrustHosts` on the host of `APP_URL` in production (also
  against DNS rebinding); the framework's 30 s and the security headers apply there too.
- **Proxy:** the client IP is the rightmost untrusted entry of `X-Forwarded-For`; the in-memory
  limit of failed attempts on `/mcp` stays per process, with a single `web`.
- **Account:** no enumeration (same message and same bcrypt cost for an unknown email,
  same reset message); session regenerated before the 2FA; TOTP codes not reusable, recovery
  codes single-use; invitation tokens limited per address.
- **Deploy:** `web` with only `expose`, no ports on the host; the worker with no domain or ports;
  `APP_ENV=production` and `APP_DEBUG=false` fixed in the Compose; `/up` and `/healthz` say only whether the
  service answers; `/broadcasting/auth` with no channels and behind session and CSRF; `/storage` empty.
- **Information:** the version is no longer in `/healthz` or in the guests' props (only for those who have
  logged in, and in the MCP's `initialize`, after the key). Test: `TestPublicPagesShowNoVersion`.

Additionally accepted by the phase itself: `/mcp` uses the CPU and connections of `web`, so heavy use
of one key slows the dashboard down (known limits of `architecture.md`). No new dependencies: the
`govulncheck`, `npm audit` and Trivy outcomes of 4E still hold.

## After the first deploy: the latest event of each issue

`issue_last_events` keeps the latest event of each issue past the retention. Review done by whoever wrote
the change (not a subagent with a fresh context), on the migration, the ingest write, the dashboard
and MCP reads, issue merging.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | Medium | The table survives the retention: with a public DSN key (a browser) up to `errors_per_minute` new issues per minute can be created, each with a payload of up to 1 MiB kept forever. Before, everything disappeared with the retention. | **C**: payload kept only up to 256 KiB (`MaxKeptBytes`) and at most 10,000 kept events per project (`MaxKeptEvents`, counted at every reload of the keys); at worst 2.5 GB per project. Test: `TestIntegrationKeptEventsAreCappedPerProject`. |
| 2 | Low | The kept payload contains the user, if the SDK sends it (`send_default_pii`), even after the retention. | **A**, written in "Personal data" of `architecture.md`: it stays as long as the issue stays, that is, the project. |
| 3 | Info | `ronda_ingest` has `SELECT` on the columns of `issue_last_events`, payload included: Postgres requires it to read `excluded.*` in the `DO UPDATE`. | **A**: it is data that ingest itself writes; no `DELETE`. The ingest README has the reason row by row (`TestIntegrationIngestGrants`). |

Checked with no findings: `telemetry.KeptEvent` filters by `project_id` and by the issue found through the
project; the event comes out only as `telemetry.EventView` (page) and through `sdkText` (MCP); with a selection
on the chart it does not appear, nor do traces, logs or navigation; issue merging copies the event only
within the same project; the row is deleted with the issue (`on delete cascade`), and therefore also with the
project. No new dependencies.

## Mail settings in the admin area

`/admin/mail` lets the instance admin choose the mail provider; the settings, credentials included, live
in `instance_settings.mail_config`, encrypted with `APP_KEY` (design:
`docs/superpowers/specs/2026-12-20-mail-settings-design.md`). Review by a subagent with a fresh context on
the whole branch, with the plan's review focus; fixes each with a test that failed first.

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | High | Panel SMTP with `tls` (port 465) opened a plain TCP connection: go-mail wraps in TLS only the connections of its own dialer, and `PublicOnly` sets a custom one. Against a server answering in clear the mail, and the AUTH, would have gone in clear. | **C**: with `tls` the public-only dialer is wrapped in a `tls.Dialer` (server name verified). Test: `TestPublicOnlyTLSUsesTLS`. |
| 2 | Medium | The stored SMTP password was kept on save when left empty even after changing the host: pointing it at one's own server and sending the test mail would hand it over in the AUTH. | **C**: kept only if host, port and username are unchanged, otherwise asked again. Test: `TestSMTPPasswordKeptOnlyForTheSameServer`. |
| 3 | Medium | The refusal of a private address named the resolved IP (`dial tcp [::1]:587`) in the test-mail flash and in `last_error`: a host name such as a Coolify service would reveal its internal address. | **C**: a fixed message, "the server's address is not public". Test: `TestPublicOnlyRefusesPrivateAddresses`. |
| 4 | Low | The Mailpit integration tests ran `MAIL_MAILER=smtp` without `MAIL_FROM_ADDRESS`, which startup now requires: they passed only with a local `.env` that sets it. | **C**: the sender in the tests and in the `CLAUDE.md` recipe. |
| 5 | Low | Mails queued under a mailer name that no longer exists after a mode switch fail: `panel` after a rollback or a move to the environment, `resend`/`ses` (with empty keys) after a move to the panel. | **A**: switches are rare and done by the admin; the rollback note is in `operations.md`. |
| 6 | Info | The test-mail flash in environment mode is not truncated or redacted (an SMTP or SES error from the environment). | **A**: only the instance admin sees it, with credentials they set themselves. |

Checked with no findings: secrets never in the page's props (`secrets_set` only) or in the log; every
provider error goes out with the provider's secrets replaced (`mailproviders.Redact`, also for SMTP, SES
and Resend), keeping the status for the queue's retry rule; the Mailgun domain and the Cloudflare account ID
are validated on save and in `Send` (path escaped), the SES region by a pattern, so every request stays on
the provider's own host; the sender name refuses line breaks and the address must be exactly the parsed
one; the routes are behind `InstanceAdmin` (404 to everyone else, in the access matrix), saving behind the
password confirmation and refused in environment mode, the test mail limited to 5 a minute per user; the
page uses `SelectField`, password inputs and no `v-html`; the panel SMTP resolves and checks every address
at dial time (`webhook.RefusePrivate`, the webhooks' check), and refuses `none`; the migration only adds
columns, and the rollback with an empty `MAIL_MAILER` is documented. No new dependencies; `govulncheck` and
`npm audit` clean.

## Unmatched Route

Ingest names an `http.server` transaction with `source = url` (a request that matched no route) `Unmatched
Route`, and the requests views list those requests as one route (design:
`docs/superpowers/specs/2026-12-20-unmatched-route-design.md`). Review by the author of the change.

Checked with no findings: no new route, input or column; the route's page still reads `method` and `name`
from the query string, truncated, and selects the unmatched route by its name alone through a parameterised
`where` (`Route.where`), with `project_id` in every query as before; the constant name goes in as a
parameter too. The requests list keeps its fixed `RequestRow` (URL from the scrubbed payload, at most 500
characters, rendered as text); bots' URLs now land in one route instead of one aggregate key each, which
also bounds the routes and span segments an attacker can create by hitting random paths. The sandbox now
traces missing routes; its new fixtures passed `scan`.
