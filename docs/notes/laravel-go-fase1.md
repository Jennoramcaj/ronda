# Laravel Go per la fase 1: ricognizione

Fonte: documentazione inclusa in `go.laravel.com@v0.2.0` (`docs-path.sh` →
`$GOMODCACHE/go.laravel.com@v0.2.0/docs/`). I riferimenti sono `file.md` § sezione. Dove la
documentazione non dice niente è scritto in modo esplicito: non è dedotto dal codice né da Laravel PHP.

| # | Punto | Esito |
|---|---|---|
| 1 | Autenticazione email + password | supportato (route e pagine a carico dell'app) |
| 2 | 2FA TOTP | non supportato; ci sono i pezzi per costruirla |
| 3 | Mailer SMTP | non supportato (solo provider, transport custom possibile) |
| 4 | Code su Postgres | supportato; `SKIP LOCKED` non documentato |
| 5 | Scheduler | supportato (`schedule:run` da cron) |
| 6 | Più ruoli dallo stesso binario | supportato; nessun comando unico queue + scheduler |
| 7 | Migrazioni | parziale |
| 8 | Più connessioni o utenti DB | supportato |
| 9 | Inviti | parziale |
| 10 | Sicurezza HTTP | parziale |
| 11 | Autorizzazione su risorse annidate | parziale |
| 12 | Test su Postgres reale | supportato |
| 13 | Inertia: deferred, polling, partial reload | supportato |
| 14 | `/healthz` con controllo del DB | parziale |

## 1. Autenticazione email + password — supportato

- **Login**: `auth.Session[models.User]{}` nel gruppo `web`, poi `auth.Attempt(r, email, password, remember)`
  nel handler; errore di validazione 422/redirect se le credenziali sono sbagliate. Bcrypt con rehash
  automatico al login. `auth.Validate` + `auth.Login` per gestire da sé i login falliti (es. utenti
  sospesi). Logout con `auth.Logout`, anche degli altri dispositivi.
  → `authentication.md` § Setting up, § Attempting a login, § Handling a failed login yourself, § Logging out.
- **Registrazione**: nessun flusso pronto. «leaving the login, registration, and logout routes up to
  your application»: si crea l'utente e lo si logga con `auth.Login`.
  → `authentication.md` § Setting up, § Logging in a user you already have.
- **Reset della password**: `auth.SendResetLink`, `auth.ValidateResetToken`, `auth.ResetPassword`.
  Quattro route, quella del form si chiama `password.reset` e deve avere `{token}`. I token stanno
  nella cache di default (con più server serve uno store condiviso, `database`). Le email partono in
  coda, quindi serve un worker.
  → `passwords.md` § Preparing your application, § Routing, § Sending reset links, § Resetting the password.
- **Verifica email**: `auth.SendVerificationLink` alla registrazione, `auth.VerifyEmail` sul link
  firmato (`verification.verify` con `{id}` e `{hash}`), middleware `auth.RequireVerifiedEmail`.
  → `verification.md` § Setting up verification, § Sending verification links, § Requiring a verified email.
- Throttling del login: vedi punto 2.

## 2. 2FA TOTP — non supportato

La documentazione non parla di TOTP, 2FA o OTP (l'unica menzione è un esempio di colonna cifrata
con i «two-factor recovery codes»). Pezzi utili per costruirla:

- **Segreti cifrati**: campo `crypt.Encrypted[string]` sul modello, colonna `text`; AES-256 con MAC,
  chiave `APP_KEY`, rotazione con `APP_PREVIOUS_KEYS`. I codici di recupero come
  `crypt.Encrypted[[]string]`. → `encryption.md` § Encrypting model columns, § Lists and structs, § Rotating your encryption key.
- **Rate limit sui tentativi**: `rate.Check` prima, `rate.Hit` solo sul fallimento, `rate.Clear` al
  successo, con chiave per utente/IP. → `rate-limiting.md` § Counting only some attempts.
- **Login in due passi**: `auth.Validate` controlla la password senza loggare; `auth.Login` dopo il
  secondo fattore. → `authentication.md` § Handling a failed login yourself, § Logging in a user you already have.
- L'algoritmo TOTP (RFC 6238) e i QR code non sono documentati: vanno scritti o presi da una libreria.

## 3. Mailer — non supportato per SMTP

Mailer inclusi: `resend`, `ses`, `log` (default), `failover`. SMTP non compare nella documentazione.
Si può scrivere un transport: qualsiasi tipo con `Send(ctx, *mail.Email) error`, registrato con
`app.Mailer("nome", transport)` nel `Register` di `bootstrap/app.go`. L'esempio usa Postmark via
client HTTP; per SMTP andrebbe scritto il transport.
→ `mail.md` § Mailers, § Defining your own mailers, § Writing a transport, § Queueing mail.

## 4. Code su Postgres — supportato (`SKIP LOCKED` non documentato)

- **Driver `database`**: tabelle `jobs`, `failed_jobs`, `job_batches`, `job_batch_jobs` create da
  `queue.CreateTables(ctx)` in una migrazione. → `queues.md` § Drivers, § The jobs table.
- **Concorrenza**: «each job is claimed by only one worker», con più processi o `--concurrency=N`.
  Come viene preso il job (`FOR UPDATE SKIP LOCKED` o altro) **non è documentato**.
  → `queues.md` § Worker concurrency.
- **Retry e backoff**: metodo `JobOptions()` con `Tries` (default 1, nessun retry), `Backoff`
  (`[]time.Duration`, l'ultimo si ripete), `Timeout` (default 60 s, annulla il `ctx`), `RetryFor`,
  `MaxErrors`. → `queues.md` § Retries and timeouts, § Limiting errors.
- **Job falliti**: `failed_jobs`, metodo `Failed` sul job, `queue:failed`, `queue:retry <id>|all`,
  `queue:forget`, `queue:flush --hours=48` (anche schedulabile). → `queues.md` § Failed jobs, § Handling failures.

## 5. Scheduler — supportato (`schedule:run` da cron)

- **Produzione**: una voce di cron ogni minuto, `./app schedule:run`. I task dovuti partono insieme e
  il comando aspetta che finiscano. I minuti persi non si recuperano. `schedule:work` resta in
  esecuzione, ma è documentato solo per lo sviluppo locale.
  → `scheduling.md` § Running the scheduler, § Running the scheduler locally; `deployment.md` § Queue workers and the scheduler.
- **Sovrapposizioni**: `WithoutOverlapping()` (lock in cache, scadenza 24 h, oppure
  `WithoutOverlappingFor(d)`). Serve uno store condiviso tra processi (`database`), eventualmente
  con `s.UseCache(cache.Use("database"))`. Con più server, `OnOneRunner()`. Lock rimasti dopo un
  crash: `schedule:clear-cache`. → `scheduling.md` § Preventing overlap, § Running on one runner.
- Lavoro periodico in-process: i *ticks* (`Options.Ticks`) girano in ogni server e worker, non si
  sovrappongono e sono filtrabili per host. → `tasks.md` § Ticks, § Choosing where ticks run.

## 6. Più ruoli dallo stesso binario — supportato

Il binario senza argomenti esegue `serve`. Con un nome di comando esegue quel comando, con la stessa
configurazione: `./app` (web), `./app queue:work`, `./app schedule:run`, `./app migrate --force`.
I comandi dell'app si registrano in `commands.All`. Il server ascolta su `127.0.0.1:8000`; in un
container serve `SERVER_HOST=0.0.0.0`. Shutdown con `SIGTERM` e `SERVER_SHUTDOWN_TIMEOUT`.
La documentazione **non descrive** un comando unico che faccia sia `queue:work` sia lo scheduler:
per il ruolo `worker` servono due processi (worker sotto un process manager, scheduler da cron),
oppure un comando custom di lunga durata il cui comportamento con queue e scheduler non è documentato.
→ `lifecycle.md` § Running a command; `deployment.md` § Running the server, § Stopping gracefully, § Queue workers and the scheduler; `console.md` § Registering commands, § Long-running commands.

## 7. Migrazioni — parziale

- **SQL grezzo**: dentro una migrazione si può usare `db.Exec(ctx, ...)`. Ogni migrazione gira in
  una transazione insieme alla sua riga in `migrations`; su Postgres un errore fa rollback pulito.
  Per gli statement che non possono stare in una transazione si usa `NoTransaction: true`
  nella voce di `All`. La documentazione non nomina TimescaleDB.
  → `migrations.md` § Migration structure, § Running a migration without a transaction, § Registering migrations.
- **All'avvio**: non documentato come automatico. Si esegue `./app migrate --force` come passo del
  deploy, prima che parta la nuova versione: in produzione senza `--force` chiede conferma e fallisce.
  → `deployment.md` § Running migrations; `migrations.md` § Running migrations in production.
- **Esecuzioni concorrenti**: «`migrate` holds a database lock while it runs, so each migration still
  runs only once». → `migrations.md` § Running migrations in production.
- **Versione dello schema**: solo `migrate:status` (stato per migrazione e batch). Ogni connessione
  ha la sua tabella `migrations`, ma lo schema della tabella non è documentato e non c'è un'API
  documentata per chiedere «ci sono migrazioni pendenti?». Per `ingest` e `worker` che devono
  aspettare serve un criterio nostro. → `migrations.md` § Checking which migrations have run, § Choosing a connection.

## 8. Più connessioni o utenti DB — supportato

Connessioni nominate in `cfg.Database.Connections` (nella funzione `configure`), ognuna con il suo
URL, quindi con il suo utente, e `MaxConnections`. Si usano con `db.Connection(ctx, "nome")`, che
vale per SQL grezzo, query builder e modelli. Le connessioni si aprono al primo uso.
`migrate --database=nome`. Nei test le asserzioni su una connessione nominata usano
`OnConnection`; cosa faccia `RefreshDatabase` con una connessione nominata (test DB o URL reale)
**non è documentato**.
→ `database.md` § Defining more connections, § Using more than one database; `migrations.md` § Choosing a connection; `testing.md` § Database assertions.

## 9. Inviti — parziale

URL firmati con scadenza: `urls.TemporarySignedRoute(r, "nome", 72*time.Hour, params...)` o
`TemporarySignedRouteUntil`; sulla route il middleware `middleware.ValidateSignature{}` (403 se la
firma manca, non è valida o è scaduta) oppure `r.HasValidSignature()`. Firma con `APP_KEY`;
`signature` ed `expires` sono parametri riservati. **Uso singolo e revoca non sono documentati**:
servono una tabella degli inviti e il controllo nel handler.
→ `urls.md` § Signed URLs, § Validating signed route requests, § Responding to invalid signed routes.

## 10. Sicurezza HTTP — parziale

- **CSRF**: `ValidateCSRFToken` nel gruppo `web`. Accetta le richieste con `Sec-Fetch-Site`
  same-origin, altrimenti richiede il token di sessione (419 se manca). Il token cambia a login e
  logout. Con Inertia è già gestito. → `csrf.md` § How Laravel protects your application, § JavaScript and Inertia.
- **Cookie di sessione**: `SESSION_SECURE_COOKIE` (default: sì se la richiesta è HTTPS),
  `SESSION_SAME_SITE` (default `lax`), `SESSION_DOMAIN`, `SESSION_LIFETIME`, `SESSION_ENCRYPT`.
  I cookie sono cifrati e `HttpOnly` di default. Dietro un load balancer serve `m.Proxies`.
  → `session.md` § Configuration; `cookies.md` § Cookie attributes, § Cookies and encryption; `deployment.md` § Behind a load balancer.
- **Security header**: il middleware globale `SecurityHeaders` aggiunge solo
  `X-Frame-Options: SAMEORIGIN` e `X-Content-Type-Options: nosniff`. **HSTS, Referrer-Policy e
  Permissions-Policy non sono documentati**: vanno aggiunti con un middleware nostro.
  → `middleware.md` § Security headers.
- **CSP**: nessun header di default. C'è un esempio di middleware con nonce (`rand.Text()`,
  `vite.WithCSPNonce`) e i tag di Vite/Inertia lo usano. → `vite.md` § Content Security Policy.
- **Rate limiting per route**: `middleware.ThrottlePerMinute(n)` (anche per secondo, ora, giorno o
  `ThrottlePer`), `.WithBucket(...)`, su route, gruppi o gruppi di middleware; token bucket.
  → `rate-limiting.md` § Throttling routes, § Several limits, § Choosing a limit for each request.

## 11. Autorizzazione su risorse annidate — parziale

Policy come funzioni che restituiscono `auth.Ability[models.User]`, controllate con
`auth.Authorize(r, policies.X(&record))`. Possono interrogare il DB perché ricevono il `ctx`.
`auth.DenyAsNotFound()` risponde 404 invece di 403 («another team's private project»), utile
contro le IDOR. `auth.AuthorizeFor(r, &team, ability)` per decidere su un tipo diverso
dall'utente. Per le route annidate non c'è scoping automatico del binding: la documentazione dice di
trovare il figlio attraverso il padre («find the post through its user»), cioè nella query. I test
usano `ActingAs` con utenti diversi.
→ `authorization.md` § Writing policies, § Policy responses, § Abilities that query the database, § Checking types other than users, § Testing; `routing.md` § Models in route parameters, § Nested resources.

## 12. Test su Postgres reale — supportato

`laraveltest.RefreshDatabase` in `tests/tests.go`. Ogni package di test usa una copia numerata del DB
(`<db>_test_1`, `_2`…) costruita dalle migrazioni e ricostruita quando cambiano. Ogni client gira in
una transazione mai committata, e le transazioni dell'app diventano savepoint. Conseguenze
documentate:
- gli ID autoincrementali non ripartono;
- le righe scritte dal test non sono visibili ad altre connessioni (per esempio un worker avviato a
  parte);
- `.env.testing` sostituisce `.env`;
- `DB_CONNECTION` viene ignorato nei test.

I seed si fanno con `Seed` o `SeedOnce`; `t.Parallel()` è supportato.
→ `testing.md` § Configuring your tests, § Refreshing the database, § Seeding the database, § Database assertions; `database.md` § Testing.

## 13. Inertia: deferred props, polling, partial reload — supportato

- **Deferred props**: `inertia.Defer(fn)`, raggruppabili (`inertia.Defer(fn, "gruppo")`) e con
  `.Rescue()`. Lato client il componente `<Deferred>`, oppure `<WhenVisible>` per caricare quando
  l'elemento è visibile.
- **Partial reload**: `router.reload({ only: [...] })` con `inertia.Lazy`, `Optional`, `Always`,
  `Merge` (`.MatchOn("id")` per sostituire gli elementi già presenti), `Once`, `Scroll`.
- **Polling**: `usePoll(ms, { only: [...] })` con `start` e `stop`. In alternativa i *live props*
  aggiornati da eventi broadcast.
- I test dei partial reload sono documentati.

Gli esempi della documentazione sono in React; l'API Vue di `usePoll` e `<Deferred>` non è mostrata.
→ `inertia.md` § Deferred props, § Load when visible, § Lazy and other props, § Polling, § Live props, § Testing partial reloads.

## 14. Healthcheck — parziale

`/up` (opzione `Health` in `laravel.Routes`) risponde 200 prima di qualsiasi middleware e **non
controlla il DB**. Una route `/healthz` che verifica il DB non è documentata come funzionalità, ma
è una route normale. Va registrata tra le route `Bare` (niente sessione né CSRF) ed esegue una query
con `db.Select`/`db.Exec`, o `db.From(r).Pool()` per un `*sql.DB`. Le connessioni si aprono al primo
uso, quindi l'avvio non verifica il DB.
→ `routing.md` § The health route, § The default route files (route `Bare`); `deployment.md` § Health checks; `database.md` § Defining more connections, § Using database/sql directly.
