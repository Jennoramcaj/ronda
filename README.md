# Ronda

Error tracking e performance monitoring self-hosted che riceve i dati dagli SDK Sentry ufficiali
(sentry-laravel, sentry-javascript), con viste pensate per Laravel in stile
Nightwatch: issue con assegnazione, alert via mail e webhook (anche per progetto) e notifiche personali,
richieste e query, N+1, HTTP in uscita, cache, trace dal browser al server,
job, comandi, scheduler, log, release health; un server MCP per Claude Code e Codex. Progetto
personale, repository privato, senza licenza.

Quattro processi da una sola immagine:
- `ingest`, Go puro, pubblico, riceve gli envelope degli SDK;
- `web`, la dashboard Laravel Go + Inertia + Vue, solo sulla tailnet;
- `worker`, alert, stati dei monitor e manutenzione;
- `mcp`, pubblico, il server MCP con le chiavi API personali (solo `POST /mcp` e `/healthz`).

Il database è PostgreSQL con TimescaleDB, come risorsa separata di Coolify.

**Stato:** fasi 0–4 (fino alla 4E, il server MCP) complete su `main`, pronto per il primo deploy; dopo,
i gate in `docs/gates.md`.

## Documenti

| Documento | Per |
|---|---|
| [`docs/architecture.md`](docs/architecture.md) | come è fatto e perché: la fonte delle decisioni |
| [`docs/deploy.md`](docs/deploy.md) | il primo deploy su Coolify, passo per passo, e i dettagli |
| [`docs/operations.md`](docs/operations.md) | aggiornamenti, rollback, backup, retention, problemi, comandi |
| [`docs/gates.md`](docs/gates.md) | cosa verificare dopo il primo deploy, in ordine |
| [`docs/gate-fase-2.md`](docs/gate-fase-2.md) | il confronto con Nightwatch |
| [`docs/mcp.md`](docs/mcp.md) | chiavi API, Claude Code e Codex, strumenti del server MCP |
| [`docs/security-review.md`](docs/security-review.md) | la review di sicurezza indipendente prima del deploy |
| [`apps/ingest/README.md`](apps/ingest/README.md) | configurazione, endpoint e permessi di ingest |
| [`fixtures/README.md`](fixtures/README.md) | come si catturano le fixture degli SDK |
| [`CLAUDE.md`](CLAUDE.md) | regole e comandi per lo sviluppo |

## Sviluppo

Requisiti: Go 1.27+, Node 22+, Docker.

```sh
# Database (TimescaleDB su 127.0.0.1:5433) e Mailpit (http://127.0.0.1:8025)
docker compose -f deploy/compose.dev.yml up -d --wait

# Dashboard e worker: http://localhost:8000, il primo account registrato è l'admin dell'istanza
cd apps/web
cp .env.example .env && laravel key:generate
npm ci
laravel migrate
laravel dev
# Mail su Mailpit: MAIL_MAILER=smtp MAIL_HOST=127.0.0.1 MAIL_PORT=1025 MAIL_ENCRYPTION=none

# Ingest su http://127.0.0.1:8090, dalla radice (una volta: alter role ronda_ingest login password 'ronda_ingest';)
RONDA_DATABASE_URL=postgres://ronda_ingest:ronda_ingest@127.0.0.1:5433/ronda go run ./apps/ingest/cmd/ingest

# Server MCP su http://127.0.0.1:8095/mcp, da apps/web; la chiave da Settings → API keys (docs/mcp.md)
go run . ronda:mcp

# Progetto e DSN da console, da apps/web (--owner per un'organizzazione nuova)
go run . ronda:project:create --org=Acme --owner=tu@example.com --project=Shop --platform=laravel

# Dati veri: le sandbox mandano i loro scenari a un DSN
SANDBOX_DSN=http://<chiave>@host.docker.internal:8090/<id> tools/sandbox/capture-laravel.sh

# Test (quelli di apps/web e gli integration test di ingest usano il database di sviluppo)
go test app/... ronda/...
RONDA_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5433/ronda go test ronda/ingest/...
cd apps/web && npm run types:check && npm run check
```

Gli altri comandi (fuzzing, benchmark, fotografia dello schema, prova di produzione in locale) sono in
[`CLAUDE.md`](CLAUDE.md).
