# Ronda — documento di architettura

> Versione markdown del documento di progetto del 6 dicembre 2026. È la fonte delle decisioni:
> se il codice deve divergere da qui, prima si aggiorna questo documento.

## Obiettivo e posizionamento

Un tool open source e self-hosted di error tracking e performance monitoring, con viste pensate per
Laravel in stile Nightwatch, che riceve i dati dagli SDK Sentry ufficiali. Gira su Coolify con un
footprint di poche centinaia di MB (servizi Go + Postgres), senza ClickHouse, Kafka o Redis obbligatori.

**Per chi:** sviluppatori e agenzie che gestiscono più app Laravel, con i relativi frontend Vue/React
e app mobile, e vogliono monitorarle da un'unica istanza propria, senza costi a evento.

|                                       | Ronda                      | Laravel Nightwatch | Rustrak                          | GlitchTip                  |
|---------------------------------------|----------------------------|--------------------|----------------------------------|----------------------------|
| Hosting                               | Self-hosted                | SaaS               | Self-hosted                      | Self-hosted o SaaS         |
| Raccolta dati                         | SDK Sentry                 | Agent Nightwatch   | SDK Sentry                       | SDK Sentry                 |
| Viste Laravel (query, N+1, job, scheduler) | Sì                    | Sì                 | No, viste generiche per endpoint | No                         |
| Cosa monitora                         | Ogni linguaggio con SDK Sentry | Solo Laravel   | Ogni linguaggio con SDK Sentry   | Ogni linguaggio con SDK Sentry |

**Fuori scope:** session replay, profiling, uptime monitoring (coperto da strumenti dedicati come Uptime Kuma).

## Architettura

Tre servizi separati, costruiti dalla stessa immagine, attorno a un solo database.
Solo `ingest` è esposto su internet; dashboard e database restano privati.

```
App Laravel (sentry-laravel)             ─┐
Frontend Vue o React (sentry-javascript) ─┼─► ingest ──────────────► Postgres + TimescaleDB
App mobile (sentry-react-native)         ─┘   Go puro, pubblico        hypertable eventi e span
                                              limiti, rate limit,      aggregati a 1 minuto
                                              parsing, COPY a batch    retention e compressione
                                                                          ▲            ▲
Browser (rete Tailscale) ──────────────► web ─────────────────────────────┘            │ issue e alert
                                         Laravel Go + Inertia + Vue                     ▼
                                         dashboard e impostazioni,               worker
                                         solo via Tailscale                      Laravel Go: code, scheduler,
                                                                                 raggruppa le issue,
                                                                                 alert email e webhook
```

Gli SDK inviano gli envelope a `ingest`, che li valida e li scrive a batch; `worker` trasforma gli
eventi in issue e invia gli alert; `web` legge aggregati e dettagli per la dashboard.

- **ingest** si scala e si riavvia da solo: un deploy della dashboard non fa perdere eventi.
- **worker** isola il lavoro pesante (raggruppamento, alert, manutenzione) dal percorso di scrittura.
- **web** non scrive mai sulla telemetria: legge aggregati e dettagli e gestisce i metadati.

## Stack tecnologico

Go per tutto il backend, Laravel Go dove serve un framework (dashboard e worker), Go puro dove conta
solo la velocità (ingestion). Un solo database: Postgres con TimescaleDB.

| Componente          | Tecnologia                                  | Note |
|---------------------|---------------------------------------------|------|
| Dashboard (backend) | Laravel Go 0.x, Go 1.27+                    | Beta dal 2 dicembre 2026: versione fissata in `go.mod`, aggiornamenti solo manuali |
| Dashboard (frontend)| Inertia v3 + Vue 3 + TypeScript + Tailwind CSS | Inertia è integrato in Laravel Go; nessuna API REST separata per la UI |
| Grafici             | Apache ECharts (`vue-echarts`)              | Serie temporali, istogrammi di latenza, waterfall degli span |
| Ingestion           | Go standard library (`net/http`) + `pgx`    | Nessun framework: parsing envelope, validazione, scrittura a batch con `COPY` |
| Worker              | Laravel Go (code e scheduler)               | Raggruppamento issue, alert, manutenzione; coda su Postgres, niente Redis |
| Database            | PostgreSQL 17 + TimescaleDB                 | Hypertable per eventi e span, continuous aggregates, retention e compressione native |
| Test                | `go test` + fixture di envelope reali       | Fixture catturate da sentry-laravel, sentry-javascript, sentry-react-native |
| Container           | Dockerfile multi-stage, immagine finale distroless | Una sola immagine, tre comandi di avvio (`ingest`, `worker`, `web`) |

