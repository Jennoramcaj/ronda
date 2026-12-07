# Ronda

Error tracking e performance monitoring self-hosted, con viste in stile Laravel Nightwatch, che riceve
i dati dagli SDK Sentry ufficiali. Un servizio di ingestion in Go puro, una dashboard Laravel Go +
Inertia + Vue, un database Postgres con TimescaleDB.

**Stato: in sviluppo — fase 1A.** L'ingestion riceve eventi e client report dagli SDK Sentry e li
raggruppa in issue; non c'è ancora una UI. Non ancora utilizzabile in produzione.

L'architettura e le fasi sono descritte in [`docs/architecture.md`](docs/architecture.md).

## Sviluppo

Requisiti: Go 1.27+, Node 22+, Docker.

```sh
# Database (TimescaleDB su 127.0.0.1:5433)
docker compose -f deploy/compose.dev.yml up -d --wait

# Dashboard
cd apps/web
cp .env.example .env && laravel key:generate
npm ci
laravel migrate
laravel dev

# Progetto e DSN (da apps/web), poi ingest su http://127.0.0.1:8090 (dalla radice)
go run . ronda:project:create --org=Acme --project=Shop --platform=laravel
# una volta: alter role ronda_ingest login password 'ronda_ingest';
RONDA_DATABASE_URL=postgres://ronda_ingest:ronda_ingest@127.0.0.1:5433/ronda go run ./apps/ingest/cmd/ingest

# Registratore di envelope, dalla radice (DSN: http://public@127.0.0.1:8099/1)
go run ./apps/ingest/cmd/recorder
```

Configurazione di ingest (variabili d'ambiente, con i default): `RONDA_INGEST_ADDR` (`127.0.0.1:8090`),
`RONDA_DATABASE_URL` (obbligatoria, come `ronda_ingest`), `RONDA_MAX_BODY_BYTES` (1 MB),
`RONDA_MAX_DECOMPRESSED_BYTES` (10 MB), `RONDA_MAX_ITEM_BYTES` (1 MB), `RONDA_MAX_ITEMS` (100),
`RONDA_KEY_REFRESH` (`30s`), `RONDA_EVENTS_RETENTION` (`720h`), `RONDA_FLUSH_INTERVAL` (`500ms`),
`RONDA_FLUSH_ROWS` (1000), `RONDA_BUFFER_ROWS` (10000), `RONDA_BUFFER_BYTES` (64 MB),
`RONDA_WRITE_RETRIES` (3), `RONDA_SHUTDOWN_TIMEOUT` (`15s`), `RONDA_MAX_CONCURRENT` (32),
`RONDA_IP_PER_MINUTE` (600), `RONDA_RATE_LIMIT_KEYS` (100000), `RONDA_TRUSTED_PROXIES` (CIDR separati da
virgola; solo da questi si legge `X-Forwarded-For`).

Come catturare le fixture: [`fixtures/README.md`](fixtures/README.md). I runner della sandbox accettano
`SANDBOX_DSN` per mandare gli scenari a un ingest locale invece che al registratore.

## Licenza

Da definire (FSL-1.1-ALv2 o AGPL-3.0).
