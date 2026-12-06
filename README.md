# Ronda

Error tracking e performance monitoring self-hosted, con viste in stile Laravel Nightwatch, che riceve
i dati dagli SDK Sentry ufficiali. Un servizio di ingestion in Go puro, una dashboard Laravel Go +
Inertia + Vue, un database Postgres con TimescaleDB.

**Stato: in sviluppo — fase 0** (registratore di envelope e fixture). Non ancora utilizzabile.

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

# Registratore di envelope, dalla radice (DSN: http://public@127.0.0.1:8099/1)
go run ./apps/ingest/cmd/recorder
```

Come catturare le fixture: [`fixtures/README.md`](fixtures/README.md).

## Licenza

Da definire (FSL-1.1-ALv2 o AGPL-3.0).