TimescaleDB: le funzioni usate (continuous aggregates, retention e compressione) sono sotto Timescale
License, gratuita per il self-hosting. Vieta solo di offrire TimescaleDB stesso come database-as-a-service,
quindi non limita questo progetto.

## Ingestion: protocollo Sentry

Il servizio di ingestion parla il protocollo Sentry, quindi le app si collegano installando l'SDK
ufficiale e impostando il DSN: nessun pacchetto proprietario da mantenere.
Riferimento del protocollo: https://develop.sentry.dev

### Endpoint e autenticazione

- `POST /api/{project_id}/envelope/`: endpoint principale, usato da tutti gli SDK moderni.
- DSN nel formato `https://<public_key>@ingest.<dominio>/<project_id>`; chiave letta dall'header
  `X-Sentry-Auth` o dal parametro `sentry_key`.
- Body in chiaro o compresso `gzip`; CORS abilitato solo per le origini consentite dal progetto
  (serve agli SDK browser).
- Risposte: `200` con l'id dell'evento; `429` con `Retry-After` e `X-Sentry-Rate-Limits` quando il
  progetto supera il limite, così l'SDK rallenta da solo.

### Tipi di item

| Item                                    | Uso                                           | Fase |
|-----------------------------------------|-----------------------------------------------|------|
| `event`                                 | Eccezioni e messaggi → issue                  | 1 |
| `transaction`                           | Richieste HTTP, job, comandi con i loro span  | 2 |
| `span` (v2, `application/vnd.sentry.items.span.v2+json`) | Span in streaming: default di sentry-javascript 11 | 2 |
| `check_in`                              | Monitor dello scheduler                       | 3 |
| `log`                                   | Log strutturati                               | 3 |
| `session`, `sessions`                   | Release health (sessioni senza crash)         | 4 |
| `client_report`                         | Eventi scartati dall'SDK: contati, non salvati| 1 |
| Altri (`attachment`, `profile`, `replay_*`) | Accettati con `200` e scartati            | — |

### Da Sentry alle viste in stile Nightwatch

| Vista                           | Dato Sentry da cui deriva |
|---------------------------------|---------------------------|
| Richieste e route               | Transaction con `op = http.server`: nome della route, status, durata |
| Query lente                     | Span `db.sql.query`: SQL normalizzato e aggregato per durata e frequenza |
| N+1                             | Stessa query normalizzata ripetuta più di N volte nella stessa transaction (o segmento) |
| Job                             | Transaction con `op = queue.process`: esito, durata, tentativi |
| Cache, HTTP in uscita, notifiche| Span `cache.*`, `http.client`, notification |
| Scheduler                       | Check-in inviati da `->sentryMonitor()` |
| Eccezioni                       | Item `event`, raggruppati in issue |
| Utenti colpiti                  | Contesto `user` di eventi e transaction |

### Due formati per le trace

Gli SDK inviano le trace in due formati, e dalla fase 2 l'ingestion li accetta entrambi:

- **Transaction (statico):** un item `transaction` che contiene tutti i suoi span. È il formato di
  sentry-laravel 4.x e di sentry-javascript con `traceLifecycle: 'static'`.
- **Span streaming:** item `span` v2 con più span per item (`item_count`), inviati a lotti mentre la
  trace è ancora in corso. È il default di sentry-javascript 11. La radice locale è lo span con
  `is_segment: true`, che fa le veci della transaction. Gli attributi sono tipizzati (`{value, type}`)
  e op, nome della transaction e origine stanno negli attributi `sentry.*`.

L'ingestion porta entrambi allo stesso modello. Lo span segmento diventa una riga di `transactions`, il
cui `segment_id` è il suo `span_id`; gli altri span diventano righe di `spans` con il `segment_id` del
loro segmento. Per un item `transaction` il segmento è lo span radice del trace context. Fino alla fase 2
gli item `span` vengono accettati con `200` e scartati.

Conseguenza: in streaming gli span di una stessa transaction arrivano in envelope diversi, quindi
l'ingestion non può calcolare niente che richieda la transaction intera. Il rilevamento degli N+1 lavora
sulle righe di `spans` raggruppate per `(project_id, segment_id, hash della query)`, nel worker o negli
aggregati, mai nell'ingestion.

### Elaborazione nell'ingestion

L'ingestion fa solo lavoro veloce e senza stato, che rende ogni item pronto per le query:

