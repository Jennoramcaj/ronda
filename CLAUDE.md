# Ronda

Alternativa self-hosted a Laravel Nightwatch: error tracking e performance monitoring che riceve i
dati dagli SDK Sentry ufficiali (sentry-laravel, sentry-javascript).

**`docs/architecture.md` è la fonte di tutte le decisioni.** Leggilo prima di lavorare su una nuova
area; se il codice deve divergere, prima si aggiorna il documento.

**Stato: pronto per il primo deploy** (tag `v0.1.0`). Le fasi 0–4 sono complete su `main`; Ronda non è
ancora in produzione. Il primo deploy segue `docs/deploy.md` (la sequenza in cima); dopo si verificano in
ordine i gate delle fasi 1, 2 e 3 (`docs/gates.md`), e le operazioni ricorrenti sono in
`docs/operations.md`. Progetto personale, repository privato, senza licenza. Si lavora su `main`, con un
commit per step; niente branch per le fasi.

Cosa c'è: errori, issue (unione compresa) e alert; transaction e span con aggregati continui, viste di
performance e trace (`apps/web/telemetry`, `Range` sceglie gli aggregati); job, comandi, scheduler (stato
dei monitor solo dal tick `monitors.evaluate` del worker) e log; release health dalle sessioni (`did` solo
come hash con il progetto); l'ultimo evento di ogni issue resta oltre la retention (`issue_last_events`,
scritto da ingest al più una volta l'ora, con un tetto per progetto); area admin `/admin` (retention di istanza, Storage, Users). **Timestamp
vecchi:** dopo la correzione dell'orologio con `sent_at` (oltre 55 minuti), un evento o una sessione più
vecchi di 24 ore (`store.LateAfter`) si salvano alla ricezione, le righe delle altre hypertable si
scartano (`too_old`), anche span per span: nessuna riga finisce in un chunk compresso. **Batch:** le
righe che il database rifiuta (SQLSTATE 22, 23, 54) costano solo il loro envelope, non il batch degli
altri progetti; un progetto oltre un quarto del buffer aggiunge solo sotto i tre quarti.
**Persone:** inviti con scadenza scelta e link rigenerabile; assegnazione anche di gruppo
(`issues.assigned_by`); assegnazioni e cambi di stato manuali scrivono `issue_activity` (con `actor_id` e
`data`) nella transazione dell'azione, e il tick dell'outbox li manda ai webhook di progetto
(`alert_channels.project_id`, con una regola legata al canale, "new issue" sempre attivo) e come mail
personali (`alert_deliveries.user_id`, solo a membri, preferenze in `notification_settings`). **Periodo:**
`from`/`to` scelti trascinando sui grafici (`telemetry.CustomRange`, arrotondato come i preset).
**Server MCP** (4E, `docs/mcp.md`): la route `POST /mcp` di `web` (`routes.MCP`, `Bare`: niente
sessione, cookie né CSRF), sullo stesso dominio della dashboard; SDK
`github.com/modelcontextprotocol/go-sdk` stateless, nessun OAuth. **Tutto pubblico** (4F): dashboard e
ingest dietro il proxy di Coolify, nessuna VPN né porte sull'host; in produzione il primo utente si
registra con il token di setup che `web` scrive nel log (`services.SetupToken`); login limitati anche per
indirizzo, e il browser già entrato con un'email (cookie `ronda_device`) salta il limite per email. Chiavi API personali (`api_keys`,
solo sha256, scadenza obbligatoria, permessi = chiave ∩ utente attuale a ogni richiesta), registro in
`api_key_calls` (30 giorni, tick `api.prune`). Strumenti in `apps/web/mcp`, scritture con le stesse azioni
della UI (`actions.Actor` porta "via API key" e la nota nella cronologia).

