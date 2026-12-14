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

Tre servizi separati, costruiti dalla stessa immagine, attorno a un solo database esterno (una
risorsa database gestita da Coolify). Solo `ingest` è esposto su internet; dashboard e database
restano privati.

```
App Laravel (sentry-laravel)             ─┐
Frontend Vue o React (sentry-javascript) ─┼─► ingest ──────────────► Postgres + TimescaleDB
App mobile (sentry-react-native)         ─┘   Go puro, pubblico        hypertable eventi e span
                                              limiti, rate limit,      issue e outbox
                                              parsing, fingerprint,    aggregati a 1 minuto
                                              COPY a batch + issue     retention e compressione
                                                                          ▲            ▲
Browser (rete Tailscale) ──────────────► web ─────────────────────────────┘            │ outbox
                                         Laravel Go + Inertia + Vue                     ▼
                                         dashboard e impostazioni,               worker
                                         solo via Tailscale                      Laravel Go: code, scheduler,
                                                                                 alert email e webhook,
                                                                                 manutenzione
```

Gli SDK inviano gli envelope a `ingest`, che li valida, calcola il fingerprint e scrive a batch gli
eventi e le issue che li raggruppano; `worker` consuma l'outbox delle issue nuove o tornate aperte per
gli alert e fa la manutenzione; `web` legge aggregati e dettagli per la dashboard.

- **ingest** si scala e si riavvia da solo: un deploy della dashboard non fa perdere eventi.
- **worker** isola il lavoro lento (alert, manutenzione) dal percorso di scrittura.
- **web** non scrive mai sulla telemetria: legge aggregati e dettagli e gestisce i metadati.

## Stack tecnologico

Go per tutto il backend, Laravel Go dove serve un framework (dashboard e worker), Go puro dove conta
solo la velocità (ingestion). Un solo database: Postgres con TimescaleDB.

| Componente          | Tecnologia                                  | Note |
|---------------------|---------------------------------------------|------|
| Dashboard (backend) | Laravel Go 0.x, Go 1.27+                    | Beta dal 2 dicembre 2026: versione fissata in `go.mod`, aggiornamenti solo manuali |
| Dashboard (frontend)| Inertia v3 + Vue 3 + TypeScript + Tailwind CSS | Inertia è integrato in Laravel Go; nessuna API REST separata per la UI |
| Grafici             | Apache ECharts (`vue-echarts`)              | Serie temporali, istogrammi di latenza, waterfall degli span |
| Ingestion           | Go standard library (`net/http`) + `pgx`, decoder `brotli` e `zstd` | Nessun framework: parsing envelope, validazione, scrittura a batch con `COPY` |
| Worker              | Laravel Go (code e scheduler)               | Outbox delle issue, alert, manutenzione; coda su Postgres, niente Redis |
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
- Body in chiaro o compresso (`gzip`, `deflate`, `br`, `zstd`); CORS abilitato solo per le origini
  consentite dal progetto (serve agli SDK browser). Se il progetto ha origini configurate, una richiesta
  con un header `Origin` fuori lista riceve `403` e non salva niente, e così il suo preflight; le
  richieste senza `Origin` (SDK server-side) sono accettate.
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
| `client_report`                         | Eventi scartati dall'SDK: contati in `client_outcomes` così come arrivano | 1 |
| Altri (`attachment`, `profile`, `replay_*`) | Accettati con `200` e scartati            | — |