1. Verifica chiave e limiti, decomprime con un tetto sui byte, analizza l'envelope.
2. Normalizza l'SQL (letterali → `?`, liste `IN` compattate) e calcola il fingerprint delle eccezioni:
   tipo + primi 5 frame dell'app (modulo e funzione, mai il numero di riga), oppure il `fingerprint`
   passato dall'SDK.
3. Legge il `sample_rate` dal trace context e lo salva, così i conteggi si estrapolano anche con
   campionamento attivo.
4. Accoda in un buffer in memoria di dimensione fissa e scrive a batch con `COPY` (ogni 500 ms o
   1.000 righe). Buffer pieno o DB irraggiungibile → `503`, mai una coda illimitata.

Raggruppamento in issue, aggiornamento dei contatori e alert sono compito del worker.

## Modello dati e storage

Due mondi nello stesso database: i metadati in tabelle normali gestite dall'ORM di Laravel Go, la
telemetria in hypertable TimescaleDB scritte in SQL a mano dietro un'interfaccia `EventStore`.
L'interfaccia è l'unico punto da riscrivere se un giorno servirà un adapter ClickHouse.

### Metadati (ORM)

`users`, `organizations`, `organization_user` (ruolo), `projects` (piattaforma, retention, rate limit),
`project_keys` (chiavi DSN, revocabili), `issues` (fingerprint univoco per progetto, stato,
first/last seen, conteggio, assegnatario), `alert_rules`, `alert_channels`, `releases`,
`cron_monitors`, più le tabelle di code e sessioni del framework.

### Telemetria (hypertable, chunk giornalieri)

| Tabella        | Colonne principali |
|----------------|--------------------|
| `events`       | ts, project_id, event_id, fingerprint, level, eccezione e stack trace (`jsonb`), tag, utente, release, environment |
| `transactions` | ts, project_id, trace_id, segment_id, nome, op, status HTTP, durata, sample_rate, utente, release |
| `spans`        | ts, project_id, trace_id, segment_id, parent, op, descrizione normalizzata + hash, durata |
| `check_ins`    | ts, project_id, monitor, stato, durata |
| `logs`         | ts, project_id, livello, testo, attributi (`jsonb`), trace_id |

### Aggregati

Le viste della dashboard non leggono mai le tabelle grezze per i grafici, ma continuous aggregates a
1 minuto (`route_stats_1m`, `query_stats_1m`, `job_stats_1m`, `issue_counts_1m`) e, sopra questi,
aggregati orari per i periodi lunghi. I percentili (p50, p95, p99) usano `uddsketch` di
`timescaledb_toolkit`, quindi l'immagine di riferimento è `timescale/timescaledb-ha`, che include il toolkit.

### Retention (valori di default, configurabili per progetto)

| Dato                              | Conservazione |
|-----------------------------------|---------------|
| Span                              | 7 giorni |
| Eventi, transaction, log, check-in| 30 giorni |
| Aggregati a 1 minuto              | 30 giorni |
| Aggregati orari                   | 13 mesi |

I chunk più vecchi di 1 giorno vengono compressi; la retention elimina chunk interi, senza `DELETE`
riga per riga.

## Multi-utente e multi-progetto

Multi-utente e multi-progetto dalla prima versione: anche con un solo utente si creano più
organizzazioni e più progetti, ognuno con le proprie chiavi e impostazioni.

- **Gerarchia:** istanza → organizzazioni → progetti → chiavi DSN. Ogni query sulla telemetria filtra
  per `project_id`, e ogni progetto appartiene a una sola organizzazione.
- **Ruoli per organizzazione:** owner (tutto, incluse eliminazione e membri), admin (progetti, chiavi,
  alert), member (lettura, gestione delle issue).
- **Registrazione:** il primo utente che si registra diventa amministratore dell'istanza; dopo, la
  registrazione si chiude e si entra solo su invito via email.
- **Accesso:** email e password con l'auth di Laravel Go, più 2FA TOTP obbligatoria per owner e admin.
- **Impostazioni per progetto:** piattaforma (Laravel, JavaScript, React Native, altro), environment,
  retention, rate limit di ingestion, origini CORS consentite, mascheramento dei dati personali.
- **Viste:** le sezioni specifiche di Laravel (query, job, scheduler) compaiono quando il progetto
  riceve quei dati, non in base alla piattaforma dichiarata.

## Funzionalità per fasi

Cinque fasi, ognuna rilasciabile da sola. Alla fine della fase 1 il progetto sostituisce già
GlitchTip; le fasi 2 e 3 portano le viste in stile Nightwatch. Si passa alla fase successiva solo
quando il criterio del gate è soddisfatto.

