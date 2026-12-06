# Ronda

Alternativa self-hosted a Laravel Nightwatch: error tracking e performance monitoring che riceve i
dati dagli SDK Sentry ufficiali (sentry-laravel, sentry-javascript, sentry-react-native).

**`docs/architecture.md` è la fonte di tutte le decisioni.** Leggilo prima di lavorare su una nuova
area; se il codice deve divergere, prima si aggiorna il documento.

Stato: **fase 0** (fixture). Non anticipare il lavoro delle fasi successive.

## Layout

```
apps/web/            Laravel Go (module `app`): dashboard Inertia + Vue e worker. Ha il suo CLAUDE.md/AGENTS.md
apps/ingest/         Go puro (module `ronda/ingest`): ingestion; cmd/recorder è solo per sviluppo
pkg/telemetry/       Go puro (module `ronda/telemetry`): envelope, normalizzazione SQL, fingerprint
fixtures/            envelope reali degli SDK (vedi fixtures/README.md)
tools/sandbox/       app sandbox e runner di cattura delle fixture: codice di test, mai in build o immagini
deploy/              compose e Dockerfile
docs/                documento di architettura
go.work              unisce i tre moduli
```

Le skill di Laravel Go stanno in `apps/web/.agents/skills` (linkate in `.claude/skills`).

## Comandi

```sh
# Tutti i moduli Go, dalla radice (./... non funziona: la radice non è un modulo)
go build app/... ronda/...
go vet app/... ronda/...
go test app/... ronda/...          # i test di apps/web richiedono il DB di sviluppo

# Database di sviluppo (TimescaleDB, 127.0.0.1:5433, db `ronda`)
docker compose -f deploy/compose.dev.yml up -d --wait

# apps/web
cd apps/web && laravel migrate     # oppure go run . migrate
cd apps/web && npm run types:check && npm run check && npm run build

# pkg/telemetry: fuzzing del parser
go test ./pkg/telemetry/envelope -run '^$' -fuzz FuzzParse -fuzztime 30s

# Registratore di envelope (DSN: http://public@127.0.0.1:8099/1)
go run ./apps/ingest/cmd/recorder
```

## Regole non negoziabili

- `apps/ingest` e `pkg/telemetry`: solo standard library più `pgx`. Nessun framework.
- Laravel Go solo in `apps/web`. Per le sue API usa la documentazione inclusa nel modulo alla versione
  fissata (`.claude/skills/writing-laravel-go-apps/scripts/docs-path.sh`), mai la memoria o Laravel PHP.
  Non cambiare la versione di `go.laravel.com` senza chiedere.
- Migrazioni solo in `apps/web`, comprese quelle TimescaleDB in SQL.
- Telemetria in SQL scritto a mano dietro l'interfaccia `EventStore`: query sempre parametrizzate,
  colonne di ordinamento e filtri da una whitelist, mai interpolati.
- Ogni query sulla telemetria filtra per `project_id`.
- `web` non scrive mai sulla telemetria: legge aggregati e dettagli, gestisce i metadati.
- Frontend: mai `v-html`; messaggi, stack trace e SQL sempre come testo.
- Input ostile per costruzione: buffer, reader e decompressione sempre limitati; nessuna coda illimitata.
- Prima le fixture, poi il codice: parser e viste si testano su envelope reali in `fixtures/envelopes/`.
- Normalizzazione SQL e fingerprint con test a tabella in `pkg/telemetry`.
- Ogni fase si chiude con una review di sicurezza del codice.
- Niente nuove dipendenze (Go o npm) senza chiedere.
- Mai committare `.env` o catture non revisionate (`fixtures/_captured/`).
- Commit in stile Conventional Commits.