Finché un tipo di item non è gestito, l'ingestion lo accetta e lo conta in `client_outcomes` con
reason `unsupported_item` e la categoria Sentry corrispondente (`transaction`, `span`, `session`,
`monitor`, `log_item`…; la quantità è `item_count` quando c'è), così la perdita resta visibile.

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
loro segmento. Per un item `transaction` il segmento è lo span radice del trace context. Dalla fase 2A
gli item `transaction` e `span` vengono analizzati e scritti (vedi [Trace e performance](#trace-e-performance-fase-2)).

Conseguenza: in streaming gli span di una stessa transaction arrivano in envelope diversi, quindi
l'ingestion non può calcolare niente che richieda la transaction intera. L'eccezione è il rilevamento
degli N+1 sulle **transaction statiche** (fase 2B): un item `transaction` contiene tutti i suoi span,
quindi contare quante volte ogni `group_hash` si ripete tra gli span `db.*` dell'item è senza stato ed
esatto, e l'ingestion lo fa nello stesso batch (vedi [Viste di performance](#viste-di-performance-2b)).
Gli span in streaming non hanno N+1: servirebbe unire envelope diversi, e la UI lo dice.

### Elaborazione nell'ingestion

L'ingestion fa lavoro veloce, che rende ogni item pronto per le query, e raggruppa gli eventi in issue
nella stessa transazione in cui li scrive:

1. Verifica chiave e limiti, decomprime con un tetto sui byte, analizza l'envelope.
2. Per ogni `event`: parsing limitato, scrubbing dei dati sensibili, fingerprint, titolo e culprit
   (vedi [Fingerprint](#fingerprint)). Per le transaction (fase 2): normalizza l'SQL (letterali → `?`,
   liste `IN` compattate) e salva il `sample_rate`, letto dalla DSC nell'header dell'envelope
   (`trace.sample_rate`), così i conteggi si estrapolano anche con campionamento attivo.
3. Accoda in un buffer in memoria di dimensione fissa e scrive a batch (ogni 500 ms o 1.000 righe).
   Buffer pieno o DB irraggiungibile → `503`, mai una coda illimitata.
4. Scrive ogni batch in una sola transazione:
   - `COPY` in una tabella di staging temporanea (`ON COMMIT DROP`);
   - `INSERT … SELECT … ON CONFLICT DO NOTHING` negli `events` sulla chiave unica
     `(project_id, event_id, ts)`, così i retry degli SDK non duplicano;
   - upsert di `issues` per `(project_id, fingerprint)`, contando solo le righe inserite davvero
     (`times_seen`, `last_seen`, `last_release`), che restituisce `id` e `fingerprint` di ogni issue;
   - regressione: una issue `resolved` torna `unresolved` solo se il batch ha un suo evento avvenuto
     dopo `issues.resolved_at` (impostato da `web` quando la risolve); un evento più vecchio, arrivato
     in ritardo, la lascia risolta. Il confronto usa il timestamp originale dell'evento, non `ts`, che
     per un evento di più di 24 ore prima è la ricezione (vedi **Timestamp**). La regressione azzera
     `resolved_at` e imposta `regressed_at`;
   - upsert di `issue_environments` per `(issue_id, environment)`, sulle sole righe inserite davvero:
     `first_seen`, `last_seen`, `times_seen` per environment. Environment assente = stringa vuota,
     mostrata come "(none)";
   - una riga in `issue_activity` (outbox, tabella normale) per ogni issue nuova (`new`) e regressione
     (`regressed`, da resolved a unresolved), con gli environment degli eventi del batch che l'hanno
     prodotta (`environments text[]`, `''` per gli eventi senza environment): servono ai filtri delle
     regole di alert;
   - upsert dei conteggi dei `client_report` in `client_outcomes`.
   Se la transazione fallisce si ritenta un numero limitato di volte, poi il batch si scarta con un log
   chiaro: mai blocchi infiniti.

Il worker consuma `issue_activity` con `SELECT … FOR UPDATE SKIP LOCKED` e ne ricava le consegne
degli alert (vedi [Alert](#alert-1c-1)), e fa la manutenzione.

**Correzione dell'orologio.** Prima di ogni altra regola sui timestamp, ingest corregge l'orologio
dell'host che ha mandato l'envelope, come fa Relay di Sentry (`ClockDriftProcessor` in
`relay-event-normalization`, attivo solo se l'header ha `sent_at`): `sent_at` è l'ora dell'SDK all'invio,
quindi `ricezione − sent_at` è di quanto sbaglia il suo orologio, e tutti i timestamp degli item (eventi,
transaction e span, log, il `ts` dei check-in, che è `sent_at`) si spostano di quella differenza.
- Si corregge oltre **55 minuti** di differenza, in tutte e due le direzioni, come Relay (dalla 4B; nella
  4A erano 60 secondi). Sotto, la differenza la fanno il ritardo di rete, i retry e gli envelope tenuti
  offline: con 60 secondi un crash mobile tenuto in coda per un'ora sarebbe stato preso per un orologio
  sbagliato e spostato all'arrivo. Gli SDK scrivono `sent_at` al momento dell'invio anche quando
  rimandano un envelope salvato su disco (sentry-javascript lo riscrive nel trasporto offline,
  sentry-cocoa e sentry-java lo impostano prima della richiesta; la specifica degli envelope chiede di
  non salvarlo su disco), quindi un envelope in ritardo ha un `sent_at` giusto e timestamp vecchi, e
  passa dalle regole delle righe vecchie, non dalla correzione. La correzione si arrotonda al secondo,
  così il retry di un envelope, rimandato con un `sent_at` nuovo, riceve gli stessi timestamp salvo che
  il ritardo di rete attraversi un secondo, e la deduplica tiene.
- Oltre **30 giorni** la correzione non si applica: `sent_at` viene dall'SDK, ed è un dato ostile.
- Senza `sent_at` (o non leggibile) nessuna correzione.
- Il payload di un evento tiene il timestamp dell'SDK; `ts` e la regressione usano quello corretto.
- Un envelope rimandato tale e quale più di 55 minuti dopo (stesso `sent_at`, contro la specifica) è
  indistinguibile da un orologio indietro: le sue righe si spostano del ritardo. Un check-in non ha un
  timestamp suo: dopo la correzione il suo `ts` è l'ora di arrivo quando `sent_at` si discosta di più di
  55 minuti.

**Timestamp.** `ts` è il timestamp dell'evento, dopo la correzione dell'orologio. Se manca, è più vecchio di **24 ore** rispetto alla
ricezione o più di 1 minuto nel futuro, si usa l'orario di ricezione; l'originale resta nel `payload`, e
il dettaglio dell'evento mostra "occurred at" (dal payload) e "received at" quando differiscono di più
di un minuto. `received_at` si salva sempre. Le 24 ore sono un vincolo, non una scelta di prodotto: i
chunk di `events` sono giornalieri e si comprimono quando sono interamente più vecchi di un giorno, quindi
una riga entro 24 ore cade sempre in un chunk non compresso (vedi [Sicurezza](#sicurezza)).
`store.LateAfter` lo dice nel codice, e `TestIntegrationLateAfterFitsCompression` fallisce se intervallo
dei chunk o `compress_after` cambiano senza rivedere la soglia. Un evento spostato alla ricezione ha un
`ts` nuovo a ogni retry, e l'indice unico non lo riconosce più: prima dell'insert si cercano le sue copie
tra gli eventi delle ultime 24 ore (limite costante, così i chunk compressi restano fuori), e un retry
arrivato più di 24 ore dopo la prima copia si salva di nuovo. I `client_report` vanno sempre nel bucket
del minuto di ricezione, qualunque timestamp portino.

**Timestamp vecchi nelle altre tabelle (3B).** Solo gli eventi si spostano alla ricezione: sono pochi e
diventano issue, che non devono perdersi. Le righe di `transactions`, `spans`, `query_repeats`, `logs` e
`check_ins` più vecchie di 24 ore si **scartano** e si contano in `client_outcomes` con reason `too_old`
e la loro categoria (`transaction`, `span`, `log_item`, `monitor`): spostarle alla ricezione
falserebbe durate, aggregati e run degli scheduler, e il loro retry non si riconoscerebbe. Una
transaction scartata porta via i suoi span e le sue ripetizioni.
- **Trace:** prima la correzione dell'orologio della 2A, poi la regola. Una trace con l'inizio mancante o
  più di 1 minuto nel futuro si sposta tutta della stessa correzione, così mantiene la sua forma; dopo lo
  spostamento, se il suo inizio (il primo tra segmenti e span dell'item) è più vecchio di 24 ore, l'item
  si scarta intero. Una trace spostata non è mai vecchia; una trace di un host con l'orologio indietro di
  più di un giorno si perde, e lo dice `too_old` in `client_outcomes`.
- **Log:** log per log, sul timestamp di ciascuno. Un log senza timestamp o nel futuro prende la ricezione.
- **Check-in:** sul `sent_at` dell'envelope, che è il loro `ts`; senza `sent_at`, la ricezione. Un
  check-in arrivato con più di un giorno di ritardo non cambierebbe comunque lo stato del monitor.
- Le righe scartate non consumano il rate limit, e un envelope di soli item vecchi risponde `200`: un
  retry non li renderebbe più giovani.

**Chiavi DSN.** L'ingestion tiene le chiavi in una cache in memoria ricaricata ogni 30 secondi
(configurabile): una chiave revocata smette di funzionare entro quell'intervallo.

### Fingerprint

Il fingerprint di un evento è lo sha256 delle sue parti separate da `\x00`, troncato a 32 caratteri
hex. Le parti si salvano in `issues.fingerprint_parts`, per capire perché eventi diversi sono stati
uniti. Le regole, in ordine:

1. **Fingerprint dell'SDK:** si usa così com'è; `{{ default }}` (anche `{{default}}`) si espande nelle
   parti di default calcolate con le regole seguenti.
2. **Eccezione:** tipo dell'eccezione principale (l'ultima di `exception.values`) più fino a 5 frame
   `in_app` più interni (tutti i frame se nessuno è `in_app`). Per ogni frame: `module` se c'è,
   altrimenti il file relativo (`filename` senza origine URL, query e hash del bundle), più la funzione
   normalizzata. Mai numeri di riga. Normalizzazione delle funzioni: le `{closure:...}` annidate di
   PHP 8.4 diventano `{closure}`, `class@anonymous...` diventa `class@anonymous`.
3. **Stack minificato** (JavaScript con file di bundle con hash, come `index-Dxyt304R.js`, senza nomi di
   funzione significativi): tipo + messaggio normalizzato, perché i frame non sono stabili tra un build e
   l'altro.
4. **Messaggio senza eccezione:** il template di `logentry` se c'è, altrimenti il messaggio normalizzato.

Normalizzazione dei messaggi: UUID, esadecimali di 8 o più caratteri, numeri, email e query string
diventano segnaposto.

**Title e culprit.** Il titolo è `Tipo: valore` (prima riga, al massimo 200 caratteri) oppure il
messaggio; il culprit è il frame `in_app` più interno (`file in funzione`).

## Modello dati e storage

Due mondi nello stesso database: i metadati in tabelle normali gestite dall'ORM di Laravel Go, la
telemetria in hypertable TimescaleDB scritte in SQL a mano dietro un'interfaccia `EventStore`.
L'interfaccia è l'unico punto da riscrivere se un giorno servirà un adapter ClickHouse.

### Metadati (ORM)

`users`, `organizations`, `organization_user` (ruolo), `projects` (piattaforma, rate limit, origini
CORS), `project_keys` (chiavi DSN, revocabili), `issues` (fingerprint univoco per progetto con le sue
parti, stato, first/last seen, conteggio, release, assegnatario, `resolved_at`, `regressed_at`),
`issue_environments` (per issue ed environment: first/last seen e conteggio), `issue_activity` (outbox
delle issue nuove e delle regressioni), `issue_history` (le azioni degli utenti su una issue),
`alert_channels`, `alert_rules` (con `alert_rule_channel`), `alert_deliveries`, `email_changes`,
`releases`, `cron_monitors`, più le tabelle di code e sessioni del
framework.

`issues`, `issue_environments` e `issue_activity` sono tabelle normali ma le scrive l'ingestion, con
un upsert in SQL a mano; `web` le legge e cambia stato, `resolved_at` e assegnatario.

`issue_history` (issue_id, user_id, action, data `jsonb`, created_at) registra solo le azioni degli
utenti: risolta, ignorata, riaperta, assegnata (`data` porta l'assegnatario, `null` se tolto). Non va
confusa con `issue_activity`, l'outbox degli alert che il worker consuma. La cronologia di una issue
in UI unisce `issue_history` con `first_seen` e `regressed_at` della issue.

### Telemetria (hypertable, chunk giornalieri)

| Tabella        | Colonne principali |
|----------------|--------------------|
| `events`       | ts, received_at, project_id, event_id, fingerprint, level, platform, environment, release, title, culprit, trace_id, utente e tag (`jsonb`), evento ripulito (`jsonb`); unico `(project_id, event_id, ts)` |
| `client_outcomes` | bucket al minuto, project_id, category, reason, quantity (upsert per chiave) |
| `transactions` | ts, received_at, project_id, environment, release, trace_id, segment_id (span_id della radice), name, source, op, status, http_method, http_status, duration_ms, sample_rate, spans_dropped, user (`jsonb`), payload (`jsonb`: la transaction ripulita **senza** gli span); unico `(project_id, trace_id, segment_id, ts)` |
| `spans`        | ts, project_id, environment, trace_id, segment_id, span_id, parent_span_id, op, group_hash (`bigint`), segment_name, segment_op, status, duration_ms, sample_rate (della transaction, per i conteggi pesati), http_status, cache_hit; nessuna descrizione grezza; unico `(project_id, segment_id, span_id, ts)` |
| `span_groups`  | (project_id, group_hash) → op, descrizione normalizzata, first_seen: la descrizione di ogni gruppo, una volta sola (tabella normale) |
| `query_repeats` | ts (della transaction), project_id, environment, segment_op, segment_name, trace_id, segment_id, group_hash, repeats, total_duration_ms, sample_rate: le query ripetute almeno 2 volte in una transaction statica (2B); unico `(project_id, segment_id, group_hash, ts)` |
| `check_ins`    | ts, project_id, environment, monitor_id, check_in_id, status, duration_ms, trace_id; unico `(project_id, check_in_id, status, ts)` (3A) |
| `logs`         | id (`uuidv7` da ingest), ts, project_id, environment, release, level, body, template, trace_id, span_id, attributes (`jsonb`); unico `(project_id, id, ts)` (3A) |

### Aggregati

Le viste della dashboard non leggono mai le tabelle grezze per i grafici, ma continuous aggregates a
1 minuto e, sopra questi, aggregati orari per i periodi lunghi (vedi
[Trace e performance](#trace-e-performance-fase-2)): `transaction_stats_1m`/`_1h`/`_1d`,
`span_stats_1m`/`_1h`/`_1d`, `issue_counts_1m`/`_1h`, dalla 3A `job_stats_1m`/`_1h`/`_1d` e `log_counts_1m`. Le viste per route, job, query, HTTP e cache sono filtri per `op` su questi.
I percentili (p50, p95, p99) usano `uddsketch` di `timescaledb_toolkit`, quindi l'immagine di
riferimento è `timescale/timescaledb-ha`, che include il toolkit.

### Retention (4B: a livello di istanza)

La retention si imposta per tipo di dato, per tutta l'istanza, dall'admin dell'istanza (area `/admin`),
entro questi limiti:

| Dato | Default | Minimo | Massimo |
|---|---|---|---|
| Span | 7 giorni | 1 | 30 |
| Eventi (e aggiornamenti delle sessioni) | 30 giorni | 7 | 90 |
| Transaction (e ripetizioni delle query) | 30 giorni | 7 | 90 |
| Log | 30 giorni | 7 | 90 |
| Check-in | 30 giorni | 7 | 90 |
| Aggregati al minuto | 30 giorni | 7 | 90 |
| Aggregati orari | 395 giorni | 30 | 400 |
| Aggregati giornalieri | 395 giorni | 90 | 800 |

- Ogni livello di aggregato dura almeno quanto quello sotto: orari ≥ al minuto, giornalieri ≥ orari (i
  grafici lunghi leggono il livello sopra).
- I valori stanno in `instance_settings` (una riga, con chi li ha cambiati e quando) e si applicano
  cambiando le policy di retention di TimescaleDB nella stessa transazione: la retention elimina chunk
  interi, senza `DELETE` riga per riga. Abbassarla chiede la password confermata e dice quanto spazio
  libererà la prossima esecuzione della policy (stima dalla dimensione dei chunk che usciranno).
- Ingest legge la retention degli eventi dal database quando ricarica le chiavi (ogni 30 secondi), non più
  da `RONDA_EVENTS_RETENTION`.
- **Niente retention per progetto:** su chunk compressi sarebbe una cancellazione riga per riga, che
  decomprime; la retention per progetto resta fuori.
- `client_outcomes` resta a 30 giorni (la pagina Usage arriva a 30 giorni).
- Con gli span a 1 giorno, un aggregato al minuto rinfrescato fino a 25 ore indietro può ricalcolare un
  bucket dell'ultima ora di retention i cui span sono già stati tolti, se una riga in ritardo lo
  invalida: il caso è raro e costa al più quel bucket.

I chunk più vecchi di 1 giorno vengono compressi (gli aggregati al minuto dopo 2, gli orari dopo 7).

## Multi-utente e multi-progetto

Multi-utente e multi-progetto dalla prima versione: anche con un solo utente si creano più
organizzazioni e più progetti, ognuno con le proprie chiavi e impostazioni.

- **Gerarchia:** istanza → organizzazioni → progetti → chiavi DSN. Ogni query sulla telemetria filtra
  per `project_id`, e ogni progetto appartiene a una sola organizzazione.
- **Impostazioni per progetto:** piattaforma (Laravel, JavaScript, React Native, altro), environment,
  retention, rate limit di ingestion, origini CORS consentite, mascheramento dei dati personali.
- **Viste:** le sezioni specifiche di Laravel (query, job, scheduler) compaiono quando il progetto
  riceve quei dati, non in base alla piattaforma dichiarata.

### Registrazione e admin dell'istanza

- La registrazione è aperta solo finché non esiste nessun utente. Il primo utente diventa admin
  dell'istanza (`users.is_admin`). Un indice unico parziale (`on users ((true)) where is_admin`)
  ammette un solo admin: se due registrazioni simultanee vedono entrambe `users` vuota, il secondo
  insert fallisce e quella registrazione risulta chiusa.
- Solo l'admin dell'istanza crea organizzazioni; chi crea un'organizzazione ne diventa owner.
- Tutti gli altri entrano solo su invito.

### Ruoli per organizzazione

| Ruolo  | Può |
|--------|-----|
| owner  | Tutto: rinomina l'organizzazione, gestisce owner, admin e member, progetti e chiavi |
| admin  | Progetti, chiavi e impostazioni dei progetti; invita e rimuove i member (non owner né admin) |
| member | Legge organizzazione, progetti e DSN; cambia stato e assegnatario delle issue |

Un'organizzazione ha sempre almeno un owner: l'ultimo owner non può uscire, essere rimosso o
retrocesso. Il controllo blocca le righe degli owner (`FOR UPDATE`), così due operazioni concorrenti non
lasciano l'organizzazione senza owner.

### Inviti

- Token casuale di 32 byte (`crypto/rand`), salvato come sha256 in `invitations.token_hash` (unico):
  il database non contiene mai un link valido. Scadenza 72 ore, uso singolo, revocabile.
- Il link si mostra una sola volta in UI, a chi crea l'invito, e parte via mail in coda (mailer `log`
  fino alla 1C). Nessun URL firmato: il token è già il segreto.
- Chi ha già un account accetta solo da loggato con la stessa email dell'invito. Chi non ce l'ha crea
  l'account dal link, con l'email dell'invito, che risulta verificata.
- Un invito scaduto, revocato, già usato o inesistente mostra la stessa pagina d'errore generica.
- Owner invita con qualsiasi ruolo; admin solo member.

### Cancellazione di un progetto

Cancellare un progetto revoca subito tutte le sue chiavi e imposta `projects.deletion_requested_at`:
da quel momento il progetto è nascosto in UI e ingest rifiuta le sue chiavi entro il ricaricamento della
cache. Un job in coda (`jobs.DeleteProject`) cancella `events`, `client_outcomes`, `transactions`,
`spans`, `span_groups`, le righe del progetto nelle tabelle di materializzazione degli aggregati continui
(un refresh ricalcolerebbe solo i bucket della sua finestra: quelli più vecchi terrebbero nomi e conteggi
fino alla retention), `issues` (con `issue_activity`, `issue_environments` e `issue_history` in
cascata) e infine il progetto. Il job è idempotente: se fallisce a metà, il retry
riparte da dove era arrivato.

### Account e accesso

- **Sessioni:** nessun "ricordami"; scadono dopo 7 giorni di inattività (`SESSION_LIFETIME=10080`).
  La sessione si rigenera dopo login, logout e cambio password.
- **Conferma della password:** le azioni sensibili richiedono la password confermata negli ultimi
  15 minuti (timestamp in sessione): disattivare la 2FA, rigenerare i codici di recupero, revocare una
  chiave, rimuovere un membro o cambiarne il ruolo, cancellare un progetto.
- **Password:** minimo 12 caratteri, massimo 72 **byte** (limite di bcrypt, che oltre troncherebbe
  senza avviso).
- **2FA:**
  - TOTP RFC 6238 (SHA1, 6 cifre, passo di 30 s, tolleranza ±1 passo), scritto con la standard library;
  - segreto cifrato (`crypt.Encrypted`); si salva l'ultimo contatore usato e si rifiuta un codice con
    contatore uguale o precedente, quindi lo stesso codice non vale due volte;
  - 10 codici di recupero mostrati una volta e salvati come sha256 (`jsonb`), a uso singolo;
  - QR in PNG generato lato server con `rsc.io/qr`, più il segreto in chiaro per l'inserimento manuale;
  - facoltativa per tutti, ruolo compreso: ciascuno la attiva e la disattiva dalle impostazioni
    (disattivarla vuole la password confermata di recente). Un tempo era obbligatoria per owner e
    admin; l'obbligo è stato tolto per scelta del progetto.
- **Login:** `auth.Validate` sulla password; con la 2FA attiva l'id dell'utente va in sessione per
  5 minuti, poi `auth.Login` dopo il codice. Stesso messaggio d'errore per email inesistente e password
  sbagliata.
- **Rate limit** (`rate.Check`/`Hit`/`Clear`, contano solo i fallimenti): login per email+IP, sfida 2FA
  per utente+IP, reset della password e accettazione degli inviti per IP.
- **Mail:** reset della password e inviti passano dal mailer `log` in coda; l'SMTP arriva nella 1C.
  Il cambio email è rimandato alla 1C, perché serve l'SMTP per verificare il nuovo indirizzo.

### Interfaccia

Testi in inglese; componenti shadcn-vue (sopra `reka-ui` e Tailwind) in `resources/js/components/ui/`,
composti dai nostri in `resources/js/components/`; font di sistema, numeri tabulari. Palette: pannello
notturno con un solo accento ambra ("la lanterna della ronda") per elementi attivi e azioni principali;
i dati hanno colori propri (`--data-*`, `--op-*` in `resources/css/app.css`), uguali in ogni vista. Tema
chiaro, scuro o come il sistema, scelto dal menu utente e salvato nel browser; uno script con il nonce
CSP lo applica prima del primo disegno. Layout persistente: barra in alto con selettore
dell'organizzazione, selettore del progetto e menu utente; sotto, le schede del contesto (del progetto,
mostrate solo se ha dati di quel tipo e condivise dal middleware come `currentProject`,
dell'organizzazione o dell'account). `/` porta all'ultima organizzazione e all'ultimo progetto visitati
(in sessione) oppure all'onboarding.

### Viste delle issue (1B-2)

- **Lettura della telemetria in `web`:** il package `apps/web/telemetry` è l'`EventStore` di lettura.
  SQL scritto a mano, parametri sempre legati, ordinamenti e filtri da whitelist (un valore fuori
  whitelist torna al default, non dà errore). Ogni funzione riceve `project_id`. `web` non scrive
  mai sulla telemetria: le uniche scritture sono su `issues` (stato, `resolved_at`, assegnatario) e
  `issue_history`.
- **Lista delle issue:** filtri per stato (`unresolved` di default), environment (attraverso
  `issue_environments`), periodo su `last_seen` e ricerca su title e culprit (`ILIKE`, con `%`, `_` e
  `\` escapati). Ordinamento per `last_seen` (default), `first_seen` o `times_seen`, con paginazione
  keyset su `(colonna, id)`: il cursore è quello di `go.laravel.com/pagination`, costruito a mano.
  La lista si aggiorna con un polling ogni 15 secondi, fermo quando la scheda non è visibile.
- **Azioni sulle issue:** risolvi, ignora, riapri e assegna, anche su più issue in una richiesta, che
  tocca solo le issue del progetto dell'URL. Le fa anche un member. L'assegnatario deve essere membro
  dell'organizzazione. Ogni azione scrive `issue_history`; risolvere imposta `resolved_at`, riaprire o
  ignorare lo azzera.
- **Vista dell'evento normalizzata nel backend:** il payload è input ostile anche dopo lo scrubbing.
  Un normalizzatore Go (`telemetry.EventView`) lo porta in una struttura fissa e limitata in
  dimensione (stringhe, frame, breadcrumb, header, tag troncati), che accetta qualsiasi forma senza
  panic. Il frontend mostra solo quella, sempre come testo; il JSON grezzo solo come testo formattato,
  anch'esso troncato. Nessun evidenziatore di sintassi.
- **Sparkline, grafici e utenti colpiti:** passati come deferred props. Sparkline e grafici leggono gli
  aggregati `issue_counts_1m`/`_1h` (dalla 2B); gli utenti colpiti contano gli `events`.
- **Eventi di una issue:** ultimo, primo, precedente e successivo in keyset su `(ts, event_id)`; un
  `event_id` nell'URL deve appartenere a quella issue, altrimenti `404`.

### Worker (1C-1)

- Un solo tipo di processo in background: `queue:work` (in sviluppo lo avvia `laravel dev`). Esegue i
  job del framework (mail in coda, `jobs.DeleteProject`) e i **tick** degli alert. I tick hanno
  `When: host.IsWorker()`, quindi girano solo nei worker e mai in `web` (`serve`); la documentazione
  (`tasks.md` § Choosing where ticks run) lo prevede, quindi non serve uno scheduler separato.
- Più worker possono girare insieme: ogni tick lavora solo su righe prese con
  `FOR UPDATE SKIP LOCKED`, quindi due processi non prendono mai la stessa riga.
- Tick (l'intervallo conta dalla fine del tick precedente, con jitter):
  | Tick | Ogni | Fa |
  |---|---|---|
  | `alerts.outbox` | 10 s | outbox → consegne, al massimo 1.000 righe dell'outbox per tick |
  | `alerts.deliver` | 10 s | invia le consegne dovute, al massimo 25 per tick e 60 s in tutto |
  | `alerts.prune` | 1 h | cancella le consegne più vecchie di 30 giorni |
  | `monitors.evaluate` | 30 s | stati dei monitor e outbox `monitor_activity` (3A) |

### Alert (1C-1)

- **Canali, per organizzazione** (`alert_channels`, configurazione in `crypt.Encrypted`):
  - `email`: destinatari per **ruolo** (owner, admin, member), mai indirizzi liberi. I destinatari si
    risolvono al momento dell'invio, esclusi i membri che hanno silenziato l'organizzazione
    (`organization_user.alerts_muted`: è un'impostazione della singola appartenenza e sparisce con
    essa). Un messaggio per destinatario.
  - `webhook` in formato `generic`, `slack` o `discord`. Il `generic` è JSON firmato:
    `X-Ronda-Signature: t=<unix>,v1=<hex hmac-sha256 di "t.body">`, con un segreto per canale mostrato
    una volta e rigenerabile. In UI l'URL è mascherato (schema e host); né URL completo né segreto
    arrivano nelle props dopo la creazione.
- **Regole, per progetto** (`alert_rules` + `alert_rule_channel`): trigger (`new`, `regressed`; dalla 3A
  `monitor_missed`, `monitor_failed`, `monitor_recovered`),
  environment (vuoto = tutti; una regola passa se un environment dell'attività è nella lista),
  canali dell'organizzazione del progetto, abilitata o no.
- **Default:** creando un'organizzazione nasce il canale "Owners and admins" (email, owner+admin);
  creando un progetto nasce la regola "New issues and regressions" verso il primo canale email
  dell'organizzazione, se esiste. La migrazione fa lo stesso per organizzazioni e progetti esistenti.
- **Consegna senza la coda del framework:** `alert_deliveries` è insieme coda e registro.
  - `alerts.outbox`, in una transazione: prende le righe di `issue_activity` con
    `FOR UPDATE SKIP LOCKED`, applica le regole, crea le consegne `pending` e cancella le righe prese.
  - `alerts.deliver`: prende una consegna `pending` con `next_attempt_at <= now()` alla volta con
    `FOR UPDATE SKIP LOCKED` e la invia tenendo il lock, così nessun altro worker la invia due volte.
  - Retry con backoff 1 min, 5 min, 15 min, 1 h, 6 h; dopo il sesto tentativo `failed`. Un errore
    permanente va subito in `failed`: risposta 4xx tranne 408 e 429, URL non valido o verso un indirizzo
    vietato, canale cancellato (`channel_id` diventa `null`), nessun destinatario.
  - `last_error` è troncato a 500 caratteri e non contiene mai l'URL del webhook (gli errori di
    `net/http` lo includono: si sostituisce con schema e host).
  - Una consegna email a più destinatari che fallisce a metà riparte da capo al retry: chi l'aveva
    già ricevuta la riceve due volte. È accettato in cambio della semplicità.
- **Raggruppamento:** le attività prese nello stesso tick per lo stesso canale e progetto diventano
  **una** consegna. Fino a 3 issue il messaggio le elenca; oltre è un riepilogo ("N new issues, M
  regressions in <progetto>") con le prime 10.
- **Notifica di prova:** il pulsante "Send test notification" crea una consegna marcata `test` (senza
  progetto) e la invia subito nella richiesta, senza passare dall'outbox.
- **Contenuto:** organizzazione, progetto, environment, titolo, culprit, numero di eventi, link alla
  issue su `APP_URL`. Titolo e culprit vengono dall'SDK, cioè da input ostile:
  - nelle mail li escapa `html/template`, e non entrano mai negli header (l'oggetto contiene solo
    il nome del progetto e i conteggi);
  - in Slack: `&`, `<`, `>` escapati, `"mrkdwn": false`, uno spazio di larghezza zero dopo ogni `@`;
  - in Discord: markdown escapato con `\`, `allowed_mentions: {"parse": []}`, anteprime dei link
    disattivate;
  - nel `generic`: solo dentro stringhe JSON.
- **Protezione SSRF dei webhook:** il dialer controlla l'IP **risolto**, al momento della connessione
  (contro il DNS rebinding), e rifiuta loopback, reti private, link-local (metadata cloud compresi),
  `100.64.0.0/10` (Tailscale), ULA, `0.0.0.0/8`, multicast, broadcast e indirizzi non specificati,
  anche se scritti come IPv4 in IPv6. Solo `https`, nessun proxy da variabili d'ambiente, nessun
  redirect (un 3xx è un errore), timeout totale 5 s, risposta letta fino a 64 KB. Eccezioni:
  `RONDA_WEBHOOK_ALLOW_PRIVATE` e `RONDA_WEBHOOK_ALLOW_HTTP`, false di default. La validazione alla
  creazione del canale è un aiuto per l'utente, non sostituisce il controllo del dialer.

### Mail (1C-1)

- **SMTP:** mailer `smtp`, transport nostro sopra `github.com/wneessen/go-mail`, registrato con
  `app.Mailer`. Configurazione: `MAIL_HOST`, `MAIL_PORT`, `MAIL_USERNAME`, `MAIL_PASSWORD`,
  `MAIL_ENCRYPTION=starttls|tls|none`. `none` è permesso solo verso `localhost`/`127.0.0.1`/`::1`,
  salvo `MAIL_ALLOW_PLAINTEXT=true`: altrimenti l'avvio fallisce.
- Con `APP_ENV=production` e mailer `log`, l'avvio scrive un avviso: i link di reset e d'invito
  finirebbero nei log.
- Le mail (reset, invito, verifica e notifica del cambio email, alert) hanno un layout comune
  (`mails.base` sopra `mail::layout`) e testi in inglese; il testo semplice lo genera il framework
  dalla stessa vista.
- **Cambio email:** richiede la password confermata di recente. Un link di verifica va al nuovo
  indirizzo (token di 32 byte salvato come sha256 in `email_changes`, scadenza 60 minuti, uso singolo,
  si apre da loggati come lo stesso utente) e una notifica al vecchio. Una nuova richiesta annulla le
  precedenti. L'indirizzo cambia solo all'apertura del link, se nel frattempo nessuno l'ha preso.

### Trace e performance (fase 2)

- **`sample_rate`:** si legge dalla DSC nell'header dell'envelope (`trace.sample_rate`, una stringa);
  in mancanza dal contesto della trace (`contexts.trace.data` o gli attributi del segmento); in mancanza
  di entrambi vale 1. Un valore fuori da (0, 1] diventa 1. I conteggi pesati sommano `1/sample_rate`.
- **Una transaction**, da un item `transaction` o da uno span v2 con `is_segment`, è una riga di
  `transactions`; il suo `segment_id` è lo `span_id` della radice. Gli altri span sono righe di `spans`
  con il `segment_id` del loro segmento: da un item `transaction` quello della radice, da uno span v2
  l'attributo `sentry.segment.id`. Uno span il cui segmento arriva in un altro envelope si salva lo
  stesso: il legame è per id, non per ordine di arrivo.
- **Nessuna descrizione grezza negli span:** la descrizione normalizzata va in `span_groups` una volta
  per gruppo, e lo span tiene solo `group_hash`. Il payload della transaction si salva ripulito e senza
  gli span (che sarebbero la parte grande e duplicata).
- **Normalizzazione** in `pkg/telemetry`, con test a tabella su SQL reale di MySQL, Postgres e SQLite:
  - SQL: letterali, numeri, stringhe e placeholder (`?`, `$n`, `:nome`) → `?`; liste `IN` e `VALUES`
    multipli compattati; commenti tolti; spazi uniformi; identificatori quotati (`` `a` ``, `"a"`,
    `[a]`) preservati; `LIMIT`/`OFFSET` numerici → `?`;
  - URL di `http.client`: segmenti numerici, UUID ed esadecimali lunghi (12 caratteri o più, con almeno
    una cifra) → `{id}`, date `AAAA-MM-GG` → `{date}`, query string e frammento tolti; un'estensione resta
    (`42.json` → `{id}.json`). Negli span v2 la descrizione si ricostruisce da `http.request.method` e
    `url.full`, perché il nome è solo `GET <host>`;
  - dalla 2B, in URL e chiavi di cache: un'email (anche con `@` scritto `%40`) → `{email}`; un segmento di
    almeno 20 caratteri tra lettere, cifre, `-`, `_`, `+`, `=`, con lettere e cifre mescolate (token, hash
    in base64) → `{token}`; le credenziali prima dell'host (`https://utente:password@host`) si tolgono;
  - chiavi di cache: gli stessi segmenti variabili, separati da `:`, `/` o `|`;
  - nomi di transaction con `source = url`: come gli URL;
  - `group_hash` = FNV-1a 64 di `op + "\x00" + descrizione normalizzata`, salvato come `bigint`.
- **Limiti:** al massimo 1.000 span per transaction; oltre si tengono i più lenti e
  `transactions.spans_dropped` conta gli scartati. Profondità, stringhe e scrubbing come per gli eventi.
- **Aggregati continui** (TimescaleDB, `uddsketch` del toolkit):
  - `transaction_stats_1m` per (project_id, environment, op, http_method, name): conteggio pesato
    `sum(1/sample_rate)`, conteggio grezzo, errori (con un `http_status`, solo i 5xx: un 404 ha `status = not_found` ma
    non è un guasto; senza, `status` presente e diverso da `ok`), conteggi pesati per classe di stato
    HTTP (`status_2xx`, `status_3xx`, `status_4xx`, `status_5xx`, dalla 2B), somma delle durate,
    `uddsketch` delle durate. Il metodo HTTP è nella chiave dalla 2B: il nome di una transaction di
    sentry-laravel è solo il path della route (`/users/{id}`);
  - `span_stats_1m` per (project_id, environment, op, group_hash, segment_op, segment_name): le stesse
    metriche, più hit e letture di cache (`cache_hits`, `cache_lookups`);
  - `issue_counts_1m` per (project_id, fingerprint), dagli `events`;
  - gli orari (`_1h`) sono aggregati sopra quelli al minuto, con `rollup` degli sketch, e dalla 2B i
    giornalieri (`transaction_stats_1d`, `span_stats_1d`) sopra gli orari;
  - real-time su tutti (gli orari dalla 2B); refresh ogni minuto (ultime **25 ore**, dalla 4A) e ogni
    ora (ultimi 3 giorni). Le 25 ore coprono `store.LateAfter`: una riga accettata fino a 24 ore dopo il
    suo bucket entra negli aggregati al primo refresh, che ricalcola solo gli intervalli invalidati; gli
    orari e i giornalieri la ricevono dagli aggregati al minuto. La finestra resta dentro la retention
    degli span, o un refresh svuoterebbe bucket i cui dati grezzi non ci sono più.
    - Le invalidazioni sono intervalli di tempo di tutta la tabella, non di un progetto: righe in ritardo
      sparse sul giorno fanno ricalcolare tutto il giorno, per tutti i progetti. Per questo un run di un
      aggregato al minuto fa al massimo 3 lotti da 60 bucket, i più recenti prima
      (`buckets_per_batch`, `max_batches_per_execution`, `refresh_newest_first` di TimescaleDB 2.19+):
      3 ore, come la finestra di prima, e il resto passa ai run successivi.
    - **Misure (4A)**, 15 milioni di log, 500.000 tentativi di job e 100.000 comandi nelle ultime 24 ore,
      TimescaleDB di sviluppo su un Mac a 12 core: a regime (un minuto di righe nuove) il refresh a 25 ore
      costa 214–221 ms per `log_counts_1m` (27 ms con la finestra di 3 ore), 6 ms per `job_stats_1m`,
      4 ms per `transaction_stats_1m`. Dopo un'ondata di 100.000 log e 10.000 tentativi tra 3 e 24 ore
      prima, un refresh senza lotti ricalcola il giorno intero: 55 s per i log, 1,4 s per i job; con i lotti
      ogni run costa da 1,5 a 5,3 s e l'ondata è negli aggregati dopo 8 run (8 minuti). Gli orari, a 3
      giorni, costano 50–60 ms anche dopo l'ondata;
  - retention: span 7 giorni, transaction 30, aggregati al minuto 30, orari 13 mesi; `span_groups`
    non scade (una riga per gruppo, serve agli orari), ma ha un tetto per progetto (vedi
    [Viste di performance](#viste-di-performance-2b));
  - compressione degli aggregati (segmentati per `project_id`) fuori dalla finestra di refresh: al
    minuto dopo 2 giorni (dalla 4A, oltre le 25 ore del refresh), orari dopo 7. Con traffico rado un bucket al minuto ha circa una riga per
    gruppo e route, e il suo sketch lo rende grande quanto gli span grezzi; compresso è circa un decimo;
  - gli aggregati stanno nello schema `aggregates`, fuori dal `search_path`: `migrate:fresh` del
    framework fa `DROP VIEW` sulle viste che trova, e TimescaleDB lo rifiuta sugli aggregati continui,
    mentre il `DROP TABLE ... CASCADE` degli hypertable se li porta via.
- **`events.trace_id`**, dal contesto della trace, collega gli errori alle trace (2C).
- **Estensione `timescaledb_toolkit`:** la crea il superuser con `deploy/db-setup.sql`; la migrazione
  degli aggregati fallisce con un messaggio chiaro se manca. In produzione va creata a mano prima di
  aggiornare alla fase 2 (`docs/deploy.md`).

### Viste di performance (2B)

- **N+1, solo per le transaction statiche, nell'ingestion.** Per ogni item `transaction` l'ingestion
  conta le ripetizioni di ogni `group_hash` tra gli span `db.*` tenuti (dopo il tetto dei 1.000 span) e
  scrive in `query_repeats` quelle da 2 in su, nello stesso batch della transaction: `ts` è l'inizio
  della transaction, `total_duration_ms` la somma delle durate delle ripetizioni, `sample_rate` quello
  della transaction. La chiave unica `(project_id, segment_id, group_hash, ts)` con
  `ON CONFLICT DO NOTHING` rende un reinvio innocuo. La soglia si applica in lettura:
  `projects.n_plus_one_threshold` (intero tra 2 e 100, default 5) nelle impostazioni del progetto, così
  cambiarla vale anche per il passato. `query_repeats` è una hypertable a chunk giornalieri, compressa
  dopo 1 giorno, con retention di 30 giorni e indice `(project_id, group_hash, segment_name, ts desc)`.
- **Classi di stato** negli aggregati delle transaction: conteggi pesati 2xx, 3xx, 4xx e 5xx (vedi
  [Trace e performance](#trace-e-performance-fase-2)). La fase 2 non è in produzione: una migrazione
  della 2B cancella e ricrea `transaction_stats_1m`/`_1h` (con le loro policy), e i bucket già
  materializzati si perdono; la stessa migrazione rende real-time gli altri aggregati orari.
- **Lettura degli aggregati: un solo helper** in `apps/web/telemetry` (`Range`) sceglie le sorgenti, e
  nessuna vista sceglie da sola:
  - totali fino a 6 ore: solo gli aggregati al minuto (real-time);
  - totali fino a 24 ore: gli orari per le ore intere più quelli al minuto per la coda non ancora
    materializzata, uniti con `rollup` degli sketch e somme dei conteggi. L'unione la fa TimescaleDB:
    dalla 2B gli aggregati orari sono real-time (`materialized_only = false`), quindi una lettura degli
    orari prende i bucket materializzati fino al watermark e calcola il resto dagli aggregati al minuto.
    Un'unione scritta a mano con "l'ultima ora" non basterebbe: il refresh orario (`end_offset` 1 ora,
    ogni ora) lascia indietro fino a due ore intere, che sparirebbero dai periodi lunghi;
  - totali oltre le 24 ore (7 e 30 giorni): aggregati **giornalieri** (`transaction_stats_1d`,
    `span_stats_1d`, real-time sopra gli orari, retention 13 mesi, compressi dopo 7 giorni). Li ha
    aggiunti la misura della 2B: sui 30 giorni di un progetto con 200 route e 3.000 gruppi di span gli
    orari sono 1,6 milioni di righe, e il rollup di uno sketch costa circa 10 µs;
  - periodi e bucket dei grafici: 1 h → 1 min, 6 h → 5 min, 24 h → 15 min, 7 d → 1 h, 30 d → 6 h. Il
    periodo finisce adesso e comincia allineato al bucket (fino a 6 ore), all'ora (24 ore) o al giorno
    UTC (oltre), quindi l'ultimo bucket è parziale. I grafici leggono gli aggregati al minuto per
    bucket più corti di un'ora (24 h a 15 minuti, anche oltre le 6 ore: gli orari non si dividono) e
    gli orari per gli altri, mai i giornalieri;
  - negli elenchi dei gruppi di span (query) le somme per gruppo scelgono le righe da mostrare, e solo
    i loro sketch si sommano: per questo l'elenco delle query non si ordina per p95;
  - i dati grezzi (`transactions`, `spans`, `query_repeats`) solo per gli elenchi limitati: le
    transaction e le esecuzioni più lente (20) e le occorrenze N+1.
- **Tempo totale e medie pesate:** tempo totale = `sum(duration_sum * weighted_count / count)`, media =
  tempo totale / `sum(weighted_count)`. `duration_sum` è la somma grezza: moltiplicarla per
  `weighted_count / count` la estrapola come i conteggi. Un solo frammento SQL in `apps/web/telemetry`,
  riusato da ogni vista. I percentili vengono dallo sketch, che non è pesato: con `sample_rate` diversi
  nello stesso bucket sono i percentili del campione.
- **Tetto su `span_groups`:** al massimo `RONDA_MAX_SPAN_GROUPS` gruppi per progetto (default 20.000).
  Ingest legge il numero di gruppi di ogni progetto quando ricarica le chiavi (ogni 30 secondi). Per un
  progetto al tetto, nella transazione del batch, gli span il cui gruppo non esiste ancora passano al
  gruppo riservato `group_hash = 0`, descrizione "(group limit reached)", e si contano in
  `client_outcomes` (categoria `span`, reason `span_group_limit`); le loro righe di `query_repeats` si
  scartano. Il tetto è morbido: tra due ricariche un progetto può superarlo dei gruppi nuovi di 30
  secondi. `GroupHash` non restituisce mai 0.
- **Viste:** nella pagina del progetto, schede Issues · Requests · Queries · N+1 · Outgoing HTTP ·
  Cache. Una scheda compare solo se il progetto ha dati di quel tipo negli aggregati orari (real-time,
  quindi fino ad adesso, nella loro retention di 13 mesi) o, per gli N+1, in `query_repeats`, come dice
  [Multi-utente e multi-progetto](#multi-utente-e-multi-progetto). Environment e periodo (1h, 6h, 24h,
  7d, 30d; default 24h) sono condivisi tra le schede e stanno nella query string.
  - Requests: transaction con `op = http.server`, una route è metodo + nome. Dalla 2C anche negli
    aggregati degli span, il cui `segment_name` per i segmenti `http.server` è `METODO nome`.
  - Queries: gruppi con `op` che comincia per `db` (non `db.transaction`).
  - N+1: coppie (route, query) di `query_repeats` con `repeats >= soglia`.
  - Outgoing HTTP: `op = http.client`, per host (estratto dalla descrizione normalizzata) e per endpoint.
  - Cache: `op` che comincia per `cache.`; hit rate = `cache_hits / cache_lookups`, per chiave
    normalizzata (tutte le operazioni sulla stessa chiave insieme).
  - I link alle trace portano alla pagina della trace dell'organizzazione (2C, sotto).
- **Dashboard, utenti e filtri (richiesti durante la 3A, fuori dal piano delle fasi):**
  - Pagine a tutta larghezza. Ogni grafico sta in un pannello con etichetta, valore principale e
    legenda con i totali; il tooltip mostra il bucket (inizio – fine) e il valore di ogni serie, con
    il totale per le barre impilate. Le richieste si dividono in 1/2/3xx, 4xx, 5xx; la durata mostra
    p50 – p99 (gli aggregati non hanno minimo e massimo), media e p95.
  - Scheda **Dashboard** del progetto: Activity (richieste e durata), Application (issue più
    frequenti, route più lente per p95, job da `job_stats`), Users.
  - Gli **utenti** sono il contesto `user` di transaction ed eventi con un `id` (sentry-laravel lo
    manda con `send_default_pii`): nome (`name` o `username`) ed email dall'SDK, troncati a 200
    caratteri e mostrati come testo. Gli aggregati non hanno l'utente: lista utenti, utenti per bucket
    e richieste autenticate o guest si leggono dalle righe grezze, con l'indice parziale
    `(project_id, "user"->>'id', ts desc) where "user"->>'id' is not null`. La scheda **Users** c'è
    quando c'è quella delle richieste.
  - **Filtro per utente** (`user` nella query string) nelle viste delle richieste: con un utente,
    `statsOf`/`seriesOf`/`Routes` leggono al posto di `transaction_stats` una sottoquery con le stesse
    colonne calcolata al minuto dalle transaction dell'utente nel periodo, quindi i numeri sono gli
    stessi a parità di righe. Le query, gli HTTP in uscita e la cache non hanno l'utente.
  - **Ricerca** (`query`) sul server: `ILIKE` con `%`, `_` e `\` escapati, sul metodo e path delle
    route, sull'SQL normalizzato delle query (`span_groups.description`), su id, nome ed email degli
    utenti. Le liste restano limitate (100 route e query, 200 utenti).
- Sparkline e grafici delle issue leggono `issue_counts_1m`/`_1h` con lo stesso helper; gli `events`
  grezzi restano dove servono gli eventi (ultimo evento, vicini, utenti colpiti).

### Trace e correzioni (2C)

- **Rate limit per categoria.** Con le transaction, un server Laravel manda un envelope per richiesta e
  da un solo IP: i limiti della fase 1 (600 richieste al minuto per IP, 1.000 eventi al minuto per
  chiave) lo fermerebbero.
  - Limiti per progetto, in token bucket separati: `errors_per_minute` (default 1.000), un gettone per
    item `event`; `transactions_per_minute` (default 60.000), un gettone per item `transaction` e uno
    per ogni segmento di un item `span` v2. Gli altri item (client report, span senza segmento, item non
    gestiti) non hanno un limite proprio, ma restano soggetti ai limiti di dimensione.
  - Si decide item per item, dopo il parsing e prima del buffer: gli item oltre il limite si scartano e
    gli altri si accettano. `429` solo se tutti gli item dell'envelope sono stati limitati; altrimenti
    `200`, e `X-Sentry-Rate-Limits` riporta le sole categorie limitate (con scope `project`). Gli scarti
    si contano in `client_outcomes` con reason `rate_limited`: categoria `error` per un evento,
    `transaction` per ogni transaction o segmento e `span` per i loro span.
  - Il limite per IP (`RONDA_IP_PER_MINUTE`) vale solo per le richieste con header `Origin`, cioè dei
    browser: un server manda da un IP solo tutto il suo traffico.
  - Il limite unico della fase 1, `events_per_minute`, è diventato `errors_per_minute`; la colonna
    vecchia, tenuta per un rollback alla fase 1, è sparita nella 4A, prima del primo deploy.
- **Metodo nella chiave degli span:** per i segmenti `http.server` `segment_name` è `METODO nome`, come
  la route nella chiave delle transaction (anche in `query_repeats`). Gli aggregati degli span si
  ricreano: GET e POST dello stesso path non si sommano più.
- **Migrazioni degli aggregati contro i job:** un job di refresh parte appena la sua policy esiste, e un
  `ALTER` o un `DROP` sulla stessa vista che lo incrocia va in deadlock. Le migrazioni degli aggregati
  tolgono prima i job delle viste che toccano e aspettano che quelli in corsa finiscano, poi fanno
  `ALTER` e `DROP`, poi aggiungono le policy (definite in un solo posto, `migrations/aggregates.go`), con
  la prima esecuzione di ogni job un intervallo dopo: un'installazione nuova passa al primo colpo. Resta
  una corsa fuori dal nostro codice: il `DROP TABLE` di `migrate:fresh` del framework contro un job in
  corso. Nelle copie dei database di test i job sono fermi (seeder `test_jobs`, solo su database
  `*_test_N`), e i test leggono gli aggregati in real-time.
- **Trace a livello di organizzazione:** `/orgs/{org}/traces/{trace_id}` raccoglie transaction e span
  di tutti i progetti dell'organizzazione con quel `trace_id` (frontend → backend). Gli id dei progetti
  li calcola il server dall'organizzazione della route, mai dall'input; quello che sta in progetti di
  altre organizzazioni non compare, nemmeno nei conteggi. Un `trace_id` senza transaction né span
  nell'organizzazione è `404`.
  - **Indicazione temporale:** i link alle trace portano `?ts=<unix>`, e la ricerca guarda `ts ± 1 h`;
    senza `ts`, gli ultimi 7 giorni (la retention degli span). Tutte le ricerche (transaction, span,
    eventi) sono limitate nel tempo, così toccano pochi chunk.
- **Waterfall costruito nel backend** (`apps/web/telemetry`), Vue disegna soltanto:
  - albero da `parent_span_id`, anche tra progetti (lo span `http.client` del frontend è il genitore
    della transaction del backend); le radici delle transaction sono nodi come gli span;
  - offset e larghezze in millisecondi dall'inizio della trace; un figlio che esce dal genitore
    (orologi diversi tra servizi) si mostra com'è, senza tagliarlo;
  - tempo proprio = durata meno l'unione degli intervalli dei figli, ritagliati sul genitore;
  - uno span il cui genitore non c'è va sotto la radice della sua transaction, marcato "parent missing";
    una transaction il cui genitore non c'è è una radice della trace;
  - fratelli consecutivi con lo stesso `group_hash`, 3 o più, diventano una riga "× N" espandibile, con
    i figli dentro;
  - al massimo 2.000 righe in ordine di inizio, in profondità; oltre, il numero di quelle mancanti;
  - un avviso se una transaction ha `spans_dropped > 0`.
- **Errori collegati:**
  - gli eventi con quel `trace_id` sono marcatori sullo span di `contexts.trace.span_id` o, se quello
    span non c'è, sulla radice della loro transaction (o della trace), con link alla issue e all'evento;
  - `events.transaction`, il nome della transaction dell'evento (troncato a 200), è una colonna estratta
    da ingest, con indice `(project_id, transaction, ts desc)`: il dettaglio di una route elenca le issue
    dei suoi eventi nel periodo. Gli eventi già scritti restano senza, nessun backfill;
  - dal dettaglio di un evento, "View trace" se esiste una transaction con quel `trace_id`.
- **Indici per la trace** (misurati con `EXPLAIN ANALYZE` su 4 progetti, 1,4 milioni di transaction e
  14 milioni di span in 7 giorni, compressi dopo un giorno): bastano le chiavi uniche. `(project_id,
  trace_id, segment_id, ts)` serve le transaction di una trace e `(project_id, segment_id, span_id, ts)`
  gli span dei loro segmenti (1–2 ms con `ts ± 1 h`). Sui chunk compressi i batch si scelgono con
  `project_id` e i min/max di `ts` e `segment_id` (0,5 ms). Gli eventi di una trace usano
  `events_project_id_trace_id_index`. Senza `ts`, i 7 giorni costano 50 ms per le transaction.
- **Vista della transaction:** request, utente, tag e contesti dal `payload` della transaction, con lo
  stesso normalizzatore di `EventView` (strutture fisse, valori troncati, tutto come testo): le parti
  comuni si estraggono, non si duplicano.

### Job, monitor e log (3A)

Dati e calcolo degli stati, nessuna vista: le viste sono la 3B.

- **Job: le transaction `queue.process`.** sentry-laravel apre una transaction per ogni *tentativo*
  di un job, con questi attributi in `contexts.trace.data` (nomi letti dalle fixture e dal sorgente di
  sentry-laravel 4.31):
  - `messaging.message.id`: l'uuid del payload del job, uguale in tutti i tentativi;
  - `messaging.message.retry.count`: `attempts() - 1`, cioè 0 al primo tentativo;
  - `messaging.destination.name`: la coda (senza `queues:` né l'URL di SQS);
  - `messaging.message.receive.latency`: **secondi** (float) tra la pubblicazione e l'inizio del
    tentativo, da `sentry_publish_time` nel payload.

  Diventano colonne di `transactions`: `message_id` (testo, al massimo 100 caratteri), `retry_count`,
  `queue` e `queue_latency_ms` (la latenza convertita in millisecondi), con indice
  `(project_id, message_id)`. Le altre transaction le hanno nulle.
  - **Esito dei tentativi:** `JobProcessed` chiude la transaction con `ok`, `JobExceptionOccurred` con
    `internal_error`. Un job che fa `release()` non lancia eccezioni, quindi il suo tentativo è `ok`: si
    riconosce solo perché arriva un tentativo successivo con lo stesso `message_id`. Il timeout del
    worker uccide il processo e la transaction di quel tentativo non parte mai (vedi le fixture).
  - **Job fallito** = l'ultimo tentativo noto (il `retry_count` più alto, poi il `ts` più recente) per
    quel `message_id` ha uno status diverso da `ok`. Si calcola dalle righe grezze con l'indice per
    `message_id`, non dagli aggregati: un tentativo successivo può sempre cambiare l'esito.
  - **Aggregati** `job_stats_1m` / `_1h` / `_1d` sulle `transactions` con `op = 'queue.process'`, per
    (project_id, environment, name, queue):
    - `jobs`: primi tentativi (`retry_count` 0 o assente), pesati con `1/sample_rate`;
    - `attempts`: tutti i tentativi, pesati; `count`: tutti i tentativi, grezzi;
    - `failed_attempts`: tentativi con `status` presente e diverso da `ok`, pesati;
    - somma e `uddsketch` delle durate;
    - somma, numero e `uddsketch` della latenza in coda, **solo sui primi tentativi**: un job
      rilasciato o ritentato tiene il `sentry_publish_time` originale, quindi la latenza dei tentativi
      successivi comprende i tentativi precedenti e il backoff.
  - I comandi (`console.command`, `console.command.scheduled`) restano in `transaction_stats`, come le
    stesse transaction `queue.process`.
- **Monitor dello scheduler.**
  - `monitors` (tabella normale): `project_id`, `environment` (`''` se assente), `slug` (al massimo 128
    caratteri, come sentry-php), `schedule_type` (`crontab` o `interval`, nullo senza configurazione),
    `schedule_value` (l'espressione, o il numero dell'intervallo), `schedule_unit` (`minute`, `hour`,
    `day`, `week`, `month`, `year`), `timezone`, `checkin_margin` e `max_runtime` (minuti), `state`,
    `last_checkin_at`, `last_status`, `next_expected_at`, `evaluated_at`, `muted`, `created_at`,
    `updated_at`; unico `(project_id, environment, slug)`.
  - `check_ins` (hypertable, chunk giornalieri, compressione dopo 1 giorno, retention 30 giorni): `ts`,
    `project_id`, `environment`, `monitor_id`, `check_in_id`, `status`, `duration_ms`, `trace_id`.
  - **Chi scrive cosa.** Ingest crea il monitor al primo check-in e, quando il check-in porta un
    `monitor_config` valido, ne aggiorna la configurazione; aggiorna `last_checkin_at` e `last_status`.
    I `GRANT` di `ronda_ingest` sono per colonna: `state`, `next_expected_at`, `evaluated_at` e `muted`
    non gli sono scrivibili, sono del worker e della dashboard.
  - **Un check-in senza timestamp.** L'item `check_in` non ha un timestamp: `ts` è il `sent_at`
    dell'header dell'envelope dopo la correzione dell'orologio (4A), se c'è e passa le stesse regole del
    timestamp degli eventi, altrimenti l'orario di ricezione. Un envelope rimandato entro un minuto ha lo
    stesso `ts`; più tardi la correzione lo porta all'ora di arrivo.
  - **Deduplica:** `check_ins` è unico su `(project_id, check_in_id, status, ts)`. Uno stesso
    `check_in_id` ha più righe, una per stato (`in_progress`, poi `ok` o `error`); un envelope
    rimandato ripete stato e `sent_at` e non aggiunge nulla. Il monitor si aggiorna solo dalle righe
    inserite davvero, e solo se il check-in è il più recente che conosce (`ts >= last_checkin_at`):
    un check-in vecchio arrivato in ritardo non riporta indietro né stato né configurazione.
  - **Durata:** sentry-laravel 4.31 manda `duration: null` anche nel check-in finale. `duration_ms` è
    quella dell'SDK quando c'è (secondi → ms); altrimenti la vista della 3B la ricava dalla riga
    `in_progress` con lo stesso `check_in_id`.
  - **Tetto:** al massimo 1.000 monitor per progetto (lo slug viene dall'SDK). Oltre, i check-in di
    slug nuovi si scartano e si contano in `client_outcomes` (`monitor`, `monitor_limit`). I check-in
    non hanno un limite al minuto, come i client report: li limitano la dimensione degli envelope e il
    buffer.
  - **Configurazione** (`monitor_config` dell'SDK, mandata con il check-in `in_progress`): schedule
    `crontab` (5 campi o un descrittore `@daily`…, al massimo 100 caratteri) o `interval` (intero da 1 a
    10.000 con un'unità), `timezone` che `time.LoadLocation` conosce (default `UTC`), `checkin_margin`
    da 1 a 1.440 minuti (default 1), `max_runtime` da 1 a 10.080 minuti (default 30): i default sono
    quelli di Sentry. Una configurazione non valida non fa scartare il check-in, che si salva senza;
    il monitor tiene quella che aveva.
  - **Stati, calcolati solo dal tick `monitors.evaluate` del worker** (ogni 30 s). Prende con
    `FOR UPDATE SKIP LOCKED` i monitor che possono cambiare stato: mai valutati, con un check-in
    successivo all'ultima valutazione, con la scadenza (`next_expected_at + checkin_margin`) passata, o
    con un `in_progress` in corso. Per ognuno:
    - `next_expected_at` = prossima esecuzione dopo l'ultimo check-in (o dopo la creazione), calcolata
      con `robfig/cron/v3` nel `timezone` del monitor (il parser di `go.laravel.com/schedule` non è
      esportato e lavora solo in UTC), o aggiungendo l'intervallo;
    - `last_status = in_progress`: `timeout` se è più vecchio di `max_runtime`, altrimenti lo stato
      non cambia (il run è in corso, non è mancato);
    - altrimenti, `missed` se l'ora attuale ha passato `next_expected_at + checkin_margin`;
    - altrimenti `failed` se l'ultimo check-in è `error`, `ok` se è `ok`.
    Lo stato iniziale è `unknown`. Un monitor senza configurazione non ha `next_expected_at` e non può
    essere `missed`, ma può essere `failed`, `ok` e `timeout`. Un'espressione che `robfig/cron`
    rifiuta vale come assenza di configurazione.
  - **Outbox `monitor_activity`**, scritta nella stessa transazione solo quando lo stato cambia:
    verso `missed` → `monitor_missed`; verso `failed` o `timeout` → `monitor_failed`; da `missed`,
    `failed` o `timeout` verso `ok` → `monitor_recovered`. Un monitor che resta `missed` non scrive
    altro, quindi un run mancato dà un solo alert. Un monitor `muted` cambia stato ma non scrive
    l'outbox.
  - **Orologio:** il tick riceve l'ora da `date.Now(ctx)` e la passa alle query come parametro, mai
    `now()` nell'SQL: i test controllano le transizioni con un orologio finto.
- **Alert dei monitor.** I trigger `monitor_missed`, `monitor_failed` e `monitor_recovered` si
  aggiungono a `new` e `regressed`; il filtro per environment usa l'environment del monitor. Il tick
  `alerts.outbox` legge anche `monitor_activity`, con lo stesso `SKIP LOCKED`; le attività dei
  monitor diventano consegne separate da quelle delle issue (una per canale e progetto per tick), con
  monitor, stato, ultimo check-in e prossima esecuzione attesa. Lo slug viene dall'SDK: si neutralizza
  come titolo e culprit delle issue, e l'oggetto della mail contiene solo progetto e conteggi. La
  migrazione aggiunge `monitor_missed` e `monitor_failed` alle regole di default dei progetti esistenti
  (quelle che si chiamano ancora "New issues and regressions" con i soli trigger `new` e `regressed`),
  e le nuove regole di default nascono con tutti e quattro.
- **Log strutturati.**
  - Item `log` (`application/vnd.sentry.items.log+json`): un contenitore con `items`, ognuno con
    `timestamp` (secondi, float), `level`, `body`, `trace_id` e `attributes` tipizzati
    (`{"type": "string|integer|double|boolean", "value": …}`).
  - `logs` (hypertable, chunk giornalieri, compressione dopo 1 giorno segmentata per `project_id`,
    retention 30 giorni): `id`, `ts`, `project_id`, `environment`, `release`, `level`, `body` (troncato
    a 8 KB), `template`, `trace_id`, `span_id`, `attributes` (`jsonb`, valori semplici). Indici
    `(project_id, ts desc)`, `(project_id, trace_id)` e l'unico `(project_id, id, ts)`.
  - **Colonne dagli attributi:** `sentry.environment` → `environment`, `sentry.release` → `release`,
    `sentry.message.template` → `template`, `sentry.trace.parent_span_id` → `span_id`; questi non
    restano negli attributi. Gli altri `sentry.*` (SDK, origin, parametri del template) restano.
  - **Livelli:** `trace`, `debug`, `info`, `warn`, `error`, `fatal`; un livello sconosciuto diventa `info`.
  - **Limiti:** 1.000 log per item, 8 KB di body, 100 attributi per log (i primi in ordine di chiave),
    chiavi fino a 200 byte, valori di testo fino a 2 KB. Scrubbing delle chiavi come per gli eventi
    (`password`, `token`, … → `[Filtered]`); il body non si tocca, come il messaggio di un evento.
  - **`id` e deduplica:** i log non hanno un id dall'SDK. L'`id` è un `uuidv7`: i 48 bit di tempo sono
    i millisecondi del timestamp del log, i bit casuali vengono dallo sha256 del contenuto (timestamp
    al nanosecondo, livello, body, trace, span e attributi). Un envelope rimandato produce gli stessi
    id e `(project_id, id, ts)` lo scarta; due log identici nello stesso istante diventano uno solo, e
    non c'è modo di distinguerli.
  - `log_counts_1m` (aggregato continuo, real-time) per (project_id, environment, level), per gli
    istogrammi; stesse policy degli aggregati al minuto.
  - sentry-laravel manda i log del canale `sentry_logs` senza template: il messaggio arriva con i
    placeholder `{x}` già sostituiti, e il contesto diventa attributi (appiattiti con il punto). Il
    template c'è solo con `\Sentry\logger()->info('… %s', [$valore])`. `@sentry/vue` 11 lo manda con
    `Sentry.logger.fmt`.
- **Rate limit dei log:** categoria `log_item`, colonna `projects.logs_per_minute` (default 120.000), un
  gettone per log: un item con 100 log ne prende 100 e, se non bastano, si scarta tutto e si conta per
  log in `client_outcomes` (`log_item`, `rate_limited`). Gli altri item dell'envelope passano.
- **Fuso orario:** i crontab si valutano nel `timezone` del monitor. I binari di ingest e di web
  importano `time/tzdata`: l'immagine distroless non ha `/usr/share/zoneinfo` e non deve dipendere dai
  file di sistema.
- **Item gestiti:** `check_in` e `log` non si contano più come `unsupported_item`; `otel_log` resta non
  gestito.
- **Misure (3A)**, sullo stack di `compose.local.yml` (Mac a 12 core, VM OrbStack da 14 GB), `cmd/replay
  -logs 100` dentro la rete Docker, log da ~200 byte con 5 attributi:
  - **Ingest:** 45.000 log/s per 60 s senza `503`; a 49.000 il 2% delle richieste è `503`, a 57.000 il
    5%. Nessun batch perso: le righe in `logs` sono esattamente i log accettati.
  - **Spazio:** ~570 byte per log con gli indici prima della compressione, ~135 dopo (4,2×): 10 milioni
    di log sono ~5,4 GB il primo giorno e ~1,3 GB dopo (misurati su 15,5 milioni).
  - **Ricerca `ILIKE '%…%'`** sul body, 24 ore, 15,5 milioni di log di un progetto, `order by ts desc
    limit 50`: 1,6 ms per un termine frequente (l'indice `(project_id, ts desc)` si ferma ai primi 50),
    14,6 s per un termine assente (scansione di tutto il giorno, 5 worker paralleli, ~1 milione di righe
    al secondo); un `count(*)` dei risultati 9,4 s. Per la 3B: nessun indice trigram (pg_trgm su un body
    scritto a 45.000 righe al secondo è un costo che non serve finché la ricerca è rara), ma finestra di
    default di 1 ora, paginazione per `(ts, id)` senza contare i risultati e un `statement_timeout` sulle
    query di ricerca, con un messaggio che chiede di restringere l'intervallo.


### Viste della 3B

Le query sono in `apps/web/telemetry` (`jobs.go`, `logs.go`, `monitors.go`, il `Kind`
di `requests.go`), le frasi e i run attesi dei monitor in `actions/schedule.go`.

- **Schede del progetto:** Dashboard, Issues, Requests, Jobs, Commands, Scheduler, Queries, N+1, Outgoing
  HTTP, Cache, Logs, Users; come nella 2B, solo quelle con dati (`job_stats_1h`, `transaction_stats_1h`
  con op dei comandi, `monitors`, `log_counts_1m`).
- **Job.**
  - L'elenco legge `job_stats` (per classe e coda): job (primi tentativi), tentativi, % di tentativi
    falliti, p50/p95 della durata, attesa media in coda dei primi tentativi. Ordinamenti da whitelist.
  - Il dettaglio ha i grafici (throughput, fallimenti, durata, attesa in coda) e gli **ultimi 50 job**
    dalle righe grezze, raggruppati per `message_id`: i job si trovano nell'**ultimo giorno** del periodo,
    mai compresso. Dalla 4A, per i job il cui primo tentativo nella finestra non è il primo, i tentativi
    precedenti si cercano per `message_id` fino alla retention delle transaction: i batch compressi si
    saltano con l'indice sparso su `message_id`, e 50 job su 4,5 giorni di 1,5 milioni di tentativi
    compressi costano 70–90 ms. Era la scelta più economica dell'alternativa, un'etichetta "earlier
    attempts outside the window" che non avrebbe detto niente.
  - Esito di un tentativo: `ok`, `failed` (status presente e diverso da `ok`), `released` (`ok` seguito
    da un altro tentativo, anche non riportato), `not reported` (un `retry_count` mancante **tra** due
    tentativi letti: timeout o crash del worker). I tentativi mancanti prima del primo trovato si contano
    a parte ("N earlier attempts not found"): più vecchi della retention o mai riportati, non si può
    dire quale. Esito del job: quello dell'ultimo tentativo noto.
  - Gli errori di un job sono le issue con un evento nella trace di uno dei suoi tentativi.
- **Comandi:** le stesse query e le stesse pagine delle richieste, per un `telemetry.Kind` diverso:
  op `console.command` e `console.command.scheduled`, errori = run falliti (status diverso da `ok`),
  niente metodo né classi di status, e nel dettaglio gli ultimi run al posto dei più lenti.
- **Scheduler.**
  - L'elenco legge `monitors` (metadati, non telemetria) con la frase dello schedule generata dal
    backend ("every minute", "daily at 03:00 Europe/Rome"; un crontab che non sa dire resta com'è, con
    il fuso), stato, ultimo check-in, prossima esecuzione attesa e la durata dell'ultimo run (cercato
    nell'ultima settimana, per indice `(project_id, monitor_id, ts desc)`).
  - Il dettaglio mostra gli ultimi 100 run: i check-in degli ultimi 30 giorni (al massimo 300, i più
    recenti) accoppiati per `check_in_id`. Durata = `duration` dell'SDK, altrimenti la differenza tra i
    `ts` dei due check-in, che sono il `sent_at` dell'envelope e hanno quindi la risoluzione del secondo
    (0 si mostra "< 1 s"). Un run senza chiusura è `running` fino a `max_runtime`, poi `timeout`.
  - I run mancati: le esecuzioni attese dallo schedule (fino a una settimana, nel fuso del monitor) a cui
    nessun run abbinato corrisponde, con un run che parte da un minuto prima a `checkin_margin` dopo;
    ogni run vale per una sola esecuzione, così un task lanciato due volte non nasconde un run mancato.
  - **Mute** e **delete** per admin e owner (`ManageProjects`). Mute toglie gli alert, lo stato continua a
    cambiare. Delete cancella il monitor e la sua outbox; i check-in restano fino alla retention (`web`
    non scrive la telemetria) e il prossimo check-in dell'SDK ricrea il monitor con un id nuovo. La
    configurazione arriva dall'SDK ed è in sola lettura.
- **Log.**
  - Ricerca con livelli (più valori), environment, testo (`ILIKE` con `%`, `_` e `\` neutralizzati),
    `trace_id` e un attributo `chiave = valore`: `attributes @> ?::jsonb`, con il documento costruito da
    `json.Marshal`, come testo e, quando il valore si legge come numero o booleano, anche come tale
    (ingest tiene il tipo dell'attributo).
  - Periodi 1 h (default), 6 h, 24 h, 7 giorni. Pagine da 50, keyset su `(ts, id)`, **senza conteggi**.
    "Load older" chiede la pagina successiva e la accoda (prop `Merge` di Inertia); l'indirizzo resta
    sulla prima pagina. "Live" ricarica la prima pagina ogni 5 s, solo senza ricerca testuale.
  - Al massimo 4 ricerche testuali alla volta per processo `web` e 2 per utente (`RONDA_LOG_SEARCHES`,
    `RONDA_LOG_SEARCHES_PER_USER`, dalla 4A): una ricerca può tenere una connessione per 5 s, e il pool
    è di tutte le pagine. Oltre, la pagina risponde subito "Too many searches running, try again in a
    moment" senza cercare né prendere una connessione. Le ricerche senza testo non hanno il limite.
  - La ricerca gira in una transazione `READ ONLY` con `SET LOCAL statement_timeout = 5s`; se scade
    (`57014`) la pagina dice "Search took too long, narrow the period or the filters", non è un errore.
    La transazione finisce sempre con un rollback: non ha scritto nulla, e dentro una transazione
    esterna (i test) il rollback del savepoint toglie anche le impostazioni, che un release lascerebbe.
  - L'istogramma per livello legge `log_counts_1m` e segue solo environment e livelli: testo, trace e
    attributo vorrebbero le righe grezze.
- **Log di una trace:** per `trace_id` nei progetti dell'organizzazione, da un minuto prima dell'inizio
  della trace a cinque dopo la fine, al massimo 500. La pagina della trace ha una scheda "Logs" e un
  marcatore sugli span con log (per `span_id`); `?span=` apre uno span, ed è il link di un log al suo span.
  Il dettaglio di un evento mostra "Logs in this trace" (± 1 ora, al massimo 100) se ce ne sono.
- **Regole di alert:** il form ha i trigger dei monitor; il backend li valida con la whitelist di
  `models.Triggers`.
- **Misure (3B)**, Mac a 12 core, TimescaleDB di sviluppo in Docker, un progetto con 15 milioni di log
  sulle ultime 24 ore (625.000 nell'ultima ora), 500.000 tentativi di job, 100.000 run di comandi e 50
  monitor da un run al minuto; mediana di 5 richieste della pagina intera (`curl`, rendering compreso):
  - log, 1 ora: senza testo 17 ms, un livello 16 ms, un attributo 68 ms, un termine assente 181 ms;
  - log, 24 ore: senza testo 15 ms; un termine assente arriva al `statement_timeout` (5,06 s) e la
    pagina lo dice;
  - job 105 ms, un job 271 ms; comandi 75 ms, un comando 46 ms; scheduler 13 ms, un monitor 12 ms.


### Release health (4B)

- **Item.** `session` (un aggiornamento di una sessione) e `sessions` (aggregati che l'SDK ha già contato)
  vanno nella hypertable `session_updates` (chunk giornalieri, compressione dopo 1 giorno, retention degli
  eventi): un aggiornamento è una riga con `sid`, stato, `errors`, `init`; un gruppo di un item `sessions`
  è una riga con i suoi conteggi. Il `did` (utente o dispositivo) si salva solo come sha256 di
  `project_id` e `did`, mai in chiaro.
- **Regole del protocollo** (specifica delle sessioni, develop.sentry.dev/sdk/telemetry/sessions, v1.7):
  ogni aggiornamento porta lo stato **intero** della sessione e l'ultimo vale; il primo ha `init: true`;
  gli stati sono `ok`, `exited`, `crashed`, `abnormal`, `unhandled` (dalla 1.6), e i quattro diversi da
  `ok` sono terminali: dopo, l'SDK non manda altro; `errors` è un contatore che sale, e un crash lo
  incrementa; "errored" non è uno stato: "una sessione `ok` con `errors > 0` è considerata errored", e
  crashed e abnormal "sono anche errored, ma si sottraggono dal conteggio finale"; in un item `sessions`
  `exited` sono le uscite senza errori ed `errored` le uscite con errori.
- **Come si contano gli aggiornamenti multipli** (decisione di Ronda, dove la specifica non dice):
  - **avviata:** l'aggiornamento con `init: true`, uno per sessione; per un gruppo di `sessions`, la somma
    di tutti i suoi conteggi (sono sessioni già chiuse);
  - **terminata normalmente / crash / anomala / unhandled:** l'aggiornamento con quello stato, che è
    terminale e quindi unico; per un gruppo, `exited` + `errored`, `crashed`, `abnormal`, `unhandled`;
  - **con errori:** le sessioni distinte (`hyperloglog` del toolkit su `sid`) con un aggiornamento con
    `errors > 0` o in uno stato terminale diverso da `exited`, meno crash, anomale e unhandled, come dice
    la specifica; per un gruppo, `errored`;
  - **utenti avviati e con crash:** `hyperloglog` sul `did` hashato degli aggiornamenti `init` e di quelli
    `crashed` (per un gruppo, del suo `did` se ha avviate o crash);
  - un aggiornamento rimandato uguale (stesso `sid`, stato, `errors`, `timestamp`) si scarta con la chiave
    unica, quindi i retry non contano due volte; un aggiornamento `ok` successivo all'`init` non conta come
    avvio. Una sessione senza `sid` (consentito se nasce già `exited`) si conta così com'è.
- **Bucket:** l'ora dell'aggiornamento (`timestamp`, o la ricezione); per un gruppo, il suo `started`. Un
  aggiornamento più vecchio di 24 ore **si salva all'arrivo**, come un evento, invece di scartarsi: un crash
  nativo arriva al riavvio dell'app, anche giorni dopo, e perderlo alzerebbe il crash-free.
- **Aggregati** `session_stats_1m`/`_1h`/`_1d` per (project_id, environment, release), con le stesse
  policy degli altri: avviate, uscite, crash, anomale, unhandled, sketch delle sessioni con errori e degli
  utenti avviati e con crash.
- **Crash-free sessions** = 1 − crash / avviate; **crash-free users** = 1 − utenti con crash / utenti
  avviati, come le definisce Sentry ("percentuale di sessioni non terminate da un crash", "percentuale di
  utenti distinti che non hanno avuto un crash"): anomale e unhandled non sono crash.
- Rate limit: categoria `session`, un gettone per aggiornamento o gruppo, con il valore di
  `transactions_per_minute` in un bucket suo: le sessioni sono tante quanti gli avvii delle app, e il
  limite degli errori (1.000) taglierebbe un'app con traffico. Un item senza release o con uno stato
  sconosciuto, e i gruppi oltre i 100 di un item `sessions`, si contano come `session_invalid`.

### Unione delle issue (4B)

- `issue_aliases` (project_id, fingerprint → issue_id): unire B in A sposta su A il fingerprint di B e
  quelli già alias di B, somma i contatori (`times_seen`, primi e ultimi visti), unisce
  `issue_environments`, scrive `issue_history` su A e cancella B. Resta la più vecchia per `first_seen`.
- Una transazione sola, con lock sulle issue coinvolte presi in ordine di id: due unioni concorrenti che
  si incrociano si serializzano, e la seconda non trova più la issue cancellata (nessun alias verso
  issue cancellate).
- L'upsert di ingest risolve il fingerprint tramite gli alias nella stessa query: un evento con il
  fingerprint di B finisce in A. Gli eventi tengono il loro fingerprint; le viste di A leggono gli eventi
  di tutti i fingerprint di A (il suo e i suoi alias): lista, dettaglio, navigazione tra eventi, grafici
  da `issue_counts`, utenti colpiti.
- Solo admin e owner, solo issue dello stesso progetto. Nessuna divisione. Da console,
  `ronda:issues:merge --project=<id> --issues=<id,id>` (stessa azione).
- **Corsa nota con ingest:** un batch che ha risolto gli alias prima del commit dell'unione e fa
  l'upsert dopo la cancellazione di B ricrea una issue con il fingerprint di B, con gli eventi di quel
  batch. Gli eventi successivi vanno ad A (l'alias vince sul fingerprint proprio, in ingest e nelle
  viste); la issue rinata si unisce di nuovo ad A senza errori. Il caso chiede un batch in volo
  nell'istante dell'unione, e costa una issue da riunire.

## Funzionalità per fasi

Cinque fasi. Le fasi 1, 2 e 3 sono su `main`; **Ronda non è ancora in produzione**: il primo deploy
avviene dopo la fase 4, e da lì si verificano in ordine i gate delle fasi 1, 2 e 3 (il gate della fase 1
per primo: due settimane senza eventi persi). Si lavora su `main`, con un commit per step; i branch per
fase (`fase-2`, `fase-3`) sono stati riuniti in `main` all'inizio della 4A.

**Fase 0 · Fixture**
- Registratore che salva su disco gli envelope reali inviati dagli SDK.
- Fixture da sentry-laravel, sentry-javascript e sentry-react-native.
- *Gate:* fixture salvate per tutti gli item usati nelle fasi 1 e 2.

**Fase 1 · Errori**
- 1A: ingestion di `event` e `client_report`, fingerprint, issue e outbox; progetti e chiavi da console.
- 1B-1: account, 2FA, organizzazioni, membri, inviti, progetti e chiavi, layout della dashboard.
- 1B-2: UI delle issue.
- 1C-1: alert email (SMTP) e webhook su nuove issue e regressioni, worker, cambio email.
- 1C-2: immagini Docker e deploy su Coolify: da qui sostituisce GlitchTip.
- *Gate (dopo il primo deploy, primo dei tre):* due settimane in produzione sulle proprie app senza
  eventi persi.

**Fase 2 · Performance**
- 2A: transaction e span dall'envelope agli aggregati a 1 minuto e orari; nessuna UI.
- 2B: viste route, query lente, N+1, HTTP in uscita, cache.
- 2C: waterfall della singola trace con gli errori collegati.
- *Gate (dopo quello della fase 1):* numeri coerenti con Nightwatch sulla stessa app, in parallelo.

**Fase 3 · Job e log**
- 3A: dati di job (`queue.process` con esito, durata, tentativi e latenza in coda), check-in e log
  dall'envelope agli aggregati; stati dei monitor e alert sui run mancati, falliti e ripresi; nessuna UI.
- 3B: viste di job, monitor e log, log collegati alla trace.
- *Gate (dopo quello della fase 2):* tutte le app dei clienti migrate.

**Fase 4 · Rifiniture** (prima del primo deploy)
- 4A: debito tecnico delle fasi 1–3 (vedi [Debito tecnico](#debito-tecnico-delle-fasi-13)).
- 4B (**completa**): release health, unione manuale delle issue, retention e spazio a livello di istanza
  (area admin `/admin`: Retention, Storage, Users), soglia della correzione dell'orologio a 55 minuti.
- 4C: pubblicazione: README, documentazione, template Coolify.


## Debito tecnico delle fasi 1–3

L'elenco chiuso dalla 3B, con la decisione della 4A per ogni voce.

1. **`projects.events_per_minute`**, tenuta per il rollback all'immagine della fase 1. **Risolto in 4A:**
   senza produzione non c'è un rollback da proteggere; la colonna, il suo `GRANT` e ogni lettura o
   scrittura spariscono, correggendo le migrazioni esistenti.
2. **`span_groups` non scade.** **Risolto in 4A:** una volta alla settimana (un tick orario del worker
   che guarda l'ultima pulizia nella cache, perché un tick settimanale riparte a ogni riavvio) si
   cancellano i gruppi creati da più di un giorno che non compaiono in `span_stats_1h`, real-time, che
   copre 13 mesi di aggregati, gli aggregati al minuto e gli span grezzi. Con 25.000 gruppi e 3 milioni
   di righe orarie la ricerca costa 7,8 s; si legge senza lock e si cancella a lotti di 1.000 in
   transazioni brevi, perché ingest può inserire un gruppo che si sta cancellando e non deve aspettare.
3. **Righe in ritardo fuori dagli aggregati:** il refresh al minuto copriva 3 ore, ingest accetta righe
   fino a 24 ore. **Risolto in 4A:** `start_offset` degli aggregati al minuto a 25 ore (gli orari e i
   giornalieri, a 3 giorni, la coprono già), con il lavoro di ogni run limitato a 3 ore di bucket: vedi
   [Aggregati](#aggregati) per i costi misurati.
4. **Nessuna correzione dell'orologio con `sent_at`.** **Risolto in 4A:** la correzione di Sentry (vedi
   [Elaborazione nell'ingestion](#elaborazione-nellingestion)), prima delle regole delle 24 ore e della
   retention.
5. **Deduplica a 24 ore** degli eventi salvati alla ricezione. **Limite accettato** (vedi Limiti noti).
6. **Dati scartati visibili solo via SQL.** **Risolto in 4A:** `client_outcomes.source` distingue i
   client report degli SDK (`sdk`, reason e categoria come li mandano) dagli scarti di ingest
   (`server`): prima non si potevano distinguere, perché un client report può usare gli stessi nomi.
   La pagina **Usage** del progetto (Settings → Usage, per tutti i membri; 24 h, 7 e 30 giorni) mostra
   per categoria gli item salvati (dagli aggregati orari di errori, transaction e span, da
   `log_counts_1m` e dai `check_ins`) e quelli scartati per motivo e fonte, un grafico e un avviso in
   testa se nelle ultime 24 ore ingest ha scartato dati per `rate_limited` o `too_old`. Serve anche
   al gate della fase 1 (docs/deploy.md, § 7).
7. **Vista utenti e filtro utente sulle righe grezze.** **Limite accettato** (vedi Limiti noti).
8. **Ricerca testuale nei log senza indice trigram.** **Limite accettato** (vedi Limiti noti); la
   concorrenza delle ricerche, che era il rischio per il pool, è **risolta in 4A**: al massimo 2 ricerche
   testuali per utente e 4 per istanza.
9. **Tentativi di un job prima della finestra di un giorno** mostrati come "not reported". **Risolto in
   4A** (vedi [Viste della 3B](#viste-della-3b)): "not reported" resta solo per un buco dentro i
   tentativi letti.
10. **Il rate limiter azzerava tutti i bucket** sotto un'ondata di chiavi diverse, un modo per aggirare i
    limiti. **Risolto in 4A:** eviction dei bucket usati meno di recente, con lo stesso tetto di memoria.
11. **Durata dei check-in al secondo.** **Limite accettato** (vedi Limiti noti).
12. **Test legati all'età delle fixture:** l'harness rilassava le regole delle 24 ore e della retention.
    **Risolto in 4A:** le fixture si spostano in blocco al caricamento (`retime` nei test di ingest: header
    `sent_at`, timestamp di eventi, transaction, span, breadcrumb e log, numeri o testo RFC 3339), così che
    il loro istante più recente sia "adesso" e le distanze tra loro restino quelle registrate; la stessa
    fixture in un test è lo stesso envelope, così un reinvio resta un retry. Le regole di produzione
    restano attive in tutti i test. I test della dashboard passano già i loro istanti (`storeEvent`,
    `storeTrace`, l'orologio finto del framework). Verifica: `faketime` non c'è, e sposterebbe solo
    l'orologio dei processi Go, non quello di Postgres in Docker, con cui i test confrontano i tempi;
    l'equivalente è invecchiare di un anno tutte le fixture (lo script sposta indietro di 365 giorni ogni
    timestamp degli envelope) e far girare la suite intera: verde.
13. **Retention configurabile dalla UI.** **Risolto in 4B**, a livello di istanza (vedi
    [Retention](#retention-4b-a-livello-di-istanza)).
14. **Check-in orfani di un monitor cancellato.** **Risolto in 4A:** cancellare un monitor mette in coda
    il job `monitors.delete_check_ins`, che cancella i suoi `check_ins` (dal worker: `web` non scrive la
    telemetria).
15. **Ricerche nei log concorrenti** (punto aperto della review 3B). **Risolto in 4A:** vedi la voce 8.

### Limiti noti

- **Retry di un evento oltre 24 ore.** Un evento salvato alla ricezione (più vecchio di 24 ore, senza
  timestamp o nel futuro) ha un `ts` nuovo a ogni retry; ingest ne cerca le copie solo nelle ultime 24
  ore, per non leggere chunk compressi. Un retry arrivato più di 24 ore dopo la prima copia si salva di
  nuovo e conta due volte nella issue. Gli SDK ritentano in secondi o minuti; un'app mobile che svuota
  la sua cache dopo più di un giorno è l'unico caso, e un doppio conteggio vale meno di un ingest lento.
- **Vista utenti sulle righe grezze.** Gli aggregati non hanno l'utente: la vista utenti e il filtro per
  utente leggono le `transactions` del periodo. Va bene fino a qualche milione di richieste al giorno per
  progetto; oltre serve un aggregato con l'utente, che costa una dimensione ad alta cardinalità in ogni
  aggregato delle transaction.
- **Ricerca testuale nei log senza indice.** Un `ILIKE` legge circa un milione di righe al secondo: un
  termine raro su 24 ore arriva al `statement_timeout` di 5 s e la pagina chiede di restringere. Un
  indice trigram su un body scritto a 45.000 righe al secondo costa più di quanto serva finché la ricerca
  è rara; il timeout, la sola lettura e il limite di ricerche concorrenti proteggono il resto.
- **Durata dei check-in al secondo.** sentry-laravel 4.31 non manda `duration`: la durata è la differenza
  tra i `sent_at` dei due check-in, che hanno la risoluzione del secondo. Una durata sotto il secondo si
  mostra "< 1 s".

## Sicurezza

L'ingestion è un endpoint pubblico e la chiave DSN non è un segreto: finisce nei bundle JavaScript e
nelle app mobile. Il sistema deve quindi reggere dati ostili per costruzione, non fidarsi della chiave.

### Ingestion
- Limiti per envelope: 1 MB compresso, 10 MB dopo la decompressione (letti con un lettore limitato,
  contro le gzip bomb), 1 MB per singolo item; tutti configurabili.
- JSON con profondità massima, stringhe troncate, al massimo 100 frame per stack trace e 1.000 span
  per transaction.
- Rate limit per progetto e per categoria, e per IP sulle richieste dei browser (token bucket in
  memoria, vedi [Trace della 2C](#trace-e-correzioni-2c)); origini CORS consentite e filtri in ingresso
  per i progetti browser. I bucket in memoria hanno un tetto (`RONDA_RATE_LIMIT_KEYS`): quando è pieno
  si tolgono quelli già ricaricati e poi quello più vicino a ricaricarsi, che è il meno informativo
  (4A). Un'ondata di chiavi nuove toglie quindi le proprie, mai una chiave senza gettoni: prima il
  limiter le azzerava tutte, e un'ondata bastava ad aggirare i limiti.
- Richieste in decodifica contemporanee limitate (default 32, oltre → `503`): ogni richiesta può tenere
  in memoria fino a 10 MB di body e gli eventi decodificati.
- Check-in e log (3A): slug fino a 128 caratteri senza caratteri di controllo, crontab fino a 100
  caratteri di soli caratteri cron, fuso che `time.LoadLocation` conosce (mai `Local`, nomi con `..`
  rifiutati da Go), margini e durate entro limiti; al massimo 1.000 monitor per progetto. Log: 1.000 per
  item, 8 KB di body, 100 attributi da 2 KB con chiavi da 200 byte, numeri fino a 32 cifre; un envelope
  con più righe dell'intero buffer è `413`. Lo stato dei monitor non è scrivibile da `ronda_ingest`
  (`GRANT` per colonna, `TestIntegrationIngestCannotWriteMonitorState`). Lo slug arriva dall'SDK: nelle
  mail lo escapa `html/template` e non entra nell'oggetto, Slack e Discord lo ricevono neutralizzato.
  I check-in non hanno un limite al minuto: una chiave in mani sbagliate può riempire `check_ins` del
  proprio progetto fino alla retention, non crea monitor oltre il tetto.
- **`sent_at` ostile (review 4A).** La correzione dell'orologio usa un dato dell'SDK: si applica solo tra
  60 secondi e 30 giorni di differenza, e sempre **prima** delle regole sulle righe vecchie e future, che
  restano l'ultima parola. Un `sent_at` inventato può spostare le righe del proprio envelope dentro le
  ultime 24 ore, come già i loro timestamp, ma non metterle in un chunk compresso né nel futuro; un
  check-in corretto prende l'orario di arrivo. Il valore si legge solo come RFC 3339.
- **Nessuna riga in un chunk compresso.** In un chunk compresso ogni inserimento controlla l'indice unico
  decomprimendo i batch con cui potrebbe confliggere: con timestamp sparsi sul giorno, come li manderebbe
  un attaccante, ogni riga decomprime un batch di 1.000. Con la chiave DSN di un progetto (pubblica in un
  bundle browser) si satura il writer condiviso e si fanno rispondere `503` a tutti i progetti. Per questo
  un evento più vecchio di 24 ore si salva alla ricezione (vedi **Timestamp** in
  [Elaborazione nell'ingestion](#elaborazione-nellingestion)): `TestIntegrationLateEventsKeepTheThroughput`
  manda eventi di due giorni prima, uno per batch compresso, e li vuole veloci almeno la metà di quelli
  recenti (misurati: ~14.000/s contro ~40.000 senza la regola, ~32.000 contro ~34.000 con la regola).
  Le altre hypertable scartano le righe più vecchie di 24 ore (vedi **Timestamp vecchi nelle altre
  tabelle**); il benchmark manda anche transaction e log di due giorni prima.

### Dashboard
- Pensata per stare dietro una rete privata (nel deploy di riferimento, solo Tailscale), ma sicura
  anche se esposta: sessioni con CSRF, cookie `Secure` e `HttpOnly`, header CSP.
- Messaggi, stack trace e SQL mostrati sempre come testo: niente `v-html`, evidenziazione della
  sintassi solo su contenuto già escapato.
- Ogni route verifica l'appartenenza all'organizzazione e al progetto; test dedicati contro l'accesso
  ai progetti di altri (IDOR).
- Le policy rispondono `404` (`auth.DenyAsNotFound`) a chi non è membro dell'organizzazione e `403` a
  un membro senza il ruolo richiesto. I figli si cercano sempre attraverso il padre (progetto attraverso
  l'organizzazione, chiave attraverso il progetto), mai per id globale.
- Header su ogni risposta: CSP con nonce per richiesta (`script-src 'nonce-…' 'strict-dynamic'`,
  `img-src 'self' data:` per il QR, `object-src 'none'`, `base-uri 'none'`, `frame-ancestors 'none'`,
  `form-action 'self'`), `Referrer-Policy: same-origin`, `Permissions-Policy` che nega camera,
  microfono, geolocalizzazione, pagamenti e simili, HSTS solo sulle richieste HTTPS.
- Cookie di sessione: `SESSION_SECURE_COOKIE`, `SESSION_SAME_SITE=lax` e `SESSION_LIFETIME`
  configurati e documentati in `.env.example`; history di Inertia cifrata e cancellata al logout.
- Nessun redirect verso URL presi dall'input; nessun segreto (segreto TOTP, hash dei codici, token,
  password) nelle props di Inertia.
- `EventStore`: solo query parametrizzate; colonne di ordinamento e filtri da una whitelist, mai interpolati.
- Viste di performance (2B): ogni query riceve il `project_id`, i valori della richiesta (environment,
  nome e metodo della route, `group_hash` letto come intero, `trace_id` come uuid) entrano solo come
  parametri; nell'SQL entrano solo costanti del package (aggregato scelto da `Range`, frammenti delle
  misure, ordinamenti da whitelist). Un gruppo o una trace di un altro progetto rispondono `404` come uno
  inesistente; il nome di una route di un altro progetto mostra "No data in this period".
- Trace (2C): gli id dei progetti vengono dall'organizzazione della route, mai dalla richiesta; una
  trace che tocca un'altra organizzazione non ne mostra niente, nemmeno nei conteggi, e una che esiste
  solo altrove è `404` (test dedicati). I `parent_span_id` vengono dagli SDK: l'albero regge cicli e
  genitori inesistenti (`FuzzBuildTrace`), e letture e righe sono limitate (200 transaction, 20.000
  span, 100 errori, 2.000 righe).
- Viste della fase 3 (review di fine fase): ogni query riceve il `project_id` (i log di una trace, i
  progetti dell'organizzazione della route); classe e coda di un job, livelli, testo, `trace_id`,
  attributo e cursore della ricerca dei log entrano solo come parametri, validati prima (livelli da
  whitelist, trace esadecimale, cursore RFC 3339 + uuid, lunghezze massime); il testo passa da
  `escapeLike` e il filtro su un attributo è un documento JSON costruito con `json.Marshal`, mai con
  stringhe. Nell'SQL entrano solo costanti: i livelli dell'istogramma e il `statement_timeout`, un intero.
  La ricerca gira `READ ONLY` con il timeout `SET LOCAL` (provato con 1 ms nei test). Il monitor, un job
  o i log di un altro progetto sono `404` o "nessun dato" (`TestAnotherProjectsMonitorsJobsAndLogs`).
  Mute e delete richiedono `ManageProjects`; `web` scrive su `monitors` solo `muted` e la cancellazione,
  lo stato resta del worker. Body, attributi, slug e frase dello schedule si mostrano come testo.
- Ricerca testuale nei log (punto aperto della review 3B, **chiuso nella 4A**): costa fino a 5 s di una
  connessione del pool, quindi al massimo 2 per utente e 4 per processo, e oltre la risposta è immediata.
  I limiti sono per processo `web`: con più repliche si moltiplicano.
- **Review 4A.** La pagina Usage cerca il progetto attraverso l'organizzazione come ogni vista (`404`
  da fuori, test nella matrice e in `TestChildrenAreFoundThroughTheirParent`), filtra ogni query per
  `project_id` e mostra reason e categorie dei client report (testo dell'SDK, al massimo 200 byte) come
  testo. Il job `monitors.delete_check_ins` e la pulizia di `span_groups` lavorano su id, con SQL
  costante. Le migrazioni corrette tolgono un `GRANT` a `ronda_ingest` (`events_per_minute`) e ne
  allargano uno alla colonna `source` di `client_outcomes`, con le righe del README di ingest
  confrontate dal test dei permessi. `govulncheck` e `npm audit` puliti; Trivy pulito sui binari, con
  quattro avvisi Debian di gravità sconosciuta (`ca-certificates`, `tzdata`) sull'immagine distroless di
  base, che è già l'ultima pubblicata.
- **Review 4B.** Il `did` delle sessioni non esce dal parser in chiaro: ingest lo sostituisce con
  sha256(project_id ‖ did) prima di costruire la riga e lo azzera; `session_updates` non ha una colonna
  per il valore originale e il test di conteggio lo cerca nel database senza trovarlo. L'unione delle
  issue prende le issue con `project_id` e `FOR UPDATE` (un id di un altro progetto dà `404` e non tocca
  niente, `TestMergeIssuesStaysInTheProject`), ogni scrittura su alias e issue filtra per progetto, e le
  join tra eventi e issue passano dagli alias sempre con `project_id`. L'area `/admin` sta dietro
  `middleware.InstanceAdmin` su tutto il gruppo, che risponde `404` a chiunque non sia l'admin
  dell'istanza (matrice degli accessi, anche per PUT e per la stima). Abbassare la retention richiede la
  password confermata, controllata sul server, non solo nella UI (`TestShorterRetentionNeedsThePassword`);
  i limiti sono anche vincoli della tabella. I nomi delle hypertable nella stima e in `alter_job`
  vengono dal catalogo di TimescaleDB e passano come parametri. `govulncheck` (tre moduli) e
  `npm audit` puliti; Trivy pulito sui binari, con gli stessi quattro avvisi Debian della 4A
  sull'immagine di base.

### Dati personali
- Binding SQL disattivati di default e scrubbing lato server delle chiavi sensibili (`password`,
  `token`, `authorization`, `cookie`, `secret`) prima della scrittura.
- Retention per progetto e cancellazione dei dati di un singolo utente su richiesta (GDPR).
- Configurazione degli SDK da documentare: in sentry-laravel `send_default_pii` disattivato; in
  sentry-javascript 11 `dataCollection`, che ha sostituito `sendDefaultPii` e di default raccoglie
  tutto, va ristretto in modo esplicito (utente, cookie, header, body, query string).

### Infrastruttura
- Ruoli del database:
  - `postgres` (superuser) solo per `deploy/db-setup.sql`, una volta: crea le estensioni e l'owner;
  - `ronda`, owner del database, con `LOGIN` e `CREATEROLE` ma non superuser: lo usano `web` e
    `worker`, e le migrazioni creano con lui `ronda_ingest`;
  - `ronda_ingest`, che una migrazione crea `NOLOGIN` se non esiste; password e `LOGIN` si impostano a
    mano al deploy.
  Un utente separato per `web` non si fa: la regola "`web` non scrive sulla telemetria" resta una regola
  del codice, verificata in review.
- `ronda_ingest`: I `GRANT` stanno nella stessa migrazione che crea
  ogni tabella: `SELECT` su `projects` e `project_keys`; `INSERT` su `events`, `client_outcomes` e
  `issue_activity` (con gli environment); `INSERT` e `UPDATE` solo sulle colonne di `issues` e `issue_environments` che
  l'upsert tocca (grant per colonna); quanto serve alla tabella di staging temporanea. Nessun
  permesso su `issue_history`.
- Postgres mai esposto su internet; segreti solo nelle variabili d'ambiente di Coolify.
- Immagine distroless con utente non root e filesystem in sola lettura; `govulncheck` e `npm audit` in
  CI.
- `web` è pubblicato solo su `127.0.0.1` dell'host e raggiunto da Tailscale; `ingest` solo dietro il
  proxy di Coolify; il worker non ha porte.

## Deploy su Coolify

La guida passo per passo è [`docs/deploy.md`](deploy.md); qui le decisioni.

### Immagine

- Un solo `deploy/Dockerfile` multi-stage, con contesto la radice del repository (il workspace
  `go.work` unisce i tre moduli: ingest importa `ronda/telemetry`):
  - stadio Node: `npm ci` e `npm run build` di `apps/web`;
  - stadio Go: `CGO_ENABLED=0`, `-trimpath`, versione iniettata con `-ldflags -X`;
  - immagine finale `gcr.io/distroless/static-debian12:nonroot`, fissata per digest.
- Contiene `ronda-web` (web e worker), `ronda-ingest` e `public/build` di `apps/web`. Mai `public/hot`,
  `.env`, `node_modules`, `fixtures`, `tools`: lo garantiscono `.dockerignore` e la copia esplicita dei
  soli file prodotti dagli stadi di build.
- Nessuna shell nell'immagine. Gli healthcheck sono sottocomandi dei binari.
- La versione (tag o sha del commit) è nei binari, nel footer della dashboard, in `/healthz` e nella
  prima riga di log di ogni processo.

### Processi

- `ronda-web ronda:web` e `ronda-web ronda:worker`: prima `migrate --force`, poi il server o
  `queue:work` (con i tick). La documentazione di Laravel Go non prevede di eseguire un comando, come
  `migrate`, dal codice di un altro: i due comandi lanciano lo stesso binario come processo figlio con
  `migrate --force`, ne attendono l'esito, e poi si **sostituiscono** con `serve` o `queue:work`
  (`syscall.Exec`), così il processo del container riceve direttamente `SIGTERM` e lo shutdown
  graduale resta quello del framework. Avviati insieme, `web` e `worker` migrano entrambi: il lock del
  framework durante `migrate` fa girare ogni migrazione una volta sola.
- Healthcheck senza `curl`:
  - `ronda-ingest healthcheck` interroga `/healthz` di ingest in locale. `/healthz` è `503` mentre
    ingest parte e mentre il database non risponde (dopo una scrittura fallita, quando ingest rifiuta
    comunque ogni evento); Docker segna il container `unhealthy` senza riavviarlo, quindi il buffer non
    si perde;
  - `ronda-web ronda:healthcheck --web` verifica il database e `GET /healthz` in locale, con l'header
    `Host` di `APP_URL` (in produzione il framework risponde solo a quell'host);
  - `ronda-web ronda:healthcheck --worker` verifica il database e l'heartbeat che il tick
    `worker.heartbeat` scrive ogni 30 s nella cache `database`: fallisce se è più vecchio di 2 minuti.
- `web` ha `/healthz` (route `Bare`: niente sessioni né CSRF) che controlla il database e risponde con la
  versione, accanto a `/up` del framework.
- Log in JSON su stdout in produzione: `LOG_CHANNEL=stdout`, `LOG_FORMAT=json` per web e worker,
  `RONDA_LOG_FORMAT=json` per ingest.

### Database

Risorsa database di Coolify con l'immagine `timescale/timescaledb-ha` a tag fissato.

- `PGDATA` in una sottocartella del volume che Coolify monta (`/var/lib/postgresql/data/pgdata`): il
  percorso predefinito dell'immagine (`/home/postgres/pgdata/data`) non è quello del volume, e i dati
  finirebbero nel layer del container, persi alla prima ricreazione (provato in locale: tabella creata,
  container ricreato, tabella sparita, volume vuoto).
- Il container del database parte come `root` (opzione Docker `--user root` della risorsa): l'immagine
  gira come `postgres` (uid 1000), ma `/var/lib/postgresql/data` non esiste nell'immagine, quindi il
  volume appena creato appartiene a `root` e Postgres non parte (`mkdir … Permission denied`, provato in
  locale). Da `root` l'entrypoint crea `PGDATA` per `postgres` e avvia il server come `postgres`. Se
  Coolify non accettasse l'opzione, il ripiego è un'immagine derivata che crea la cartella con il
  proprietario giusto (`docs/deploy.md`).
- `deploy/db-setup.sql`, eseguito una volta dal superuser, crea le estensioni `timescaledb` e
  `timescaledb_toolkit` (dalla fase 2) e l'owner
  `ronda` (vedi "Sicurezza → Infrastruttura").
- La password di `ronda_ingest` si imposta a mano dopo la prima migrazione.

### Rete

- `ingest`: dominio pubblico in HTTPS tramite il proxy di Coolify (`SERVICE_FQDN_INGEST_8090`).
- `web`: pubblicato solo su `127.0.0.1:${RONDA_WEB_PORT}` dell'host ed esposto in HTTPS sulla tailnet
  con `tailscale serve`. `APP_URL` è l'indirizzo `https://<host>.<tailnet>.ts.net`.
- `worker`: nessuna porta.
- La risorsa Compose usa "Connect To Predefined Network" per raggiungere la risorsa database; il
  database non pubblica porte.
- Proxy fidati configurabili: `RONDA_TRUSTED_PROXIES` per ingest, `RONDA_TRUSTED_PROXIES` letto anche da
  `web` per `m.Proxies` (lo stesso nome, perché è la stessa rete).

### Rilascio e backup

- La CI GitLab esegue i test, costruisce e pubblica l'immagine nel registry del progetto con tag = sha
  del commit (più `latest` su `main`), poi, su richiesta manuale, chiama il webhook di deploy di
  Coolify. Coolify non compila: scarica l'immagine `RONDA_IMAGE`.
- Le migrazioni sono solo in avanti. **Fino al primo deploy** si correggono quelle esistenti: non c'è un
  database da proteggere. **Dal primo deploy** sono solo additive tra due release, perché un rollback
  all'immagine precedente funziona finché le migrazioni nuove sono compatibili con il codice vecchio
  (colonne e tabelle aggiunte, mai tolte o rinominate nella stessa release).
- Backup: quelli programmati della risorsa database di Coolify verso S3. Il ripristino usa
  `timescaledb_pre_restore()` e `timescaledb_post_restore()`; `deploy/restore-test.sh` lo prova in
  locale.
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
- Si lavora su `main`, con un commit per step (Conventional Commits).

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
- ~~Database~~ → risorsa esterna gestita da Coolify, con backup separati.
- ~~Alert email~~ → il mailer di Laravel Go 0.2 offre solo Resend, SES e `log`: SMTP con un
  transport nostro sopra `go-mail` (fase 1C-1, vedi [Mail](#mail-1c-1)).
- ~~2FA~~ → Laravel Go non la offre: TOTP scritto con la standard library sopra `crypt.Encrypted` e
  `rate`, QR con `rsc.io/qr` (fase 1B-1, vedi [Account e accesso](#account-e-accesso)).