**Fase 0 · Fixture**
- Registratore che salva su disco gli envelope reali inviati dagli SDK.
- Fixture da sentry-laravel, sentry-javascript e sentry-react-native.
- *Gate:* fixture salvate per tutti gli item usati nelle fasi 1 e 2.

**Fase 1 · Errori**
- Ingestion di `event` e `client_report`, issue con stack trace e stato.
- Organizzazioni, progetti, chiavi DSN, ruoli, inviti e 2FA.
- Alert email e webhook su nuove issue e regressioni.
- Deploy su Coolify: da qui sostituisce GlitchTip.
- *Gate:* due settimane in produzione sulle proprie app senza eventi persi.

**Fase 2 · Performance**
- Transaction e span, aggregati a 1 minuto e orari.
- Viste route, query lente, N+1, HTTP in uscita, cache.
- Waterfall della singola trace con gli errori collegati.
- *Gate:* numeri coerenti con Nightwatch sulla stessa app, in parallelo.

**Fase 3 · Job e log**
- Job (`queue.process`) con esito, durata e tentativi.
- Monitor dello scheduler via check-in, alert sui run mancati.
- Log strutturati collegati alla trace.
- *Gate:* tutte le app dei clienti migrate.

**Fase 4 · Rifiniture**
- Release health, unione manuale delle issue.
- Retention e compressione configurabili dalla UI.
- Pubblicazione: README, documentazione, template Coolify.

## Sicurezza

L'ingestion è un endpoint pubblico e la chiave DSN non è un segreto: finisce nei bundle JavaScript e
nelle app mobile. Il sistema deve quindi reggere dati ostili per costruzione, non fidarsi della chiave.

### Ingestion
- Limiti per envelope: 1 MB compresso, 10 MB dopo la decompressione (letti con un lettore limitato,
  contro le gzip bomb), 1 MB per singolo item; tutti configurabili.
- JSON con profondità massima, stringhe troncate, al massimo 100 frame per stack trace e 1.000 span
  per transaction.
- Rate limit per chiave e per IP (token bucket in memoria) con risposta `429`; origini CORS consentite
  e filtri in ingresso per i progetti browser.

### Dashboard
- Pensata per stare dietro una rete privata (nel deploy di riferimento, solo Tailscale), ma sicura
  anche se esposta: sessioni con CSRF, cookie `Secure` e `HttpOnly`, header CSP.
- Messaggi, stack trace e SQL mostrati sempre come testo: niente `v-html`, evidenziazione della
  sintassi solo su contenuto già escapato.
- Ogni route verifica l'appartenenza all'organizzazione e al progetto; test dedicati contro l'accesso
  ai progetti di altri (IDOR).
- `EventStore`: solo query parametrizzate; colonne di ordinamento e filtri da una whitelist, mai interpolati.

### Dati personali
- Binding SQL disattivati di default e scrubbing lato server delle chiavi sensibili (`password`,
  `token`, `authorization`, `cookie`, `secret`) prima della scrittura.
- Retention per progetto e cancellazione dei dati di un singolo utente su richiesta (GDPR).
- Configurazione degli SDK da documentare: in sentry-laravel `send_default_pii` disattivato; in
  sentry-javascript 11 `dataCollection`, che ha sostituito `sendDefaultPii` e di default raccoglie
  tutto, va ristretto in modo esplicito (utente, cookie, header, body, query string).

### Infrastruttura
- Utenti database separati: l'ingestion può solo inserire nelle tabelle di telemetria e leggere le
  chiavi; il servizio web non scrive sulla telemetria.
- Postgres mai esposto su internet; segreti solo nelle variabili d'ambiente di Coolify.
- Immagine distroless con utente non root; `govulncheck` e `npm audit` in CI.

## Deploy su Coolify

Il progetto si rilascia come un'unica risorsa Docker Compose su Coolify, con quattro servizi:
`ingest`, `worker`, `web` e `db` (`timescale/timescaledb-ha`).

- `ingest` ha un dominio pubblico in HTTPS tramite il proxy di Coolify (es. `ingest.<dominio>`);
  `web` è raggiungibile solo dalla rete Tailscale; `db` non espone porte.
- Le migrazioni le lancia solo `web` all'avvio, con un advisory lock Postgres per evitare esecuzioni
  concorrenti; `ingest` e `worker` aspettano che lo schema sia alla versione attesa.
- Ogni servizio espone `/healthz` per gli healthcheck di Coolify.
- Backup: `pg_dump` programmato verso S3. Con TimescaleDB il ripristino richiede
  `timescaledb_pre_restore()` e `timescaledb_post_restore()`: da documentare e provare prima di
  andare in produzione.