La 4C ha chiuso la preparazione: documento di architettura riscritto come stato attuale con il registro
delle decisioni, catena di migrazioni riscritta (schema identico, `docs/notes/migrations-4c.md`) e da qui
solo additiva, dipendenze aggiornate, review di sicurezza indipendente (`docs/security-review.md`),
prova generale del deploy. La 4E ha aggiunto il server MCP con la sua review (`docs/security-review.md`,
4E). La 4D ha aggiunto, prima del deploy, Laravel Go 0.3.0, le funzioni sopra
sulle persone e sul periodo e la loro review (`docs/security-review.md`, 4D); nessun supporto dedicato a
React Native (resta l'etichetta della piattaforma). Non anticipare lavoro nuovo senza un prompt di fase.

## Layout

```
apps/web/            Laravel Go (module `app`): dashboard Inertia + Vue e worker. Ha il suo CLAUDE.md/AGENTS.md
apps/ingest/         Go puro (module `ronda/ingest`): cmd/ingest e internal/ per dominio; cmd/recorder, cmd/fixtures e cmd/replay solo sviluppo
pkg/telemetry/       Go puro (module `ronda/telemetry`): envelope, event (parsing, scrubbing, fingerprint)
fixtures/            envelope reali degli SDK (vedi fixtures/README.md)
tools/sandbox/       app sandbox e runner di cattura delle fixture: codice di test, mai in build o immagini
deploy/              Dockerfile, compose per Coolify e per la prova locale, db-setup.sql, restore-test.sh
.github/workflows/   CI (test, controlli, immagine su ghcr.io) e deploy manuale su Coolify
docs/                architettura (la fonte delle decisioni), deploy, operazioni, gate, review di sicurezza, note
go.work              unisce i tre moduli
```

Le skill di Laravel Go stanno in `apps/web/.agents/skills` (linkate in `.claude/skills`).

## Comandi

```sh
# Tutti i moduli Go, dalla radice (./... non funziona: la radice non è un modulo)
go build app/... ronda/...
go vet app/... ronda/...
go test app/... ronda/...          # i test di apps/web richiedono il DB di sviluppo

# Database di sviluppo (TimescaleDB, 127.0.0.1:5433, db `ronda`) e Mailpit (SMTP 127.0.0.1:1025,
# posta su http://127.0.0.1:8025)
docker compose -f deploy/compose.dev.yml up -d --wait

# apps/web
cd apps/web && laravel migrate     # oppure go run . migrate
cd apps/web && npm run types:check && npm run check && npm run build

# Dashboard: http://localhost:8000 (il primo account registrato è l'admin dell'istanza).
# `laravel dev` avvia anche il worker (`queue:work`), dove girano i tick degli alert.
# Per mandare le mail a Mailpit: MAIL_MAILER=smtp MAIL_HOST=127.0.0.1 MAIL_PORT=1025 MAIL_ENCRYPTION=none
cd apps/web && laravel dev

# Worker da solo (job in coda + tick alerts.outbox, alerts.deliver, alerts.prune, monitors.evaluate)
cd apps/web && go run . queue:work
# Un giro di valutazione dei monitor, outbox e consegne, subito (debug)
cd apps/web && go run . ronda:alerts:run

# Unire issue da console (stessa azione della UI: restano nella più vecchia)
cd apps/web && go run . ronda:issues:merge --project=<id> --issues=<id>,<id>

# Server MCP: /mcp della dashboard (la chiave da Settings → API keys, i comandi per i client nel
# dialog). Claude Code: claude mcp add --transport http ronda http://localhost:8000/mcp --header "Authorization: Bearer <chiave>"

# Progetto e chiave DSN da console (stesso codice della UI; --owner serve per un'organizzazione nuova)
cd apps/web && go run . ronda:project:create --org=Acme --owner=tu@example.com --project=Shop --platform=laravel [--origins=https://app.example.com]

# Ingest (http://127.0.0.1:8090). ronda_ingest nasce NOLOGIN: in sviluppo, una volta,
#   alter role ronda_ingest login password 'ronda_ingest';
RONDA_DATABASE_URL=postgres://ronda_ingest:ronda_ingest@127.0.0.1:5433/ronda go run ./apps/ingest/cmd/ingest

# Fotografia dello schema prodotto dalle migrazioni su un database vuoto (lo ricrea), da confrontare con
# docs/notes/schema-snapshot.txt dopo una migrazione nuova
tools/schema-snapshot.sh ronda_snapshot > /tmp/schema.txt && diff docs/notes/schema-snapshot.txt /tmp/schema.txt

# Normalizzatore degli eventi della dashboard: fuzzing
cd apps/web && go test ./telemetry -run '^$' -fuzz FuzzEventView -fuzztime 30s

# Test d'integrazione di ingest: ricreano il db ronda_ingest_test, applicano le migrazioni di apps/web
# con `go run . migrate` e si collegano con role=ronda_ingest. Senza la variabile vengono saltati.
# Il test end-to-end degli alert usa Mailpit, ed è saltato se Mailpit non risponde.
RONDA_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5433/ronda go test ronda/ingest/...

# pkg/telemetry: fuzzing dei parser
go test ./pkg/telemetry/envelope -run '^$' -fuzz FuzzParse -fuzztime 30s
go test ./pkg/telemetry/event -run '^$' -fuzz FuzzParseEvent -fuzztime 30s

# CI (GitHub Actions, .github/workflows/ci.yml): a ogni push gofmt, vet, test con TimescaleDB, frontend,
# govulncheck e npm audit; se passano, l'immagine ghcr.io/jennoramcaj/ronda:<sha> (e :latest su main).
# Gli stessi controlli in locale prima del push. La CI non ha .env né public/build: i test non devono
# dipendere da nessuno dei due (APP_URL viene dai default di tests.New).
test -z "$(gofmt -l apps/web apps/ingest pkg | grep -v node_modules)"
go vet app/... ronda/...
RONDA_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5433/ronda go test app/... ronda/... -count=1
for m in apps/web apps/ingest pkg/telemetry; do (cd $m && go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...); done
(cd apps/web && npm audit --audit-level=low)
GOWORK=off go run github.com/rhysd/actionlint/cmd/actionlint@latest   # dopo aver toccato i workflow
# Esito delle run e log dei job falliti
gh run list --limit 5
gh run watch <id> --exit-status
gh run view <id> --log-failed
# Deploy su Coolify (.github/workflows/deploy.yml): manuale, solo da main e dopo una run ci verde;
# segreti COOLIFY_WEBHOOK e COOLIFY_TOKEN nell'environment production
gh workflow run deploy.yml --ref main

# Immagine e prova di produzione in locale (dashboard http://localhost:18080, ingest 127.0.0.1:18090,
# MCP http://localhost:18080/mcp, Mailpit http://127.0.0.1:18025). La guida di deploy su Coolify è docs/deploy.md.
docker build -f deploy/Dockerfile --build-arg VERSION=$(git rev-parse --short HEAD) -t ronda:local .
cp deploy/local.env.example deploy/local.env   # una volta, poi APP_KEY
docker compose -p ronda-local -f deploy/compose.yml -f deploy/compose.local.yml --env-file deploy/local.env up -d --build
deploy/restore-test.sh                          # backup e ripristino con pre/post restore

# Registratore di envelope (DSN: http://public@127.0.0.1:8099/1)
go run ./apps/ingest/cmd/recorder

# Benchmark di ingest: transaction a ritmo costante (apps/ingest/README.md); gli aggregati sono nello
# schema `aggregates` (per esempio `aggregates.transaction_stats_1m`)
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <chiave> -rate 800 -spans 30
# Dati per le viste: una fixture con i suoi span (-spans -1), durate variabili
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <chiave> -rate 3 -spans -1 \
  -fixture fixtures/envelopes/sentry.php.laravel/4.31.0/n-plus-one-transaction.envelope -duration 10m
go test ./pkg/telemetry/normalize -run '^$' -fuzz FuzzNormalizeSQL -fuzztime 30s
go test ./pkg/telemetry/normalize -run '^$' -fuzz FuzzNormalizeURL -fuzztime 30s
cd apps/web && go test ./telemetry -run '^$' -fuzz FuzzBuildTrace -fuzztime 30s   # waterfall con genitori ostili
go test ./pkg/telemetry/event -run '^$' -fuzz FuzzParseTransaction -fuzztime 30s
go test ./pkg/telemetry/event -run '^$' -fuzz FuzzParseCheckIn -fuzztime 30s
go test ./pkg/telemetry/event -run '^$' -fuzz FuzzParseLogs -fuzztime 30s
# Log a ritmo costante: envelope con un item di 100 log (body ~200 byte, 5 attributi)
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <chiave> -rate 200 -logs 100 -duration 60s
```

## Regole non negoziabili

- `apps/ingest` e `pkg/telemetry`: solo standard library più `pgx`; in `apps/ingest` anche i decoder
  `andybalholm/brotli` e `klauspost/compress/zstd` (la standard library non ha `br` né `zstd`). Nessun framework.
- `ronda_ingest` ha solo i permessi elencati, con il motivo, in `apps/ingest/README.md`: ogni nuova colonna
  letta o scritta da ingest vuole il suo `GRANT` nella migrazione e la sua riga in quella tabella
  (`TestIntegrationIngestGrants` le confronta).
- Laravel Go solo in `apps/web`. Per le sue API usa la documentazione inclusa nel modulo alla versione
  fissata (`.claude/skills/writing-laravel-go-apps/scripts/docs-path.sh`), mai la memoria o Laravel PHP.
  Non cambiare la versione di `go.laravel.com` senza chiedere.
- Migrazioni solo in `apps/web`, comprese quelle TimescaleDB in SQL.
- Colonne temporali sempre `timestamptz`: lo schema builder scrive `timestamp`, quindi dopo `schema.Create`
  si chiama `withTimeZone` (tranne le tabelle interne del framework: cache, code, sessioni).
- Telemetria in SQL scritto a mano dietro l'interfaccia `EventStore`: query sempre parametrizzate,
  colonne di ordinamento e filtri da una whitelist, mai interpolati.
- Ogni query sulla telemetria filtra per `project_id`.
- `web` non scrive mai sulla telemetria: legge aggregati e dettagli, gestisce i metadati.
- Frontend: mai `v-html`; messaggi, stack trace e SQL sempre come testo.
- Input ostile per costruzione: buffer, reader e decompressione sempre limitati; nessuna coda illimitata.
- Prima le fixture, poi il codice: parser e viste si testano su envelope reali in `fixtures/envelopes/`.
  Nei test di ingest le fixture si leggono con `readFile`, che le sposta in blocco a "adesso" (`retime`):
  le regole di produzione su righe vecchie, retention e orologio restano attive in tutti i test.
- Normalizzazione SQL e fingerprint con test a tabella in `pkg/telemetry`.
- Ogni fase si chiude con una review di sicurezza del codice.
- Niente nuove dipendenze (Go o npm) senza chiedere.
- Mai committare `.env`, `deploy/local.env` o catture non revisionate (`fixtures/_captured/`).
- L'immagine resta distroless, nonroot e senza shell: healthcheck e avvio sono sottocomandi dei binari
  (`ronda:web`, `ronda:worker`, `ronda:healthcheck`, `ronda-ingest healthcheck`). Ogni nuova variabile
  di produzione va in `deploy/ronda.env.example` e in `deploy/compose.yml`.
- Migrazioni **solo additive**, da qui in poi: la catena è stata riscritta pulita nella 4C, prima del
  primo deploy, e non si correggono più quelle esistenti. Una migrazione nuova aggiunge tabelle e colonne,
  mai le toglie o le rinomina insieme al codice che smette di usarle (si tolgono in una release
  successiva), perché il rollback all'immagine precedente deve restare possibile. Una colonna nuova letta
  o scritta da ingest porta il suo `GRANT` nella stessa migrazione. `tools/schema-snapshot.sh` fotografa
  lo schema prodotto dalla catena (confronto in `docs/notes/migrations-4c.md`).
- Commit in stile Conventional Commits.

## Convenzioni della dashboard (`apps/web`)

- Logica di dominio in `actions/` (usata da handler e comandi); handler sottili in `handlers/<risorsa>`.
- Policy nel file del modello (`models/organization.go`): `404` (`auth.DenyAsNotFound`) a chi non è membro,
  `403` a un membro senza ruolo. Le route `/orgs/{organization}` passano dal middleware
  `middleware.Organization`, che applica `ViewOrganization`; ogni handler che modifica controlla anche la
  sua ability. I figli si cercano sempre attraverso il padre (`projects.Find`, chiavi per `project_id`).
- Le azioni sensibili stanno dietro `middleware.RequirePassword` sul server e `ConfirmsPassword` in UI.
- Ogni nuova route va aggiunta alla matrice di `tests/feature/access_matrix_test.go`.
- Ogni nuova tabella di telemetria va cancellata anche da `jobs.DeleteProject`.
- La telemetria si legge solo da `apps/web/telemetry`: SQL scritto a mano, `project_id` in ogni query,
  ordinamenti e filtri da whitelist (un valore fuori whitelist torna al default). Le issue si cercano
  attraverso il progetto (`issues.Find`), gli eventi attraverso il fingerprint della issue.
- Un evento arriva al frontend solo come `telemetry.EventView`, struttura fissa e troncata: mai il
  payload o sue parti in altre props. Nuovi campi dell'evento si aggiungono lì, con un limite.
- Le select sono sempre `SelectField` (la Select di shadcn-vue, `components/ui/select`), mai `<select>` nativa né
  NativeSelect.
- Layout: sidebar di shadcn-vue (`components/ui/sidebar`, richiudibile a icone, stato nel cookie `sidebar_state`);
  i filtri delle viste (`ViewFilters`) vanno con un `Teleport` in `#page-filters`, nella barra in alto. Un componente
  shadcn-vue nuovo si aggiunge controllando `package.json` dopo la CLI: il registry della sidebar dichiara il
  pacchetto npm `cn` (sbagliato: è `cn` di `@/lib/utils`), da non installare.
- I grafici usano ECharts con import mirati (`resources/js/lib/echarts.ts`), caricati in modo asincrono;
  le dimensioni vanno su un contenitore, perché lo stile di `vue-echarts` vince sulle utility Tailwind.
- I test che hanno bisogno di eventi li inseriscono dalle fixture vere con `storeEvent`
  (`tests/feature/telemetry_helpers_test.go`), che passa da `ronda/telemetry/event`.
- Il lavoro periodico è un tick in `commands/alerts.go` con `When: host.IsWorker()`: mai in `web`.
  Le righe condivise tra worker si prendono con `FOR UPDATE SKIP LOCKED`. Il tempo dei tick viene da
  `date.Now(ctx)` passato come parametro, mai `now()` nell'SQL, così i test usano l'orologio finto.
- Lo stato dei monitor lo scrive solo il worker (`actions.EvaluateMonitors`); ingest ha i `GRANT` solo
  per configurazione e ultimo check-in. Le attività di monitor e issue diventano consegne separate.
- I test della dashboard girano in una transazione (`RefreshDatabase`): la concorrenza tra worker si
  prova negli integration test di ingest, con processi `ronda:alerts:run` veri.
- **Server MCP** (`apps/web/mcp`): ogni strumento si registra con `addTool` (permesso di scrittura,
  registro della chiamata, errori senza dettagli); i progetti si risolvono solo tra le organizzazioni della
  chiave (`call.project`), le issue sempre attraverso il progetto (`call.issue`). Ogni testo che viene da un
  SDK (o una nota scritta via API) esce con `sdkText`/`sdkBlock`, mai concatenato a mano; nomi di utenti e
  progetti con `plain`. Le scritture passano dalle azioni della UI con `actions.Actor` e i loro limiti
  (`actions.CountIssueChange`); le mail le manda il worker. `/mcp` resta senza sessione: niente
  `ActingAs`/`auth.Session` sul suo percorso, l'identità è solo la chiave (`mcp.Access`), con un test in
  `mcp_endpoint_test.go`.
- Le richieste HTTP verso URL scelti dagli utenti passano solo da `services.From(ctx).Webhooks`
  (`support/webhook`): IP risolto controllato alla connessione, niente redirect, niente proxy. Gli errori
  e `last_error` non contengono mai l'URL di un webhook (`actions.MaskURL`).
- Testo che arriva dagli SDK (titoli, culprit) non entra mai in un header di mail; Slack e Discord lo
  ricevono neutralizzato (`slackEscape`, `discordEscape`).
- Nuove mail: mailable in `mails/`, vista in `resources/views/mails/` sopra `mails.base`.
- Token e segreti da `crypto/rand`; nel database solo hash (sha256) o valori cifrati (`crypt.Encrypted`).
- Mai `web.Redirect` verso URL presi dall'input; `web.Back` usa il Referer, che `middleware.SameOriginReferer`
  accetta solo dallo stesso host.
