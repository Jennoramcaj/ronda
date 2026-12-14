# Ronda

Error tracking e performance monitoring self-hosted, con viste in stile Laravel Nightwatch, che riceve
i dati dagli SDK Sentry ufficiali. Un servizio di ingestion in Go puro, una dashboard Laravel Go +
Inertia + Vue, un database Postgres con TimescaleDB.

**Stato: fasi 1, 2, 3, 4A e 4B complete su `main`, non ancora in produzione.** Il primo deploy avviene dopo
la fase 4; da lì si verificano in ordine i gate delle fasi 1, 2 e 3. Le fasi: errori, issue e alert;
transaction e span con le viste di performance in stile Nightwatch (richieste e route, query, N+1, HTTP
in uscita, cache) sopra aggregati continui di TimescaleDB e la trace dal browser al server; job in coda
con i tentativi, comandi, scheduler (check-in, run mancati e alert) e log strutturati con ricerca; nella
4A il debito tecnico, con la pagina Usage per i dati scartati; nella 4B la release health (sessioni,
crash-free), l'unione delle issue e l'area admin dell'istanza con retention, spazio e utenti.
L'ingestion riceve eventi e client report dagli SDK Sentry e li raggruppa in issue. La dashboard ha
account con 2FA facoltativa, organizzazioni, membri, inviti, progetti e chiavi DSN, la lista e il
dettaglio delle issue, e gli alert su nuove issue e regressioni via email (SMTP) e webhook. Si
installa su Coolify con un'immagine distroless pubblicata dalla CI GitLab.

## Installazione

La guida passo per passo è [`docs/deploy.md`](docs/deploy.md): database TimescaleDB come risorsa
Coolify, risorsa Compose con `deploy/compose.yml` e le variabili di `deploy/ronda.env.example`,
dashboard sulla tailnet con `tailscale serve`, ingest su un dominio pubblico, backup e ripristino,
aggiornamenti e migrazione da GlitchTip. `deploy/compose.local.yml` prova la stessa configurazione in
locale.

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
laravel dev          # http://localhost:8000: il primo account registrato è l'admin dell'istanza

# Le mail (reset, inviti, cambio email, alert) passano dal mailer `log` finché non imposti
# MAIL_MAILER=smtp: con Mailpit (nel compose di sviluppo) MAIL_HOST=127.0.0.1, MAIL_PORT=1025,
# MAIL_ENCRYPTION=none, e la posta si legge su http://127.0.0.1:8025. `laravel dev` avvia anche il
# worker, che invia mail in coda e alert. Il link d'invito si vede anche nella UI, una volta.

# In alternativa alla UI, progetto e DSN da console (da apps/web; --owner per un'organizzazione nuova)
go run . ronda:project:create --org=Acme --owner=tu@example.com --project=Shop --platform=laravel

# Ingest su http://127.0.0.1:8090 (dalla radice)
# una volta: alter role ronda_ingest login password 'ronda_ingest';
RONDA_DATABASE_URL=postgres://ronda_ingest:ronda_ingest@127.0.0.1:5433/ronda go run ./apps/ingest/cmd/ingest

# Registratore di envelope, dalla radice (DSN: http://public@127.0.0.1:8099/1)
go run ./apps/ingest/cmd/recorder
```

Configurazione, endpoint, limiti noti e permessi del ruolo `ronda_ingest`:
[`apps/ingest/README.md`](apps/ingest/README.md).

Come catturare le fixture: [`fixtures/README.md`](fixtures/README.md). I runner della sandbox accettano
`SANDBOX_DSN` per mandare gli scenari a un ingest locale invece che al registratore.

## Licenza

Da definire (FSL-1.1-ALv2 o AGPL-3.0).