- Stima delle risorse da verificare: servizi Go nell'ordine delle decine di MB ciascuno; Postgres
  configurato per 512 MB–1 GB.

## Struttura del repository

```
apps/web/              app Laravel Go: dashboard Inertia + Vue e worker
apps/ingest/           servizio Go puro di ingestion
pkg/telemetry/         tipi envelope, normalizzazione SQL, fingerprint (condivisi)
fixtures/envelopes/    envelope reali catturati dagli SDK
tools/sandbox/         app sandbox (Laravel, Vue, React Native) e runner per catturare le fixture; solo sviluppo
deploy/                Dockerfile multi-stage e compose per Coolify
```

I moduli sono uniti da un `go.work`. Le migrazioni, comprese quelle TimescaleDB in SQL, vivono solo
in `apps/web`.

## Regole per lo sviluppo con Claude Code

- Un `CLAUDE.md` alla radice riprende le decisioni di questo documento; per Laravel Go l'agente legge
  la documentazione inclusa nel modulo alla versione fissata, non quella che ricorda.
- Fixture prima del codice: la fase 0 è un registratore che salva su disco gli envelope veri inviati
  da sentry-laravel, sentry-javascript e sentry-react-native; parser e viste si testano su quelli.
  Le fixture si rigenerano con la sandbox in `tools/sandbox/`; quelle lato server si catturano in un
  container Linux, come la produzione, senza percorsi né hostname della macchina di sviluppo.
- Normalizzazione SQL e fingerprint con test a tabella in `pkg/telemetry`, perché da loro dipendono
  tutte le viste aggregate.
- Ogni fase si chiude con una review di sicurezza del codice prima del deploy.

## Licenza

Proposta: Functional Source License (FSL-1.1, con conversione ad Apache 2.0). È l'unica delle opzioni
che vieta davvero di rivendere il progetto come servizio concorrente, ed è la licenza che Sentry usa
per lo stesso motivo. Il prezzo da pagare: per i primi due anni di ogni versione non è open source
secondo la definizione OSI.

| Licenza      | Rivendita come SaaS        | Open source OSI              | Note |
|--------------|----------------------------|------------------------------|------|
| FSL-1.1-ALv2 | Vietata (uso concorrente)  | Dopo 2 anni, per ogni versione | Ogni versione diventa Apache 2.0 dopo due anni; uso interno, studio e modifiche sempre permessi |
| AGPL-3.0     | Permessa                   | Sì                           | Chi la offre come servizio deve pubblicare le proprie modifiche; non impedisce la rivendita |
| MIT          | Permessa                   | Sì                           | Nessuna protezione |

Valutazione tecnica, non legale: prima della pubblicazione conviene una verifica con un legale,
soprattutto sulla compatibilità con le licenze delle dipendenze.

## Rischi e decisioni aperte

Il rischio principale è il framework in beta; la mitigazione è tenerlo confinato in `web`, mentre il
percorso critico (ingestion) è Go puro.

| Rischio                                   | Effetto                                   | Mitigazione |
|-------------------------------------------|-------------------------------------------|-------------|
| Laravel Go 0.x cambia API                 | Refactor della dashboard a ogni aggiornamento | Versione fissata; framework solo in `apps/web` |
| Gli SDK Sentry cambiano campi o op degli span | Viste aggregate vuote o sbagliate     | Fixture per versione di SDK e test di contratto in CI |
| Raggruppamento delle issue impreciso      | Issue duplicate o fuse                    | Fingerprint semplice e testato; unione manuale delle issue in fase 4 |
| Volumi oltre le capacità di Postgres      | Grafici lenti                             | Aggregati e compressione; adapter ClickHouse dietro `EventStore` |
| Codice generato da un agente              | Vulnerabilità non viste                   | Review di sicurezza a fine fase; test IDOR e di limiti sull'ingestion |
| Progetti simili già esistenti (Rustrak, LaraOwl) | Poca adozione                      | Differenziazione sulle viste Laravel sopra un protocollo universale |

### Decisioni aperte

- ~~Nome del progetto~~ → **Ronda**.
- Licenza definitiva: FSL-1.1-ALv2 o AGPL-3.0.
- Database: TimescaleDB come risorsa database gestita da Coolify (backup integrati) o servizio dentro
  il compose con `pg_dump` programmato.
- Alert email: verificare se il mailer di Laravel Go supporta SMTP generico o solo provider come
  Resend e SES.
- 2FA: verificare se Laravel Go la offre o va implementata.
