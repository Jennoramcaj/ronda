# Ronda — documento di architettura

> Descrive lo stato attuale di Ronda ed è la fonte delle decisioni: se il codice deve divergere da qui,
> prima si aggiorna questo documento. In fondo, il [registro delle decisioni](#registro-delle-decisioni)
> dice in quale fase è stata presa ognuna.

## Obiettivo

Error tracking e performance monitoring self-hosted, con viste pensate per Laravel in stile Nightwatch,
che riceve i dati dagli SDK Sentry ufficiali (sentry-laravel, sentry-javascript).
Gira su Coolify con un footprint di poche centinaia di MB (servizi Go + Postgres), senza ClickHouse,
Kafka o Redis.

**Per chi:** chi gestisce più app Laravel, con i loro frontend Vue/React, e vuole
monitorarle da un'unica istanza propria, senza costi a evento. Ronda è un progetto personale (vedi
[Licenza](#licenza)).

|                                       | Ronda                      | Laravel Nightwatch | Rustrak                          | GlitchTip                  |
|---------------------------------------|----------------------------|--------------------|----------------------------------|----------------------------|
| Hosting                               | Self-hosted                | SaaS               | Self-hosted                      | Self-hosted o SaaS         |
| Raccolta dati                         | SDK Sentry                 | Agent Nightwatch   | SDK Sentry                       | SDK Sentry                 |
| Viste Laravel (query, N+1, job, scheduler) | Sì                    | Sì                 | No, viste generiche per endpoint | No                         |
| Cosa monitora                         | Ogni linguaggio con SDK Sentry | Solo Laravel   | Ogni linguaggio con SDK Sentry   | Ogni linguaggio con SDK Sentry |

**Fuori scope:** session replay, profiling, uptime monitoring (coperto da strumenti dedicati come
Uptime Kuma).

## Architettura

Tre processi costruiti dalla stessa immagine, attorno a un solo database esterno (una risorsa database
gestita da Coolify). `ingest` e `web` (dashboard e server MCP su `/mcp`) sono pubblici su internet, in
HTTPS dietro il proxy di Coolify, senza VPN; solo il database e il worker non hanno porte raggiungibili.

```
App Laravel (sentry-laravel)             ─┐
Frontend Vue o React (sentry-javascript) ─┴─► ingest ──────────────► Postgres + TimescaleDB
                                              Go puro, pubblico        hypertable della telemetria
                                              limiti, rate limit,      issue e outbox
                                              parsing, fingerprint,    aggregati continui
                                              COPY a batch + issue     retention e compressione
                                                                          ▲            ▲
Browser ───────────────────────────────► web ─────────────────────────────┘            │ outbox
                                         Laravel Go + Inertia + Vue                     ▼
                                         dashboard e impostazioni,               worker
                                         pubblico, proxy di Coolify              Laravel Go: coda, tick,
                                                                                 alert email e webhook,
                                                                                 stati dei monitor,
                                                                                 manutenzione
Claude Code, Codex (chiave API) ───────► web, POST /mcp: SDK MCP, senza sessione
```

Gli SDK inviano gli envelope a `ingest`, che li valida, calcola il fingerprint e scrive a batch la
telemetria e le issue che raggruppano gli eventi; `worker` consuma le outbox delle issue e dei monitor
per gli alert, calcola gli stati dei monitor e fa la manutenzione; `web` legge aggregati e dettagli per
la dashboard.

- **ingest** si scala e si riavvia da solo: un deploy della dashboard non fa perdere eventi.
- **worker** isola il lavoro lento (alert, monitor, manutenzione) dal percorso di scrittura.
- **web** non scrive mai sulla telemetria: legge aggregati e dettagli e gestisce i metadati.
- **`/mcp`** è il server MCP dentro `web`, sullo stesso dominio: una route senza sessione che legge come
  la dashboard e cambia le issue con le sue stesse azioni, per i client MCP con una chiave API (vedi
  [Server MCP](#server-mcp)).

## Stack tecnologico

Go per tutto il backend, Laravel Go dove serve un framework (dashboard e worker), Go puro dove conta
solo la velocità (ingestion). Un solo database: Postgres con TimescaleDB.

| Componente          | Tecnologia                                  | Note |
|---------------------|---------------------------------------------|------|
| Dashboard (backend) | Laravel Go 0.x, Go 1.27+                    | Framework in beta: versione fissata in `go.mod`, aggiornamenti solo manuali |
| Dashboard (frontend)| Inertia v3 + Vue 3 + TypeScript + Tailwind CSS, shadcn-vue | Inertia è integrato in Laravel Go; nessuna API REST separata per la UI |
| Grafici             | Apache ECharts (`vue-echarts`)              | Import mirati (`resources/js/lib/echarts.ts`), caricati in modo asincrono |
| Ingestion           | Go standard library (`net/http`) + `pgx`, decoder `brotli` e `zstd` | Nessun framework: parsing envelope, validazione, scrittura a batch con `COPY` |
| Worker              | Laravel Go (coda e tick)                    | Outbox, alert, monitor, manutenzione; coda su Postgres, niente Redis |
| Database            | PostgreSQL 17 + TimescaleDB + `timescaledb_toolkit` | Hypertable, aggregati continui, retention e compressione native; sketch e hyperloglog dal toolkit |
| Test                | `go test` + fixture di envelope reali       | Fixture catturate da sentry-laravel e sentry-javascript |
| Container           | Dockerfile multi-stage, immagine finale distroless | Una sola immagine, binari `ronda-web` (web e worker) e `ronda-ingest` |

TimescaleDB: le funzioni usate (aggregati continui, retention, compressione, toolkit) sono sotto Timescale
License, gratuita per il self-hosting. Vieta solo di offrire TimescaleDB stesso come database-as-a-service.

## Ingestion

Il servizio di ingestion parla il protocollo Sentry (https://develop.sentry.dev): le app si collegano
installando l'SDK ufficiale e impostando il DSN, senza pacchetti proprietari da mantenere. Il codice è
in `apps/ingest` (solo standard library, `pgx` e i decoder `brotli`/`zstd`) e `pkg/telemetry` (parsing,
scrubbing, fingerprint, normalizzazione, condiviso con `web`).

### Endpoint e autenticazione

- `POST /api/{project_id}/envelope/`, l'endpoint di tutti gli SDK moderni. `GET /healthz` e
  `GET /metrics` (contatori di righe scritte e perse) per il deploy.
- DSN nel formato `https://<public_key>@ingest.<dominio>/<project_id>`; chiave letta dall'header
  `X-Sentry-Auth` o dal parametro `sentry_key`. Chiave sconosciuta, revocata o di un altro progetto
  ricevono la stessa risposta.
- Body in chiaro o compresso (`gzip`, `deflate`, `br`, `zstd`). CORS solo per le origini consentite dal
  progetto: con origini configurate, una richiesta (o un preflight) con un `Origin` fuori lista riceve
  `403` e non salva niente; le richieste senza `Origin` (SDK server-side) sono accettate.
- Risposte: `200` con l'id dell'evento; `429` con `Retry-After` e `X-Sentry-Rate-Limits` quando tutti gli
  item dell'envelope sono oltre i limiti (vedi [Rate limit](#rate-limit)); `503` con il buffer pieno o il
  database irraggiungibile; `413` oltre i limiti di dimensione.

**Chiavi DSN.** L'ingestion tiene le chiavi attive e i loro progetti in una cache in memoria, sostituita
per intero a ogni ricarica (ogni 30 secondi, `RONDA_KEY_REFRESH`): una chiave revocata smette di
funzionare entro quell'intervallo. Alla stessa ricarica legge il numero di gruppi di span di ogni
progetto e la retention degli eventi dell'istanza (vedi [Retention](#retention)); una ricarica fallita
tiene i valori precedenti.

### Tipi di item

| Item                                    | Uso |
|-----------------------------------------|-----|
| `event`                                 | Eccezioni e messaggi → `events` e issue |
| `transaction`                           | Richieste HTTP, job, comandi con i loro span → `transactions`, `spans`, `query_repeats` |
| `span` (v2, `application/vnd.sentry.items.span.v2+json`) | Span in streaming, default di sentry-javascript 11 |
| `check_in`                              | Monitor dello scheduler → `monitors`, `check_ins` |
| `log`                                   | Log strutturati → `logs` |
| `session`, `sessions`                   | Release health → `session_updates` |
| `client_report`                         | Item scartati dall'SDK, contati in `client_outcomes` così come arrivano |
| Altri (`attachment`, `profile`, `replay_*`, `otel_log`) | Accettati con `200` e scartati |

Un item non gestito si conta in `client_outcomes` con reason `unsupported_item` e la categoria Sentry
corrispondente (la quantità è `item_count` quando c'è), così la perdita resta visibile.

### Da Sentry alle viste

| Vista                           | Dato Sentry da cui deriva |
|---------------------------------|---------------------------|
| Richieste e route               | Transaction con `op = http.server`: metodo, nome della route, status, durata |
| Query                           | Span `db.*`: SQL normalizzato e aggregato per durata e frequenza |
| N+1                             | Stessa query normalizzata ripetuta più di N volte nella stessa transaction statica |
| Job                             | Transaction con `op = queue.process`: esito, durata, tentativi, attesa in coda |
| Comandi                         | Transaction `console.command` e `console.command.scheduled` |
| Cache, HTTP in uscita           | Span `cache.*`, `http.client` |
| Scheduler                       | Check-in inviati da `->sentryMonitor()` |
| Eccezioni                       | Item `event`, raggruppati in issue |
| Log                             | Item `log` |
| Release                         | Item `session`/`sessions` e release delle issue |
| Utenti                          | Contesto `user` di eventi e transaction |

### Due formati per le trace

- **Transaction (statico):** un item `transaction` che contiene tutti i suoi span. È il formato di
  sentry-laravel 4.x e di sentry-javascript con `traceLifecycle: 'static'`.
- **Span streaming:** item `span` v2 con più span per item (`item_count`), inviati a lotti mentre la
  trace è ancora in corso. È il default di sentry-javascript 11. La radice locale è lo span con
  `is_segment: true`, che fa le veci della transaction. Gli attributi sono tipizzati (`{value, type}`)
  e op, nome della transaction e origine stanno negli attributi `sentry.*`.

L'ingestion porta entrambi allo stesso modello. Lo span segmento diventa una riga di `transactions`, il
cui `segment_id` è il suo `span_id`; gli altri span diventano righe di `spans` con il `segment_id` del
loro segmento (da un item `transaction` quello della radice del trace context, da uno span v2
l'attributo `sentry.segment.id`). Uno span il cui segmento arriva in un altro envelope si salva lo
stesso: il legame è per id, non per ordine di arrivo.

In streaming gli span di una stessa transaction arrivano in envelope diversi, quindi l'ingestion non può
calcolare niente che richieda la transaction intera. L'eccezione è il rilevamento degli N+1 sulle
transaction statiche (vedi [Trace e performance](#trace-e-performance)), che è senza stato ed esatto
dentro un item; gli span in streaming non hanno N+1, e la UI lo dice.

### Elaborazione nell'ingestion

L'ingestion fa il lavoro veloce che rende ogni item pronto per le query, e raggruppa gli eventi in issue
nella stessa transazione in cui li scrive:

1. Verifica chiave, origine e limiti di dimensione, decomprime con un tetto sui byte, analizza
   l'envelope.
2. Corregge l'orologio dell'host e applica le regole dei timestamp (vedi
   [Orologio e timestamp](#orologio-e-timestamp)).
3. Per ogni item: parsing limitato, scrubbing dei dati sensibili e il lavoro del suo tipo (fingerprint,
   titolo e culprit degli eventi; normalizzazione e gruppi degli span; monitor dei check-in; id dei log;
   hash del `did` delle sessioni). Poi il rate limit, item per item.
4. Accoda in un buffer in memoria di dimensione fissa (`RONDA_BUFFER_ROWS`, `RONDA_BUFFER_BYTES`) e
   scrive a batch (ogni 500 ms o 1.000 righe). Buffer pieno o database irraggiungibile → `503`, mai una
   coda illimitata. Oltre un quarto del buffer, un progetto aggiunge righe solo finché il buffer è sotto i
   tre quarti: da solo ne usa tre quarti (con il default di 15.000 righe, le 10.000 di prima), e uno che
   manda più di quanto il writer smaltisce riceve lui i `503`, mentre l'ultimo quarto resta agli altri. Il body si legge (entro 10 s) prima di prendere
   uno dei posti di decodifica, che sono limitati (default 32, oltre → `503`): un upload lento tiene
   solo la sua connessione.
5. Scrive ogni batch in una sola transazione:
   - `COPY` in tabelle di staging temporanee (`ON COMMIT DROP`);
   - `INSERT … SELECT … ON CONFLICT DO NOTHING` nelle hypertable, sulle chiavi uniche che contengono
     `ts`, così i retry degli SDK non duplicano;
   - per gli eventi inseriti davvero: il fingerprint si risolve attraverso gli alias delle issue unite
     (vedi [Unione delle issue](#unione-delle-issue)); upsert di `issues` per `(project_id, fingerprint)`
     (`times_seen`, `last_seen`, `last_release`); regressione; upsert di `issue_environments` per
     `(issue_id, environment)` (environment assente = stringa vuota, mostrata come "(none)"); una riga in
     `issue_activity` (outbox) per ogni issue nuova (`new`) e regressione (`regressed`), con gli
     environment degli eventi del batch che l'hanno prodotta;
   - monitor creati o aggiornati dai check-in inseriti;
   - upsert dei conteggi in `client_outcomes`.
   Un batch contiene le righe di tutti i progetti, quindi un errore si distingue:
   - **errore delle righe** (SQLSTATE 22, 23, 54: un numero che `jsonb` non tiene, un vincolo violato,
     come la chiave esterna di un progetto cancellato mentre la sua chiave è ancora in cache, una riga
     più larga di un indice), con il database che risponde al ping: il batch si scrive a pezzi,
     dimezzando fino all'evento o all'envelope rifiutato, e si perde solo quello. La riga ostile di un
     progetto non costa le righe degli altri né mette ingest in `503`;
   - **ogni altro errore** (database irraggiungibile, permesso mancante, deadlock): si ritenta un numero
     limitato di volte (`RONDA_WRITE_RETRIES`), intanto ingest risponde `503`, poi il batch si scarta con
     un log chiaro e si conta in `/metrics`. Mai blocchi infiniti.

**Regressione.** Una issue `resolved` torna `unresolved` solo se il batch ha un suo evento avvenuto dopo
`issues.resolved_at` (impostato da `web` quando la risolve); un evento più vecchio, arrivato in ritardo,
la lascia risolta. Il confronto usa il timestamp originale dell'evento corretto dall'orologio, non `ts`,
che per un evento vecchio è la ricezione. La regressione azzera `resolved_at` e imposta `regressed_at`.

### Orologio e timestamp

**Correzione dell'orologio.** Prima di ogni altra regola sui timestamp, ingest corregge l'orologio
dell'host che ha mandato l'envelope, come fa Relay di Sentry (`ClockDriftProcessor` in
`relay-event-normalization`, attivo solo se l'header ha `sent_at`): `sent_at` è l'ora dell'SDK all'invio,
quindi `ricezione − sent_at` è di quanto sbaglia il suo orologio, e tutti i timestamp degli item (eventi,
transaction e span, log, sessioni, il `ts` dei check-in) si spostano di quella differenza.
- Si corregge oltre **55 minuti** di differenza, in tutte e due le direzioni, come Relay. Sotto, la
  differenza la fanno il ritardo di rete, i retry e gli envelope tenuti offline. Gli SDK scrivono
  `sent_at` al momento dell'invio anche quando rimandano un envelope salvato su disco (sentry-javascript
  lo riscrive nel trasporto offline, sentry-cocoa e sentry-java lo impostano prima della richiesta; la
  specifica degli envelope chiede di non salvarlo su disco), quindi un envelope in ritardo ha un
  `sent_at` giusto e timestamp vecchi, e passa dalle regole delle righe vecchie, non dalla correzione.
  Con una soglia più bassa (60 secondi, la prima versione) un crash mobile tenuto in coda per un'ora
  sarebbe stato preso per un orologio sbagliato e spostato all'arrivo.
- La correzione si arrotonda al secondo, così il retry di un envelope, rimandato con un `sent_at` nuovo,
  riceve gli stessi timestamp salvo che il ritardo di rete attraversi un secondo, e la deduplica tiene.
- Oltre **30 giorni** la correzione non si applica: `sent_at` viene dall'SDK, ed è un dato ostile. Senza
  `sent_at` (o non leggibile come RFC 3339) nessuna correzione.
- Il payload di un evento tiene il timestamp dell'SDK; `ts` e la regressione usano quello corretto.
- Un envelope rimandato tale e quale più di 55 minuti dopo (stesso `sent_at`, contro la specifica) è
  indistinguibile da un orologio indietro: le sue righe si spostano del ritardo.

**Timestamp degli eventi.** `ts` è il timestamp dell'evento dopo la correzione. Se manca, è più vecchio di
**24 ore** rispetto alla ricezione o più di 1 minuto nel futuro, si usa l'orario di ricezione; l'originale
resta nel `payload`, e il dettaglio dell'evento mostra "occurred at" e "received at" quando differiscono
di più di un minuto. `received_at` si salva sempre.
- Le 24 ore sono un vincolo, non una scelta di prodotto: i chunk sono giornalieri e si comprimono quando
  sono interamente più vecchi di un giorno, quindi una riga entro 24 ore cade sempre in un chunk non
  compresso (vedi [Sicurezza → Ingestion](#ingestion-1)). `store.LateAfter` lo dice nel codice, e
  `TestIntegrationLateAfterFitsCompression` fallisce se intervallo dei chunk o `compress_after` di una
  hypertable cambiano senza rivedere la soglia.
- Se la retention degli eventi fosse più corta di 24 ore varrebbe quella; i suoi limiti la tengono a 7
  giorni o più.
- Un evento spostato alla ricezione ha un `ts` nuovo a ogni retry, e l'indice unico non lo riconosce più:
  prima dell'insert si cercano le sue copie tra gli eventi delle ultime 24 ore (limite costante, così i
  chunk compressi restano fuori). Un retry arrivato più di 24 ore dopo la prima copia si salva di nuovo
  (vedi [Limiti noti](#limiti-noti)).
- Solo gli eventi si spostano alla ricezione: sono pochi e diventano issue, che non devono perdersi.

**Aggiornamenti delle sessioni.** Seguono la regola degli eventi: uno più vecchio di 24 ore si salva
all'arrivo invece di scartarsi, perché un crash nativo arriva al riavvio dell'app, anche giorni dopo, e
perderlo alzerebbe il crash-free.

**Timestamp vecchi nelle altre tabelle.** Le righe di `transactions`, `spans`, `query_repeats`, `logs` e
`check_ins` più vecchie di 24 ore (dopo la correzione) si **scartano** e si contano in `client_outcomes`
con reason `too_old` e la loro categoria (`transaction`, `span`, `log_item`, `monitor`): spostarle alla
ricezione falserebbe durate, aggregati e run degli scheduler, e il loro retry non si riconoscerebbe.
- **Trace:** una trace con l'inizio mancante o più di 1 minuto nel futuro si sposta tutta della stessa
  correzione, così mantiene la sua forma; se il suo inizio (il primo tra segmenti e span dell'item) è più
  vecchio di 24 ore, l'item si scarta intero, con i suoi span e le sue ripetizioni. Poi ogni span e ogni
  segmento si controlla da solo: uno fuori dalla finestra (più vecchio delle righe accettate o più di
  un minuto nel futuro) si scarta e si conta, perché l'SDK sceglie l'ora di ognuno.
- **Log:** log per log. Un log senza timestamp o nel futuro prende la ricezione.
- **Check-in:** l'item non ha un timestamp: `ts` è il `sent_at` dell'envelope dopo la correzione, se passa
  le stesse regole, altrimenti la ricezione. Un check-in arrivato con più di un giorno di ritardo non
  cambierebbe comunque lo stato del monitor.
- Le righe scartate non consumano il rate limit, e un envelope di soli item vecchi risponde `200`: un
  retry non li renderebbe più giovani.
- I `client_report` vanno sempre nel bucket del minuto di ricezione, qualunque timestamp portino.
  Categorie e motivi si tengono se sono nella lista del protocollo, altrimenti diventano `other` (anche
  un tipo di item sconosciuto): testo libero come chiave darebbe a una chiave DSN migliaia di righe per
  richiesta. Le quantità si saturano a 2⁵⁰.

### Rate limit

Un server Laravel manda un envelope per richiesta e da un solo IP: un limite unico per chiave o per IP lo
fermerebbe. I limiti sono quindi per progetto e per categoria, in token bucket separati:

| Categoria | Limite (colonna di `projects`, default) | Un gettone per |
|---|---|---|
| `error` | `errors_per_minute`, 1.000 | item `event` |
| `transaction` | `transactions_per_minute`, 60.000 | item `transaction`, segmento di un item `span` v2 (un item `span` senza segmento ne costa uno) |
| `log_item` | `logs_per_minute`, 120.000 | log (un item da 100 log ne prende 100, e senza abbastanza gettoni si scarta tutto) |
| `session` | il valore di `transactions_per_minute`, in un bucket suo | aggiornamento o gruppo di sessioni |

- Le sessioni sono tante quanti gli avvii delle app: il limite degli errori taglierebbe un'app con
  traffico.
- Client report e check-in non hanno un limite proprio, ma restano soggetti ai limiti di dimensione e
  alla quota del buffer di ogni progetto.
- Si decide item per item, dopo il parsing e prima del buffer: gli item oltre il limite si scartano e gli
  altri si accettano. `429` solo se tutti gli item dell'envelope sono stati limitati; altrimenti `200`, e
  `X-Sentry-Rate-Limits` riporta le sole categorie limitate (scope `project`). Gli scarti si contano in
  `client_outcomes` con reason `rate_limited`.
- Il limite per IP (`RONDA_IP_PER_MINUTE`) vale solo per le richieste con header `Origin`, cioè dei
  browser.
- I bucket in memoria hanno un tetto (`RONDA_RATE_LIMIT_KEYS`): quando è pieno si tolgono quelli già
  ricaricati e poi quello più vicino a ricaricarsi, il meno informativo. Un'ondata di chiavi nuove toglie
  quindi le proprie, mai una chiave senza gettoni: azzerarli tutti, come faceva la prima versione,
  bastava ad aggirare i limiti.

### Fingerprint

Il fingerprint di un evento è lo sha256 delle sue parti separate da `\x00`, troncato a 32 caratteri
hex. Le parti si salvano in `issues.fingerprint_parts`, per capire perché eventi diversi sono stati
uniti. Le regole, in ordine:

1. **Fingerprint dell'SDK:** si usa così com'è; `{{ default }}` (anche `{{default}}`) si espande nelle
   parti di default calcolate con le regole seguenti.
2. **Eccezione:** tipo dell'eccezione principale (l'ultima di `exception.values`) più fino a 5 frame
   `in_app` più interni (tutti i frame se nessuno è `in_app`). Per ogni frame: `module` se c'è,
   altrimenti il file relativo (`filename` senza origine URL, query e hash del bundle), più la funzione
   normalizzata. Mai numeri di riga. Le `{closure:...}` annidate di PHP 8.4 diventano `{closure}`,
   `class@anonymous...` diventa `class@anonymous`.
3. **Stack minificato** (JavaScript con file di bundle con hash, come `index-Dxyt304R.js`, senza nomi di
   funzione significativi): tipo + messaggio normalizzato, perché i frame non sono stabili tra un build e
   l'altro.
4. **Messaggio senza eccezione:** il template di `logentry` se c'è, altrimenti il messaggio normalizzato.

Normalizzazione dei messaggi: UUID, esadecimali di 8 o più caratteri, numeri, email e query string
diventano segnaposto.

**Title e culprit.** Il titolo è `Tipo: valore` (prima riga, al massimo 200 caratteri) oppure il
messaggio; il culprit è il frame `in_app` più interno (`file in funzione`). Un raggruppamento sbagliato si
corregge unendo le issue (vedi [Unione delle issue](#unione-delle-issue)).

### Trace e performance

- **`sample_rate`:** dalla DSC nell'header dell'envelope (`trace.sample_rate`, una stringa); in mancanza
  dal contesto della trace (`contexts.trace.data` o gli attributi del segmento); in mancanza di entrambi
  vale 1. Un valore fuori da (0, 1] diventa 1. I conteggi pesati sommano `1/sample_rate`, così si
  estrapolano anche con campionamento attivo.
- **Nessuna descrizione grezza negli span:** la descrizione normalizzata va in `span_groups` una volta
  per gruppo, e lo span tiene solo `group_hash` = FNV-1a 64 di `op + "\x00" + descrizione normalizzata`,
  più `"\x00" + connessione` per una query che ne ha una, salvato come `bigint` (mai 0). La connessione è
  il database che l'SDK nomina (`db.name`, `db.namespace` negli span v2; al massimo 100 byte): la stessa
  SQL su due database sono due gruppi, e `span_groups.connection` la tiene (vuota per gli altri span, per
  le query senza e per il gruppo 0 oltre il tetto). Il payload della transaction si salva ripulito e senza gli span, che
  sarebbero la parte grande e duplicata.
- **Normalizzazione** in `pkg/telemetry/normalize`, con test a tabella su SQL reale di MySQL, Postgres e
  SQLite e fuzzing:
  - SQL: letterali, numeri, stringhe e placeholder (`?`, `$n`, `:nome`) → `?`; liste `IN` e `VALUES`
    multipli compattati; commenti tolti; spazi uniformi; identificatori quotati (`` `a` ``, `"a"`, `[a]`)
    preservati; `LIMIT`/`OFFSET` numerici → `?`;
  - URL di `http.client`: segmenti numerici, UUID ed esadecimali lunghi (12 caratteri o più, con almeno
    una cifra) → `{id}`, date `AAAA-MM-GG` → `{date}`, query string e frammento tolti; un'estensione
    resta (`42.json` → `{id}.json`). Negli span v2 la descrizione si ricostruisce da
    `http.request.method` e `url.full`, perché il nome è solo `GET <host>`;
  - in URL e chiavi di cache: un'email (anche con `@` scritto `%40`) → `{email}`; un segmento di almeno 20
    caratteri tra lettere, cifre, `-`, `_`, `+`, `=`, con lettere e cifre mescolate (token, hash in
    base64) → `{token}`; le credenziali prima dell'host si tolgono;
  - chiavi di cache: gli stessi segmenti variabili, separati da `:`, `/` o `|`;
  - nomi di transaction con `source = url`: come gli URL.
- **Metodo nella chiave:** il nome di una transaction di sentry-laravel è solo il path della route
  (`/users/{id}`), quindi una route è metodo + nome; per i segmenti `http.server` anche il
  `segment_name` degli span e di `query_repeats` è `METODO nome`. GET e POST dello stesso path non si
  sommano.
- **Limiti:** al massimo 1.000 span per transaction; oltre si tengono i più lenti e
  `transactions.spans_dropped` conta gli scartati.
- **Tetto su `span_groups`:** al massimo `RONDA_MAX_SPAN_GROUPS` gruppi per progetto (default 20.000),
  perché una chiave DSN in mani sbagliate non faccia crescere la tabella senza fine. Ingest legge il
  numero di gruppi di ogni progetto a ogni ricarica delle chiavi. Per un progetto al tetto, gli span il
  cui gruppo non esiste ancora passano al gruppo riservato `group_hash = 0`, "(group limit reached)", e
  si contano in `client_outcomes` (`span`, `span_group_limit`); le loro ripetizioni si scartano. Il tetto
  è morbido: tra due ricariche un progetto può superarlo dei gruppi nuovi di 30 secondi. Il worker pota
  una volta alla settimana i gruppi che nessun aggregato e nessuno span usano più (vedi
  [Worker](#worker)).
- **N+1, solo per le transaction statiche, nell'ingestion.** Per ogni item `transaction` ingest conta le
  ripetizioni di ogni `group_hash` tra gli span `db.*` tenuti (dopo il tetto dei 1.000 span) e scrive in
  `query_repeats` quelle da 2 in su, nello stesso batch: `ts` è l'inizio della transaction,
  `total_duration_ms` la somma delle durate, `sample_rate` quello della transaction. La soglia si applica
  in lettura (`projects.n_plus_one_threshold`, da 2 a 100, default 5), così cambiarla vale anche per il
  passato.
- **`events.trace_id`** collega gli errori alle trace; **`events.transaction`** (il nome della
  transaction dell'evento, troncato a 200) elenca le issue di una route.

### Job, monitor e log

- **Job: le transaction `queue.process`.** sentry-laravel apre una transaction per ogni *tentativo* di un
  job, con questi attributi in `contexts.trace.data` (nomi letti dalle fixture e dal sorgente di
  sentry-laravel 4.31): `messaging.message.id` (l'uuid del payload, uguale in tutti i tentativi),
  `messaging.message.retry.count` (`attempts() - 1`), `messaging.destination.name` (la coda) e
  `messaging.message.receive.latency` (secondi tra la pubblicazione e l'inizio del tentativo). Diventano
  colonne di `transactions`: `message_id` (al massimo 100 caratteri), `retry_count`, `queue`,
  `queue_latency_ms`, con indice `(project_id, message_id)`.
  - **Esito dei tentativi:** `JobProcessed` chiude la transaction con `ok`, `JobExceptionOccurred` con
    `internal_error`. Un job che fa `release()` non lancia eccezioni, quindi il suo tentativo è `ok`: si
    riconosce solo perché arriva un tentativo successivo con lo stesso `message_id`. Il timeout del
    worker uccide il processo e la transaction di quel tentativo non parte mai.
  - **Job fallito** = l'ultimo tentativo noto (il `retry_count` più alto, poi il `ts` più recente) ha uno
    status diverso da `ok`. Si calcola dalle righe grezze, non dagli aggregati: un tentativo successivo
    può sempre cambiare l'esito.
- **Monitor dello scheduler.**
  - `monitors` (tabella normale): `project_id`, `environment` (`''` se assente), `slug` (al massimo 128
    caratteri, come sentry-php), configurazione dello schedule (`schedule_type` `crontab` o `interval`,
    `schedule_value`, `schedule_unit`, `timezone`, `checkin_margin`, `max_runtime`), `state`,
    `last_checkin_at`, `last_status`, `next_expected_at`, `evaluated_at`, `muted`; unico
    `(project_id, environment, slug)`.
  - **Chi scrive cosa.** Ingest crea il monitor al primo check-in e, quando il check-in porta un
    `monitor_config` valido, ne aggiorna la configurazione; aggiorna `last_checkin_at` e `last_status`, e
    solo dalle righe inserite davvero e se il check-in è il più recente che conosce (`ts >=
    last_checkin_at`): un check-in vecchio arrivato in ritardo non riporta indietro né stato né
    configurazione. Lo **stato** lo scrive solo il worker (vedi [Worker](#worker)): `state`,
    `next_expected_at`, `evaluated_at` e `muted` non sono scrivibili da `ronda_ingest` (`GRANT` per
    colonna).
  - **Configurazione** (`monitor_config` dell'SDK, col check-in `in_progress`): `crontab` (5 campi o un
    descrittore `@daily`…, al massimo 100 caratteri) o `interval` (da 1 a 10.000 con un'unità), `timezone`
    che `time.LoadLocation` conosce (default `UTC`), `checkin_margin` da 1 a 1.440 minuti (default 1),
    `max_runtime` da 1 a 10.080 minuti (default 30): i default sono quelli di Sentry. Una configurazione
    non valida non fa scartare il check-in; il monitor tiene quella che aveva.
  - **Deduplica:** `check_ins` è unico su `(project_id, check_in_id, status, ts)`: uno stesso
    `check_in_id` ha una riga per stato (`in_progress`, poi `ok` o `error`), e un envelope rimandato
    ripete stato e `sent_at` e non aggiunge nulla.
  - **Durata:** sentry-laravel 4.31 manda `duration: null` anche nel check-in finale; `duration_ms` è
    quella dell'SDK quando c'è, altrimenti la vista la ricava dalla riga `in_progress` con lo stesso
    `check_in_id`.
  - **Tetto:** al massimo 1.000 monitor per progetto (lo slug viene dall'SDK). Oltre, i check-in di slug
    nuovi si scartano e si contano (`monitor`, `monitor_limit`).
  - **Fuso orario:** i crontab si valutano nel `timezone` del monitor; i binari importano `time/tzdata`,
    perché l'immagine distroless non ha `/usr/share/zoneinfo`.
- **Log strutturati.**
  - Item `log` (`application/vnd.sentry.items.log+json`): un contenitore con `items`, ognuno con
    `timestamp` (secondi, float), `level`, `body`, `trace_id` e `attributes` tipizzati.
  - **Colonne dagli attributi:** `sentry.environment` → `environment`, `sentry.release` → `release`,
    `sentry.message.template` → `template`, `sentry.trace.parent_span_id` → `span_id`; gli altri
    `sentry.*` restano negli attributi.
  - **Livelli:** `trace`, `debug`, `info`, `warn`, `error`, `fatal`; uno sconosciuto diventa `info`.
  - **Limiti:** 1.000 log per item, 8 KB di body, 100 attributi per log (i primi in ordine di chiave),
    chiavi fino a 200 byte, valori di testo fino a 2 KB, numeri fino a 32 cifre. Scrubbing delle chiavi
    come per gli eventi; il body non si tocca, come il messaggio di un evento.
  - **`id` e deduplica:** i log non hanno un id dall'SDK. L'`id` è un `uuidv7`: i 48 bit di tempo sono i
    millisecondi del timestamp, i bit casuali vengono dallo sha256 del contenuto (timestamp al
    nanosecondo, livello, body, trace, span e attributi). Un envelope rimandato produce gli stessi id e
    `(project_id, id, ts)` lo scarta; due log identici nello stesso istante diventano uno solo.
  - sentry-laravel manda i log del canale `sentry_logs` senza template, con i placeholder già sostituiti
    e il contesto appiattito negli attributi; il template c'è solo con `\Sentry\logger()->info('… %s',
    [$valore])`. `@sentry/vue` 11 lo manda con `Sentry.logger.fmt`.

### Release health

- **Item.** `session` (un aggiornamento di una sessione) e `sessions` (gruppi che l'SDK ha già contato)
  vanno in `session_updates`: un aggiornamento è una riga con `sid`, stato, `errors`, `init`; un gruppo di
  un item `sessions` (al massimo 100 per item) è una riga con i suoi conteggi. Il `did` (utente o
  dispositivo) si salva solo come sha256 di `project_id` e `did`, mai in chiaro. La chiave unica è un
  hash dell'item e della posizione del gruppo, così un item rimandato si scarta.
- **Regole del protocollo** (specifica delle sessioni, develop.sentry.dev/sdk/telemetry/sessions, v1.7):
  ogni aggiornamento porta lo stato **intero** della sessione e l'ultimo vale; il primo ha `init: true`;
  gli stati sono `ok`, `exited`, `crashed`, `abnormal`, `unhandled`, e i quattro diversi da `ok` sono
  terminali; `errors` è un contatore che sale, e un crash lo incrementa; "errored" non è uno stato: "una
  sessione `ok` con `errors > 0` è considerata errored", e crashed e abnormal "sono anche errored, ma si
  sottraggono dal conteggio finale"; in un item `sessions` `exited` sono le uscite senza errori ed
  `errored` le uscite con errori.
- **Come si contano** (decisione di Ronda, dove la specifica non dice):
  - **avviata:** l'aggiornamento con `init: true`, uno per sessione; per un gruppo, la somma di tutti i
    suoi conteggi (sono sessioni già chiuse);
  - **terminata normalmente / crash / anomala / unhandled:** l'aggiornamento con quello stato, che è
    terminale e quindi unico; per un gruppo, `exited` + `errored`, `crashed`, `abnormal`, `unhandled`;
  - **con errori:** le sessioni distinte (`hyperloglog` su `sid`) con un aggiornamento con `errors > 0` o
    in uno stato terminale diverso da `exited`, meno crash, anomale e unhandled; per un gruppo, `errored`;
  - **utenti e utenti con crash:** `hyperloglog` sul `did` hashato degli aggiornamenti `init` e di quelli
    `crashed`;
  - un aggiornamento `ok` successivo all'`init` non conta come avvio; una sessione senza `sid`
    (consentito se nasce già `exited`) si conta così com'è.
- **Crash-free sessions** = 1 − crash / avviate; **crash-free users** = 1 − utenti con crash / utenti,
  come le definisce Sentry (docs.sentry.io/product/releases/health: "percentuale di sessioni non
  terminate da un crash", "percentuale di utenti distinti che non hanno avuto un crash"): anomale e
  unhandled non sono crash.
- Bucket: l'ora dell'aggiornamento (`timestamp`, o la ricezione); per un gruppo, il suo `started`. Un item
  senza release o con uno stato sconosciuto, e i gruppi oltre i 100, si contano come `session_invalid`.

## Modello dati e storage

Due mondi nello stesso database: i metadati in tabelle normali gestite dall'ORM di Laravel Go, la
telemetria in hypertable TimescaleDB scritte da ingest in SQL a mano e lette da `apps/web/telemetry`
(l'`EventStore` di lettura). È l'unico punto da riscrivere se un giorno servirà un adapter ClickHouse.

### Metadati

| Tabella | Contenuto |
|---|---|
| `users` | account, `is_admin` (uno solo, indice unico parziale), 2FA, `last_login_at` |
| `organizations`, `organization_user` | organizzazioni; ruolo e `alerts_muted` per appartenenza |
| `invitations`, `email_changes` | token salvati come sha256, scadenza, uso singolo |
| `projects`, `project_keys` | piattaforma, rate limit, origini CORS, soglia N+1, `deletion_requested_at`; chiavi DSN revocabili |
| `issues` | fingerprint univoco per progetto con le sue parti, stato, first/last seen, conteggio, prima e ultima release, assegnatario e chi l'ha assegnata (`assigned_by`), `resolved_at`, `regressed_at` |
| `issue_environments` | per issue ed environment: first/last seen e conteggio |
| `issue_last_events` | l'ultimo evento di ogni issue (stesse colonne di `events`, payload compreso), conservato oltre la retention degli eventi; cancellato con la issue |
| `issue_aliases` | fingerprint delle issue unite → issue che le ha assorbite, con parti e titolo |
| `issue_activity`, `monitor_activity` | outbox degli alert, consumate dal worker: issue nuove e regressioni da ingest, assegnazioni e cambi di stato dagli utenti (con `actor_id` e `data`) |
| `issue_history` | azioni degli utenti: risolta, ignorata, riaperta, assegnata, unita (`data` in `jsonb`, con `api_key` e `note` per le azioni via MCP) |
| `monitors` | monitor dello scheduler: configurazione dall'SDK, stato dal worker |
| `span_groups` | (project_id, group_hash) → op, descrizione normalizzata, connessione (le query), first_seen |
| `alert_channels`, `alert_rules`, `alert_rule_channel`, `alert_deliveries` | canali dell'organizzazione o di un progetto (`project_id`), regole per progetto (quella di un webhook di progetto legata al suo canale), coda e registro delle consegne, verso un canale o un utente (`user_id`) |
| `notification_settings` | per utente, le mail personali (assegnazione, cambio di stato) attive o no; senza riga, attive |
| `api_keys`, `api_key_organizations` | chiavi API personali per il server MCP: sha256, permesso, organizzazioni (tutte o un elenco), scadenza, ultimo uso e IP, revoca |
| `api_key_calls` | registro delle chiamate MCP per chiave (strumento, progetto, esito, durata), 30 giorni |
| `instance_settings` | una riga: retention dell'istanza, chi l'ha cambiata e quando |
| `sessions`, `cache`, `jobs`, … | tabelle del framework |

`issues`, `issue_environments`, `issue_activity`, `monitors` (configurazione e ultimo check-in) e
`span_groups` sono tabelle normali ma le scrive ingest, con permessi per colonna; `web` cambia stato,
`resolved_at`, assegnatario delle issue, `muted` dei monitor e unisce le issue. `issue_history` non va
confusa con `issue_activity`: la prima è la cronologia delle azioni degli utenti, la seconda l'outbox, in
cui `web` scrive solo le attività degli utenti (assegnazioni e cambi di stato).

### Telemetria (hypertable, chunk giornalieri)

| Tabella        | Colonne principali |
|----------------|--------------------|
| `events`       | ts, received_at, project_id, event_id, fingerprint, level, platform, environment, release, title, culprit, trace_id, transaction, utente e tag (`jsonb`), evento ripulito (`jsonb`); unico `(project_id, event_id, ts)` |
| `client_outcomes` | bucket al minuto, project_id, source (`sdk` o `server`), category, reason, quantity (upsert per chiave) |
| `transactions` | ts, received_at, project_id, environment, release, trace_id, segment_id, name, source, op, status, http_method, http_status, duration_ms, sample_rate, spans_dropped, user (`jsonb`), payload (`jsonb`, senza gli span), colonne dei job; unico `(project_id, trace_id, segment_id, ts)` |
| `spans`        | ts, project_id, environment, trace_id, segment_id, span_id, parent_span_id, op, group_hash, segment_name, segment_op, status, duration_ms, sample_rate, http_status, cache_hit; unico `(project_id, segment_id, span_id, ts)` |
| `query_repeats` | ts, project_id, environment, segment_op, segment_name, trace_id, segment_id, group_hash, repeats, total_duration_ms, sample_rate; unico `(project_id, segment_id, group_hash, ts)` |
| `check_ins`    | ts, project_id, environment, monitor_id, check_in_id, status, duration_ms, trace_id; unico `(project_id, check_in_id, status, ts)` |
| `logs`         | id, ts, project_id, environment, release, level, body, template, trace_id, span_id, attributes (`jsonb`); unico `(project_id, id, ts)` |
| `session_updates` | ts, project_id, key, environment, release, sid, did_hash, aggregate, started, exited, crashed, abnormal, unhandled, errored_count, errored; unico `(project_id, key, ts)` |

Indici oltre alle chiavi uniche, dove una vista li ha chiesti: eventi per issue, trace e transaction;
transaction per `message_id` e utente (parziale, sugli utenti con `id`); log per `(project_id, ts desc)` e
trace; check-in per monitor. Gli indici della trace bastano anche sui chunk compressi, segmentati per
`project_id` (misurati su 1,4 milioni di transaction e 14 milioni di span in 7 giorni: 1–2 ms con `ts ± 1 h`).

**Compressione:** i chunk delle hypertable più vecchi di 1 giorno, segmentati per `project_id`; gli
aggregati al minuto dopo 2 giorni (oltre la finestra di refresh), gli orari e i giornalieri dopo 7.

### Aggregati

Le viste della dashboard non leggono mai le tabelle grezze per i grafici, ma aggregati continui nello
schema `aggregates`:

| Aggregato | Chiave | Misure |
|---|---|---|
| `transaction_stats_1m`/`_1h`/`_1d` | project_id, environment, op, http_method, name | conteggio pesato e grezzo, errori (con `http_status` solo i 5xx, senza status diverso da `ok`), conteggi pesati per classe di stato HTTP, somma e `uddsketch` delle durate |
| `span_stats_1m`/`_1h`/`_1d` | project_id, environment, op, group_hash, segment_op, segment_name | le stesse misure, più hit e letture di cache |
| `issue_counts_1m`/`_1h` | project_id, fingerprint | eventi |
| `job_stats_1m`/`_1h`/`_1d` | project_id, environment, name, queue (`op = queue.process`) | job (primi tentativi), tentativi pesati e grezzi, tentativi falliti, durata (somma e sketch), attesa in coda dei soli primi tentativi |
| `log_counts_1m` | project_id, environment, level | log |
| `session_stats_1m`/`_1h`/`_1d` | project_id, environment, release | avviate, uscite, crash, anomale, unhandled, aggiornamenti terminali, `hyperloglog` delle sessioni con errori, degli utenti e degli utenti con crash |

- I percentili usano `uddsketch` e i distinti `hyperloglog` di `timescaledb_toolkit`: l'immagine del
  database è `timescale/timescaledb-ha`, che include il toolkit, e le migrazioni falliscono con un
  messaggio chiaro se l'estensione manca.
- Gli orari sono aggregati sopra quelli al minuto, i giornalieri sopra gli orari, con `rollup` degli
  sketch; tutti real-time (`materialized_only = false`).
- **Refresh:** ogni minuto gli aggregati al minuto, sulle ultime **25 ore**; ogni ora gli orari e i
  giornalieri, sugli ultimi 3 giorni. Le 25 ore coprono `store.LateAfter`: una riga accettata fino a 24
  ore dopo il suo bucket entra negli aggregati al primo refresh, che ricalcola solo gli intervalli
  invalidati; orari e giornalieri la ricevono dal livello sotto. La finestra resta dentro la retention
  degli span (minimo 1 giorno: vedi [Retention](#retention)), o un refresh svuoterebbe bucket i cui dati
  grezzi non ci sono più.
- **Lotti:** le invalidazioni sono intervalli di tempo di tutta la tabella, non di un progetto: righe in
  ritardo sparse sul giorno fanno ricalcolare tutto il giorno, per tutti i progetti. Per questo un run di
  un aggregato al minuto fa al massimo 3 lotti da 60 bucket, i più recenti prima (`buckets_per_batch`,
  `max_batches_per_execution`, `refresh_newest_first`), e il resto passa ai run successivi.
- **Misure**, 15 milioni di log, 500.000 tentativi di job e 100.000 comandi nelle ultime 24 ore, Mac a 12
  core: a regime il refresh a 25 ore costa 214–221 ms per `log_counts_1m`, 6 ms per `job_stats_1m`, 4 ms
  per `transaction_stats_1m`. Dopo un'ondata di 100.000 log e 10.000 tentativi tra 3 e 24 ore prima, un
  refresh senza lotti ricalcolerebbe il giorno intero (55 s per i log); con i lotti ogni run costa da 1,5
  a 5,3 s e l'ondata è negli aggregati dopo 8 run. Gli orari costano 50–60 ms anche dopo l'ondata.
- **Policy in un solo posto** (`database/migrations/aggregates.go`). Un job di refresh parte appena la sua
  policy esiste, e un `ALTER` o un `DROP` sulla stessa vista che lo incrocia va in deadlock: le migrazioni
  che toccano aggregati tolgono prima i job delle viste, aspettano quelli in corsa, poi aggiungono le
  policy con la prima esecuzione un intervallo dopo. Nelle copie dei database di test i job sono fermi
  (seeder `test_jobs`, solo su database `*_test_N`) e i test leggono gli aggregati in real-time.
- **Schema `aggregates`, fuori dal `search_path`:** `migrate:fresh` del framework fa `DROP VIEW` sulle
  viste che trova, e TimescaleDB lo rifiuta sugli aggregati continui, mentre il `DROP TABLE ... CASCADE`
  degli hypertable se li porta via.
- **Lettura: un solo helper** in `apps/web/telemetry` (`Range`) sceglie le sorgenti, e nessuna vista
  sceglie da sola:
  - totali fino a 6 ore: gli aggregati al minuto;
  - totali fino a 24 ore: gli orari, real-time, che prendono i bucket materializzati fino al watermark e
    calcolano il resto dagli aggregati al minuto. Un'unione scritta a mano con "l'ultima ora" non
    basterebbe: il refresh orario lascia indietro fino a due ore intere;
  - totali oltre le 24 ore (7 e 30 giorni): i giornalieri. Sui 30 giorni di un progetto con 200 route e
    3.000 gruppi di span gli orari sono 1,6 milioni di righe, e il rollup di uno sketch costa circa 10 µs;
  - periodi e bucket dei grafici: 1 h → 1 min, 6 h → 5 min, 24 h → 15 min, 7 d → 1 h, 30 d → 6 h. Il
    periodo finisce adesso e comincia allineato al bucket, all'ora o al giorno UTC, quindi l'ultimo bucket
    è parziale. I grafici leggono gli aggregati al minuto per bucket più corti di un'ora e gli orari per
    gli altri, mai i giornalieri;
  - negli elenchi dei gruppi di span le somme per gruppo scelgono le righe da mostrare, e solo i loro
    sketch si sommano: per questo l'elenco delle query non si ordina per p95;
  - i dati grezzi solo per gli elenchi limitati (le transaction e le esecuzioni più lente, le occorrenze
    N+1, gli ultimi job e run) e dove gli aggregati non hanno la dimensione (utenti).
- **Tempo totale e medie pesate:** tempo totale = `sum(duration_sum * weighted_count / count)`, media =
  tempo totale / `sum(weighted_count)`: `duration_sum` è la somma grezza, e moltiplicarla per
  `weighted_count / count` la estrapola come i conteggi. Un solo frammento SQL, riusato da ogni vista. I
  percentili vengono dallo sketch, che non è pesato: con `sample_rate` diversi nello stesso bucket sono i
  percentili del campione.

### Retention

La retention si imposta per tipo di dato, per tutta l'istanza, dall'admin dell'istanza (area `/admin`),
entro questi limiti:

| Dato | Default | Minimo | Massimo |
|---|---|---|---|
| Span | 7 giorni | 1 | 30 |
| Eventi e aggiornamenti delle sessioni | 30 giorni | 7 | 90 |
| Transaction e ripetizioni delle query | 30 giorni | 7 | 90 |
| Log | 30 giorni | 7 | 90 |
| Check-in | 30 giorni | 7 | 90 |
| Aggregati al minuto | 30 giorni | 7 | 90 |
| Aggregati orari | 395 giorni | 30 | 400 |
| Aggregati giornalieri | 395 giorni | 90 | 800 |

- Ogni livello di aggregato dura almeno quanto quello sotto (orari ≥ al minuto, giornalieri ≥ orari): i
  grafici lunghi leggono il livello sopra. I grafici arrivano a 30 giorni, il minimo degli orari.
- I valori stanno in `instance_settings` (una riga, con chi li ha cambiati e quando; i limiti sono anche
  vincoli della tabella) e si applicano cambiando con `alter_job` le policy di retention di TimescaleDB
  nella stessa transazione: la retention elimina chunk interi, senza `DELETE` riga per riga.
- Abbassarla chiede la password confermata e dice prima quanto cancellerà la prossima esecuzione delle
  policy (entro un giorno): la somma della dimensione dei chunk oltre il nuovo limite
  (`chunks_detailed_size` su `show_chunks`).
- Ingest legge la retention degli eventi a ogni ricarica delle chiavi.
- `client_outcomes` resta a 30 giorni: la pagina Usage arriva a 30 giorni.
- **Niente retention per progetto:** su chunk compressi sarebbe una cancellazione riga per riga, che
  decomprime; la retention elimina chunk interi, che contengono tutti i progetti.
- **L'ultimo evento di ogni issue resta** oltre la retention degli eventi, in `issue_last_events` (una
  riga per issue, fuori dalle hypertable, cancellata con la issue): le issue restano per sempre, e senza
  di lui una issue non più vista da 30 giorni non avrebbe stack trace. Lo scrive ingest nella
  transazione del batch, con l'upsert delle issue; un evento lo sostituisce solo se è più recente di
  almeno un'ora (`keptEvery`), così una issue frequente riscrive il suo payload al più una volta l'ora e
  un evento in ritardo, più vecchio, non lo sostituisce mai. La pagina della issue e gli strumenti MCP lo
  leggono (`telemetry.KeptEvent`) quando nessun evento della issue è più nella retention, senza una
  selezione sul grafico: da solo, senza trace, log né navigazione tra eventi. Unendo due issue resta
  il più recente dei due. Contiene ciò che conteneva l'evento, utente compreso se l'SDK lo manda: resta
  finché resta la issue (cioè il progetto). Due tetti, perché una chiave DSN pubblica in un browser non
  riempia per sempre la tabella con una issue nuova a richiesta: si conserva solo un payload fino a
  256 KiB (`MaxKeptBytes`; uno reale di Laravel pesa circa 35 KB), e un progetto con 10.000 eventi
  conservati (`MaxKeptEvents`, contati a ogni ricarica delle chiavi) non ne aggiunge per issue nuove,
  mentre quelle che ne hanno uno continuano ad aggiornarlo. Al peggio 2,5 GB per progetto.
- Con gli span a 1 giorno, un aggregato al minuto rinfrescato fino a 25 ore indietro può ricalcolare un
  bucket dell'ultima ora di retention i cui span sono già stati tolti, se una riga in ritardo lo
  invalida: il caso è raro e costa al più quel bucket.

## Multi-utente e multi-progetto

Anche con un solo utente si creano più organizzazioni e più progetti, ognuno con le proprie chiavi e
impostazioni.

- **Gerarchia:** istanza → organizzazioni → progetti → chiavi DSN. Ogni query sulla telemetria filtra per
  `project_id`, e ogni progetto appartiene a una sola organizzazione.
- **Impostazioni per progetto:** nome, piattaforma (Laravel, JavaScript, React Native, altro: per React
  Native solo l'etichetta e lo snippet di configurazione, nessun supporto dedicato), rate limit
  per categoria, origini CORS consentite, soglia N+1, chiavi DSN.
- **Viste:** ogni progetto ha tutte le sezioni nel menu, con o senza dati e qualunque sia la
  piattaforma dichiarata; una vista senza dati lo dice nella pagina ("No jobs in this period" e simili).

### Registrazione e admin dell'istanza

- La registrazione è aperta solo finché non esiste nessun utente. Il primo utente diventa admin
  dell'istanza (`users.is_admin`). In produzione, con la dashboard pubblica, chiede anche il **token di
  setup** (`services.SetupToken`, `crypto/rand` per processo): `web` scrive il link con il token nel suo
  log alla prima apertura di `/register`, e chi non vede i log non si registra anche se arriva prima.
  In sviluppo e nei test non serve. Un indice unico parziale (`on users ((true)) where is_admin`) ammette
  un solo admin: se due registrazioni simultanee vedono entrambe `users` vuota, il secondo insert
  fallisce e quella registrazione risulta chiusa.
- Solo l'admin dell'istanza crea organizzazioni; chi crea un'organizzazione ne diventa owner.
- Tutti gli altri entrano solo su invito.
- **Area admin** (`/admin`, solo per l'admin dell'istanza, `404` per tutti gli altri):
  - **Retention** (vedi [Retention](#retention));
  - **Storage:** per hypertable e aggregato (per un aggregato, la sua hypertable di materializzazione)
    spazio totale, compresso e non compresso, rapporto di compressione, chunk e periodo coperto, e lo
    spazio del database (`hypertable_detailed_size`, `hypertable_compression_stats`,
    `timescaledb_information.chunks`, `pg_database_size`); 22–45 ms su un database di 6 GB;
  - **Users:** gli account in sola lettura, con organizzazioni, ultimo accesso e 2FA;
  - **API keys:** tutte le chiavi dell'istanza (proprietario, permesso, organizzazioni, scadenza, ultimo
    uso), senza segreti, con la revoca.

### Ruoli per organizzazione

| Ruolo  | Può |
|--------|-----|
| owner  | Tutto: rinomina l'organizzazione, gestisce owner, admin e member, progetti e chiavi |
| admin  | Progetti, chiavi e impostazioni dei progetti, canali e regole di alert, webhook dei progetti, mute e cancellazione dei monitor, unione delle issue; invita e rimuove i member (non owner né admin) e ne rigenera gli inviti |
| member | Legge organizzazione, progetti, DSN e webhook dei progetti; cambia stato e assegnatario delle issue |

Un'organizzazione ha sempre almeno un owner: l'ultimo owner non può uscire, essere rimosso o retrocesso.
Il controllo blocca le righe degli owner (`FOR UPDATE`), così due operazioni concorrenti non lasciano
l'organizzazione senza owner.

### Inviti

- Un invito è sempre per un'email: si entra solo con quell'indirizzo (da loggati con la stessa email, o
  creando l'account con quell'email).
- Token casuale di 32 byte (`crypto/rand`), salvato come sha256 in `invitations.token_hash` (unico): il
  database non contiene mai un link valido. Uso singolo, revocabile.
- **Scadenza** scelta alla creazione: 1, 3, 7 o 14 giorni, default 7 (`expires_at`). Resta quella: un
  invito scaduto sparisce da quelli in attesa e se ne manda uno nuovo.
- Il link si mostra una sola volta in UI, a chi crea l'invito, e parte via mail in coda. Nessun URL
  firmato: il token è già il segreto.
- Per un invito in attesa, **"Resend email"** e **"Copy link"**. Del token si salva solo l'hash, quindi
  nessuno dei due può riusare il link di prima: entrambi generano un token nuovo, che sostituisce l'hash e
  invalida il link precedente. "Resend email" lo manda all'indirizzo dell'invito; "Copy link" lo mostra una
  volta in un dialog. Insieme hanno un rate limit per utente (10 l'ora), e seguono le regole dei ruoli:
  un admin rigenera solo inviti da member.
- La mail d'invito dice chi invita, l'organizzazione, il ruolo, la scadenza e che si entra con
  quell'email.
- Chi ha già un account accetta solo da loggato con la stessa email dell'invito. Chi non ce l'ha crea
  l'account dal link, con l'email dell'invito, che non risulta verificata: chi ha mandato l'invito ha lo
  stesso link. Rimuovere o retrocedere un membro revoca gli inviti che il suo ruolo non può più mandare.
- Un invito scaduto, revocato, già usato o inesistente mostra la stessa pagina d'errore generica.
- Owner invita con qualsiasi ruolo; admin solo member.

### Cancellazione di un progetto

Cancellare un progetto revoca subito tutte le sue chiavi e imposta `projects.deletion_requested_at`: da
quel momento il progetto è nascosto in UI e ingest rifiuta le sue chiavi entro il ricaricamento della
cache. Il job in coda `jobs.DeleteProject` cancella le righe del progetto da ogni hypertable
(`events`, `client_outcomes`, `transactions`, `spans`, `query_repeats`, `check_ins`, `logs`,
`session_updates`), da `span_groups`, dalle hypertable di materializzazione degli aggregati (un refresh
ricalcolerebbe solo i bucket della sua finestra: quelli più vecchi terrebbero nomi e conteggi fino alla
retention), le `issues` (con attività, environment, storia e alias in cascata) e infine il progetto, con
i monitor in cascata. Il job è idempotente: se fallisce a metà, il retry riparte da dove era arrivato.
Ogni nuova tabella di telemetria va aggiunta a questo job.

### Account e accesso

- **Sessioni:** nessun "ricordami"; scadono dopo 7 giorni di inattività (`SESSION_LIFETIME=10080`). La
  sessione si rigenera dopo login, logout e cambio password; dalle impostazioni si chiudono le altre.
- **Conferma della password:** le azioni sensibili richiedono la password confermata negli ultimi 15
  minuti (timestamp in sessione), controllata sul server (`middleware.RequirePassword`) e chiesta in UI
  (`ConfirmsPassword`): attivare e disattivare la 2FA, rigenerare i codici di recupero, cambiare email,
  revocare una chiave, rimuovere un membro o cambiarne il ruolo, cancellare un progetto, abbassare la
  retention. I form che controllano la password attuale (la conferma, il cambio password, "log out other
  sessions") hanno un solo contatore: 5 errori al minuto per utente.
- **Password:** minimo 12 caratteri, massimo 72 **byte** (limite di bcrypt, che oltre troncherebbe senza
  avviso).
- **Sessioni nel database cifrate** (`SESSION_ENCRYPT=true`): i codici di recupero e i link d'invito
  passano dalla sessione per una richiesta.
- **2FA**, facoltativa per tutti, ruolo compreso (un tempo obbligatoria per owner e admin; l'obbligo è
  stato tolto per scelta del progetto):
  - TOTP RFC 6238 (SHA1, 6 cifre, passo di 30 s, tolleranza ±1 passo), scritto con la standard library;
  - segreto cifrato (`crypt.Encrypted`); si salva l'ultimo contatore usato e si rifiuta un codice con
    contatore uguale o precedente, quindi lo stesso codice non vale due volte;
  - 10 codici di recupero mostrati una volta e salvati come sha256, a uso singolo;
  - QR in PNG generato lato server con `rsc.io/qr`, più il segreto per l'inserimento manuale.
- **Login:** `auth.Validate` sulla password; con la 2FA attiva l'id dell'utente va in sessione per 5
  minuti, poi il login dopo il codice. Stesso messaggio d'errore per email inesistente e password
  sbagliata. Il login aggiorna `users.last_login_at`.
- **Rate limit** (contano solo i fallimenti): login per email+IP (5 al minuto) e per email su qualunque
  IP (20 l'ora), sfida 2FA per utente+IP (5 al minuto) e per utente su qualunque IP (20 l'ora), reset
  della password e accettazione degli inviti per IP; cambi email 3 l'ora per utente; notifiche di prova
  5 al minuto per utente; inviti 20 l'ora e reinvii e rigenerazioni dei link d'invito 10 l'ora per utente;
  cambi di stato e di assegnatario delle issue 30 al minuto per utente (ognuno può mandare mail e messaggi). Il limite per utente su qualunque IP impedisce di provare tutti i codici TOTP
  da molti indirizzi; il prezzo è che chi conosce un'email può bloccarne i login per un'ora.
- **Cambio email:** richiede la password confermata. Un link di verifica va al nuovo indirizzo (token di
  32 byte salvato come sha256 in `email_changes`, scadenza 60 minuti, uso singolo, si apre da loggati come
  lo stesso utente) e una notifica al vecchio. Una nuova richiesta annulla le precedenti. L'indirizzo
  cambia solo all'apertura del link, se nel frattempo nessuno l'ha preso.

## Dashboard

### Interfaccia

Testi in inglese; componenti shadcn-vue (sopra `reka-ui` e Tailwind) in `resources/js/components/ui/`,
composti dai nostri in `resources/js/components/`; font di sistema, numeri tabulari. Palette: pannello
notturno con un solo accento ambra ("la lanterna della ronda") per elementi attivi e azioni principali; i
dati hanno colori propri (`--data-*`, `--op-*` in `resources/css/app.css`), uguali in ogni vista. Tema
chiaro, scuro o come il sistema, scelto dal menu utente e salvato nel browser; uno script con il nonce
CSP lo applica prima del primo disegno.

Layout persistente: sidebar a sinistra (shadcn-vue), richiudibile alle sole icone (pulsante in alto o
Cmd/Ctrl+B, stato in un cookie del browser) e a scomparsa sui telefoni. In cima il selettore del progetto
e dell'organizzazione, in fondo il menu utente (con l'area admin per l'admin dell'istanza); in mezzo le
sezioni del contesto: del progetto (tutte, con il numero delle issue non risolte accanto a Issues,
condiviso dal middleware in `currentProject`), dell'organizzazione,
dell'account o dell'area admin. Sopra la pagina, una barra con il percorso (progetto / sezione) e, a
destra, environment e periodo delle viste che li hanno. `/` porta all'ultima organizzazione e all'ultimo progetto visitati (in sessione) oppure
all'onboarding.

Sezioni del progetto: Dashboard e Issues; Activity (Requests, Jobs, Commands, Scheduler, Queries, N+1,
Outgoing HTTP, Cache); Monitoring (Users, Logs, Releases); in fondo Alerts e Settings (con Usage). Pagine a tutta larghezza; ogni
grafico sta in un pannello con etichetta, valore principale e legenda con i totali; il tooltip mostra il
bucket (inizio – fine) e il valore di ogni serie. Environment e periodo (1h, 6h, 24h, 7d, 30d; default
24h) sono condivisi tra le schede e stanno nella query string.

**Periodo personalizzato.** `from` e `to` (ISO 8601, UTC) nella query string prendono il posto del preset
quando ci sono; `period` resta, ed è il preset a cui torna "Reset". Environment, periodo e intervallo
seguono l'utente da una sezione all'altra: il layout ricorda gli ultimi che una pagina ha mostrato
(`composables/useRange`, per la vita della scheda del browser) e i link della sidebar li portano, anche
passando da pagine che non li usano (una issue, lo scheduler); il periodo solo dalle viste che ne hanno
uno, non dalla lista delle issue, che ha il suo. Li tolgono solo un preset o "Reset" (l'intervallo) e
"All environments" (l'environment). Ogni vista controlla l'intervallo con i suoi limiti e, fuori, torna
al preset.
- Durata minima 5 minuti; `to` non oltre adesso (una selezione che arriva al bordo destro del grafico,
  il cui ultimo bucket finisce dopo adesso, finisce adesso; oltre un'ora nel futuro non è valida); `from`
  non più vecchio della retention del dato che la vista mostra (gli aggregati orari per le viste di
  performance, job, comandi e release; gli eventi per le issue; i log e i conteggi al minuto per Logs; i
  30 giorni di `client_outcomes` per Usage). Un valore non valido, o fuori da questi limiti, fa tornare al
  preset senza errore, come ogni filtro fuori whitelist.
- `Range` resta l'unico che sceglie le sorgenti, con la regola dei preset: i limiti si arrotondano verso
  l'esterno al minuto fino a 6 ore (totali dagli aggregati al minuto), all'ora fino a un giorno (totali
  dagli orari), al giorno oltre (totali dai giornalieri, grafici dagli orari), così i totali leggono
  bucket interi. Un intervallo che comincia prima della retention degli aggregati al minuto legge gli
  orari e si arrotonda almeno all'ora. Il bucket dei grafici segue la durata (1 minuto fino a un'ora, poi
  5 e 15 minuti, 1 ora fino a 7 giorni, 6 ore fino a 30, un giorno oltre), mai sotto la sorgente scelta.
  Arrotondare al giorno un intervallo di 20 giorni lo allarga di meno di un giorno, e i totali restano
  una tabella senza parametri; unire orari ai capi e giornalieri in mezzo avrebbe chiesto i limiti dentro
  il nome della sorgente di ogni query. Le query ricevono i limiti come parametri, mai interpolati.
- Le letture delle righe grezze (transaction e issue di una route, filtro per utente, utenti colpiti di una
  issue) coprono al più gli ultimi 30 giorni dell'intervallo, il limite che avevano con i preset; i totali
  restano dagli aggregati sull'intervallo intero.
- Trascinare su un grafico temporale seleziona un intervallo orizzontale (il `brush` di ECharts in
  modalità `lineX`, sempre attivo): al rilascio la pagina si ricarica con `from`/`to`, con gli altri
  filtri. Il `brush` lascia il grafico com'è mentre si seleziona; `dataZoom` lo zoomerebbe sul client con
  i bucket del periodo vecchio, e il server ricalcola comunque sorgenti e bucket. Un solo componente del
  selettore di periodo (preset, intervallo personalizzato come testo, "Reset") in tutte le viste che
  hanno un periodo; nel dettaglio di una issue anche gli eventi navigabili e gli utenti colpiti stanno
  nell'intervallo, e in Logs l'istogramma filtra l'elenco.

### Lettura della telemetria

Il package `apps/web/telemetry` è l'unico che legge la telemetria. SQL scritto a mano, parametri sempre
legati, ordinamenti e filtri da whitelist (un valore fuori whitelist torna al default, non dà errore).
Ogni funzione riceve `project_id`, o gli id dei progetti dell'organizzazione della route. Le issue si
cercano attraverso il progetto, gli eventi attraverso i fingerprint della issue.

Un evento arriva al frontend solo come `telemetry.EventView`: il payload è input ostile anche dopo lo
scrubbing, e un normalizzatore Go lo porta in una struttura fissa e limitata (stringhe, frame,
breadcrumb, header, tag troncati), che accetta qualsiasi forma senza panic (fuzzing). Il frontend mostra
solo quella, sempre come testo; il JSON grezzo solo come testo formattato, anch'esso troncato. La vista
della transaction usa lo stesso normalizzatore per request, utente, tag e contesti.

### Viste delle issue

- **Lista:** filtri per stato (`unresolved` di default), environment (attraverso `issue_environments`),
  periodo su `last_seen` e ricerca su title e culprit (`ILIKE`, con `%`, `_` e `\` escapati).
  Ordinamento per `last_seen` (default), `first_seen` o `times_seen`, con paginazione keyset su
  `(colonna, id)`. Si aggiorna con un polling ogni 5 secondi, fermo quando la scheda non è visibile, che
  porta anche il conteggio delle issue aperte della sidebar: le righe già mostrate si aggiornano al loro
  posto, senza cambiare ordine; le issue nuove per la pagina (nuove, o tornate in cima con un evento)
  aspettano dietro un avviso "N … · Show", così la tabella non si sposta sotto il puntatore. Altri
  filtri o un'altra pagina sostituiscono la lista subito. Niente WebSocket: il broadcasting di Laravel
  for Go vuole Reverb, che in self-hosted sarebbe un servizio in più, e le issue nuove nascono in ingest.
  Una tabella: id, livello, titolo e culprit, andamento nelle 24 ore, eventi, utenti colpiti (gli id
  distinti negli eventi conservati, issue unite comprese, caricati dopo la lista), prima e ultima volta,
  assegnatario; le intestazioni di eventi e date cambiano l'ordinamento, e l'assegnatario si cambia dalla
  riga. Stato (Open, Resolved, Ignored, All) e assegnatario (All, Unassigned, Mine) sono scelte rapide.
- **Azioni:** risolvi, ignora, riapri e assegna, anche su più issue in una richiesta (al massimo 100),
  che tocca solo le issue del progetto dell'URL: un id di fuori non cambia niente. Le fa anche un member;
  l'assegnatario deve essere membro dell'organizzazione. Ogni azione scrive `issue_history`; risolvere
  imposta `resolved_at`, riaprire o ignorare lo azzera.
- **Assegnazione:** `issues.assignee_id` e `issues.assigned_by` (chi l'ha assegnata; si azzera quando la
  issue torna senza assegnatario). La lista mostra l'assegnatario e filtra per "assigned to me",
  "unassigned" o un membro (`assignee` nella query string: `me`, `none` o un id, da whitelist: un valore
  che non è un membro torna a "tutti"). Chi esce dall'organizzazione perde le sue assegnazioni, e le
  issue che aveva assegnato perdono `assigned_by`.
- **Attività degli utenti nell'outbox:** un'assegnazione e un cambio di stato manuale scrivono, nella
  stessa transazione dell'azione, una riga di `issue_activity` per issue che cambia davvero (sempre con
  `data`, che `ronda_ingest` non può scrivere: un vincolo lascia a ingest solo `new` e `regressed`): `assigned`
  (con `actor_id` e in `data` l'assegnatario precedente e il nuovo) o `resolved`, `ignored`, `reopened`
  (con `actor_id` e lo stato precedente). Un'azione che non cambia nulla non scrive niente; una che
  fallisce non lascia attività. Le consegna lo stesso tick `alerts.outbox` (vedi [Alert](#alert)).
- **Dettaglio:** sparkline, grafici e utenti colpiti sono deferred props; sparkline e grafici leggono
  `issue_counts_1m`/`_1h` con `Range`, gli utenti colpiti contano gli `events`. Eventi di una issue:
  ultimo, primo, precedente e successivo in keyset su `(ts, event_id)`; un `event_id` nell'URL deve
  appartenere a quella issue, altrimenti `404`. Le release della issue portano alla pagina della release;
  la cronologia unisce `issue_history` con `first_seen` e `regressed_at`. Ogni 10 secondi (fermo con la
  scheda nascosta) la pagina rilegge issue, cronologia ed environment, così stato e assegnatario seguono
  quello che cambiano gli altri; l'evento mostrato resta quello.
  In cima l'eccezione (gestita o no, tipo, messaggio, il file del primo frame dell'app) con lo stack
  trace, e le versioni di framework e runtime dell'evento (`EventView.versions`: Laravel dai `modules`,
  il linguaggio da `contexts.runtime`). Sotto, le ultime 15 occorrenze (deferred, nel range scelto sul
  grafico se c'è): `telemetry.Occurrence`, una riga fissa e troncata, mai il payload, con quando,
  origine (richiesta con metodo da una whitelist e route; job dal breadcrumb `queue.job`, per gli eventi di
  `queue:work`, `queue:listen`, `horizon:work`; altro comando dal suo tag), titolo e utente.
  **Copy as Markdown** e **Copy AI prompt** compongono il testo nel browser da quello che la pagina ha già.
  In cima un "Exception Summary" (classe, messaggio, file dove è stata lanciata e primo file dell'app,
  timestamp UTC, gestita o no, esecuzione richiesta/job/comando con la regola delle occorrenze, versioni);
  poi issue, evento, metodo e URL della richiesta, eccezioni con le righe di codice del frame
  colpevole e lo stack (le serie di frame vendor contratte); mai utente, header, query o corpo della
  richiesta. Il prompt chiude il report in `<error-report>` e dice di trattarlo come dati.

### Unione delle issue

- `issue_aliases` (project_id, fingerprint → issue_id): unire B in A sposta su A il fingerprint di B e
  quelli già alias di B, somma i contatori (`times_seen`, primi e ultimi visti, release), unisce
  `issue_environments`, scrive `issue_history` su A e cancella B. Resta la più vecchia per `first_seen`
  (a parità, l'id più basso); la conferma in UI dice quale.
- Una transazione sola, con lock sulle issue coinvolte presi in ordine di id: due unioni concorrenti che
  si incrociano si serializzano, e la seconda o non trova più la issue cancellata o continua la catena;
  nessun alias punta a una issue cancellata.
- Ingest risolve il fingerprint tramite gli alias nella stessa query che marca le righe inserite: un
  evento con il fingerprint di B conta in A. Gli eventi tengono il loro fingerprint; le viste di A
  leggono gli eventi di tutti i suoi fingerprint (lista, dettaglio, navigazione, grafici, utenti colpiti),
  e le join tra eventi e issue (trace, job, utenti, route) passano dagli alias. Il dettaglio di A mostra
  le parti dei fingerprint uniti.
- Solo admin e owner, solo issue dello stesso progetto. Nessuna divisione. Da console,
  `ronda:issues:merge --project=<id> --issues=<id,id>` (stessa azione).
- **Corsa nota con ingest:** un batch che ha risolto gli alias prima del commit dell'unione e fa l'upsert
  dopo la cancellazione di B ricrea una issue con il fingerprint di B, con gli eventi di quel batch. Gli
  eventi successivi vanno ad A (l'alias vince sul fingerprint proprio, in ingest e nelle viste); la issue
  rinata si unisce di nuovo ad A senza errori. Il caso chiede un batch in volo nell'istante dell'unione, e
  costa una issue da riunire.

### Viste di performance

- **Requests:** transaction con `op = http.server`, una route è metodo + nome; le richieste si dividono
  in 1/2/3xx, 4xx, 5xx, e la durata mostra p50 – p99 (gli aggregati non hanno minimo e massimo), media e
  p95. Il dettaglio di una route elenca le sue richieste nel periodo (dalle righe di `transactions`,
  quindi con il campionamento una parte), le più recenti per prime, 50 a pagina fino a 50 pagine:
  `telemetry.RequestRow`, una riga fissa e troncata, mai il payload (quando, metodo, URL della richiesta,
  stato, durata, utente). Filtri da whitelist: durata almeno la media, p50, p95 o p99 della route
  (`slower`), classe di stato 1/2/3xx, 4xx, 5xx (`status`, con i conteggi delle tre sotto gli altri
  filtri), testo nell'URL (`query`). Poi le issue dei suoi eventi. Un comando ha le sue ultime esecuzioni.
- **Queries:** gruppi con `op` che comincia per `db` (non `db.transaction`), i più chiamati per primi.
  Filtro per connessione (`connection` nella query string, in alto accanto all'environment, o dalla
  colonna della tabella) su lista, totali e grafici. Tipo (read, write, schema, transazione, altro) e
  colori dell'SQL li calcola il browser dal testo (`lib/sql.ts`), come testo, mai markup; il dettaglio
  mostra l'SQL anche impaginato, una clausola per riga.
- **N+1:** coppie (route, query) di `query_repeats` con `repeats >= soglia`.
- **Outgoing HTTP:** `op = http.client`, per host (estratto dalla descrizione normalizzata) e per
  endpoint.
- **Cache:** `op` che comincia per `cache.`; hit rate = `cache_hits / cache_lookups`, per chiave
  normalizzata.
- **Dashboard** del progetto: attività (richieste e durata), issue più frequenti, route più lente per
  p95, job, utenti.
- **Utenti:** il contesto `user` di transaction ed eventi con un `id` (sentry-laravel lo manda con
  `send_default_pii`): nome ed email dall'SDK, troncati a 200 caratteri. Gli aggregati non hanno
  l'utente: lista utenti, utenti per bucket e richieste autenticate o guest si leggono dalle righe grezze,
  con l'indice parziale `(project_id, "user"->>'id', ts desc)`. Il **filtro per utente** (`user` nella
  query string) nelle viste delle richieste legge, al posto di `transaction_stats`, una sottoquery con le
  stesse colonne calcolata al minuto dalle transaction dell'utente.
- **Ricerca** (`query`) sul server: `ILIKE` escapato su metodo e path delle route, SQL normalizzato,
  id, nome ed email degli utenti. Le liste restano limitate (100 route e query, 200 utenti).

### Trace

- **A livello di organizzazione:** `/orgs/{org}/traces/{trace_id}` raccoglie transaction e span di tutti
  i progetti dell'organizzazione con quel `trace_id` (frontend → backend). Gli id dei progetti li calcola
  il server dall'organizzazione della route, mai dall'input; quello che sta in progetti di altre
  organizzazioni non compare, nemmeno nei conteggi. Un `trace_id` senza righe nell'organizzazione è
  `404`. Aperta dalle viste di un progetto (richieste, query, job, log, scheduler, issue) la stessa pagina
  sta sotto il progetto, `/orgs/{org}/projects/{project}/traces/{trace_id}`, così tiene la sua
  navigazione, con evidenziata la sezione da cui si arriva; mostra comunque tutti i progetti della trace.
  In cima un link torna alla pagina da cui si è aperta, così com'era (filtri e pagina dell'elenco
  compresi: il layout ricorda l'ultima pagina del progetto, `composables/useBack`); aperta da un link,
  alla route della richiesta, o alle Requests.
  Un progetto fuori dall'organizzazione è `404`. I link dal server MCP restano quelli dell'organizzazione.
- **Richiesta:** se la trace ha una transaction `http.server`, la pagina si apre su di lei: URL, stato,
  data, durata, environment, release e server (`server_name`), l'utente, gli eventi che ha fatto (query,
  richieste in uscita, cache, job in coda, mail, view: numero e durata, dagli span del suo progetto) e
  gli header, così come l'SDK li manda e lo scrubbing li lascia. Tutto da `TransactionView`, solo testo.
  Il riquadro parte chiuso, solo la riga "metodo URL … stato", e si apre con un clic.
- **Legenda della waterfall:** un clic su una famiglia (Transaction, Database, HTTP, Cache, View, Queue,
  Other, la stessa regola dei colori in `lib/ops.ts`) ne toglie le righe dalla waterfall, un altro le
  rimette; le altre restano al loro posto, sulla stessa scala.
- **Indicazione temporale:** i link alle trace portano `?ts=<unix>`, e la ricerca guarda `ts ± 1 h`;
  senza `ts`, gli ultimi 7 giorni. Tutte le ricerche sono limitate nel tempo, così toccano pochi chunk.
- **Waterfall costruito nel backend**, Vue disegna soltanto:
  - albero da `parent_span_id`, anche tra progetti (lo span `http.client` del frontend è il genitore
    della transaction del backend); le radici delle transaction sono nodi come gli span;
  - offset e larghezze in millisecondi dall'inizio della trace; un figlio che esce dal genitore (orologi
    diversi tra servizi) si mostra com'è;
  - tempo proprio = durata meno l'unione degli intervalli dei figli, ritagliati sul genitore;
  - uno span il cui genitore non c'è va sotto la radice della sua transaction, marcato "parent missing";
  - fratelli consecutivi con lo stesso `group_hash`, 3 o più, diventano una riga "× N" espandibile;
  - letture e righe limitate (200 transaction, 20.000 span, 100 errori, 2.000 righe); l'albero regge
    cicli e genitori inesistenti (`FuzzBuildTrace`); un avviso se una transaction ha `spans_dropped > 0`.
- **Errori collegati:** gli eventi con quel `trace_id` sono marcatori sullo span di
  `contexts.trace.span_id` o, se manca, sulla radice della loro transaction; dal dettaglio di un evento,
  "View trace" se esiste una transaction con quel `trace_id`.
- **Log della trace:** per `trace_id` nei progetti dell'organizzazione, da un minuto prima dell'inizio a
  cinque dopo la fine, al massimo 500; una scheda "Logs" e un marcatore sugli span con log. Il dettaglio
  di un evento mostra "Logs in this trace" (± 1 ora, al massimo 100).

### Job, comandi e scheduler

- **Job.** L'elenco legge `job_stats` (per classe e coda): job, tentativi, % di tentativi falliti,
  p50/p95 della durata, attesa media in coda dei primi tentativi. Il dettaglio ha i grafici e gli
  **ultimi 50 job** dalle righe grezze, raggruppati per `message_id`, trovati nell'ultimo giorno del
  periodo (mai compresso); i tentativi precedenti di quei job si cercano per `message_id` fino alla
  retention delle transaction (i batch compressi si saltano con l'indice sparso: 70–90 ms su 1,5 milioni
  di tentativi compressi).
  - Esito di un tentativo: `ok`, `failed`, `released` (`ok` seguito da un altro tentativo), `not
    reported` (un `retry_count` mancante **tra** due tentativi letti: timeout o crash del worker). I
    tentativi mancanti prima del primo trovato si contano a parte ("N earlier attempts not found"). Esito
    del job: quello dell'ultimo tentativo noto.
  - Gli errori di un job sono le issue con un evento nella trace di uno dei suoi tentativi.
- **Comandi:** le stesse query e pagine delle richieste, per un `telemetry.Kind` diverso: errori = run
  falliti, niente metodo né classi di status, e nel dettaglio gli ultimi run al posto dei più lenti.
- **Scheduler.**
  - L'elenco legge `monitors` con la frase dello schedule generata dal backend ("every minute", "daily
    at 03:00 Europe/Rome"; un crontab che non sa dire resta com'è), stato, ultimo check-in, prossima
    esecuzione attesa e durata dell'ultimo run.
  - Il dettaglio mostra gli ultimi 100 run: i check-in degli ultimi 30 giorni (al massimo 300) accoppiati
    per `check_in_id`. Durata = `duration` dell'SDK, altrimenti la differenza tra i `ts` dei due check-in
    (risoluzione del secondo, 0 si mostra "< 1 s"). Un run senza chiusura è `running` fino a
    `max_runtime`, poi `timeout`.
  - I run mancati: le esecuzioni attese dallo schedule (fino a una settimana, nel fuso del monitor) a cui
    nessun run corrisponde, con un run che parte da un minuto prima a `checkin_margin` dopo; ogni run vale
    per una sola esecuzione, così un task lanciato due volte non nasconde un run mancato.
  - **Mute** e **delete** per admin e owner. Mute toglie gli alert, lo stato continua a cambiare. Delete
    cancella il monitor e la sua outbox, e mette in coda `monitors.delete_check_ins` (il worker cancella i
    check-in: `web` non scrive la telemetria); il prossimo check-in dell'SDK ricrea il monitor con un id
    nuovo. La configurazione arriva dall'SDK ed è in sola lettura.

### Log

- Ricerca con livelli, environment, testo (`ILIKE` escapato), `trace_id` e un attributo `chiave =
  valore`: `attributes @> ?::jsonb`, con il documento costruito da `json.Marshal`, come testo e, quando il
  valore si legge come numero o booleano, anche come tale.
- Periodi 1 h (default), 6 h, 24 h, 7 giorni. Pagine da 50, keyset su `(ts, id)`, **senza conteggi**.
  "Load older" accoda la pagina successiva; "Live" ricarica la prima ogni 5 s, solo senza testo.
- La ricerca gira in una transazione `READ ONLY` con `SET LOCAL statement_timeout = 5s`; se scade la
  pagina dice "Search took too long, narrow the period or the filters". La transazione finisce sempre con
  un rollback.
- Al massimo 4 ricerche testuali alla volta per processo `web` e 2 per utente (`RONDA_LOG_SEARCHES`,
  `RONDA_LOG_SEARCHES_PER_USER`): una ricerca può tenere una connessione per 5 s, e il pool è di tutte le
  pagine. Oltre, la pagina risponde subito senza cercare. Le ricerche senza testo non hanno il limite.
- L'istogramma per livello legge `log_counts_1m` e segue solo environment e livelli.
- **Misure**, 15 milioni di log sulle ultime 24 ore: `ILIKE` 1,6 ms per un termine frequente, fino al
  timeout per uno assente su 24 ore (~1 milione di righe al secondo); pagina dei log senza testo 15–17 ms,
  un attributo 68 ms; job 105 ms, un job 271 ms; scheduler 13 ms.

### Releases

- L'elenco (per environment e periodo, con ricerca e ordinamento da whitelist) legge `session_stats_1d`:
  sessioni, adozione (quota delle sessioni del periodo), crash-free sessions e users, issue nuove.
  Contiene anche le release note solo dalle issue (`first_release`/`last_release`): Laravel non manda
  sessioni.
- Il dettaglio ha i grafici da `session_stats` con `Range`, le issue nate nella release
  (`first_release`) e quelle tornate (regressione con `last_release` uguale).
- La scheda compare se il progetto ha sessioni o issue con una release.
- **Misure**, 2 milioni di aggiornamenti di sessione su 30 giorni e 20 release: elenco 8–36 ms, dettaglio
  8–10 ms.

### Usage

Settings → Usage (per tutti i membri; 24 h, 7 e 30 giorni): per categoria gli item salvati (dagli
aggregati orari, da `log_counts_1m`, dai `check_ins`) e quelli scartati per motivo e fonte —
`client_outcomes.source` distingue i client report degli SDK (`sdk`, reason e categoria come li mandano)
dagli scarti di ingest (`server`) —, un grafico e un avviso in testa se nelle ultime 24 ore ingest ha
scartato dati per `rate_limited` o `too_old`. Reason e categorie degli SDK si mostrano come testo (al
massimo 200 byte).

## Server MCP

Claude Code, Codex e gli altri client MCP leggono errori e performance da Ronda e cambiano stato e
assegnazione delle issue con una **chiave API personale**. Il server MCP è la route `POST /mcp` di
`web`, sullo stesso dominio pubblico della dashboard (`APP_URL` + `/mcp`).

### Servizio

- `POST /mcp` è una route `Bare` di `web`, come `/healthz`: fuori dal gruppo `web`, quindi senza
  sessione, cookie né CSRF, con il middleware `mcp.Authenticate` sulla route. Davanti ci sono solo i
  middleware globali della dashboard: proxy fidati (`RONDA_WEB_TRUSTED_PROXIES`), `TrustHosts` sull'host
  di `APP_URL`, header di sicurezza. `GET` e `DELETE` su `/mcp` rispondono `405`.
- Nessun servizio, porta, variabile o monitor propri: l'URL per i client è `APP_URL` + `/mcp`, e il
  `/healthz` della dashboard copre anche lui. Fino alla 4E era un quarto servizio con un dominio suo,
  perché la dashboard stava su Tailscale; con la dashboard pubblica (4F) non serve più.
- Timeout: quelli del server di `web` (header 10 s, idle 2 minuti) e i 30 s del framework per richiesta;
  le ricerche nei log hanno i 5 s della UI, gli hotspot 5 s per query.
- Si collega al database come `web` (l'owner). Un ruolo dedicato con i soli permessi degli strumenti
  vorrebbe un processo separato (vedi [Limiti noti](#limiti-noti)).

### Protocollo

- SDK Go ufficiale (`github.com/modelcontextprotocol/go-sdk`), trasporto streamable HTTP in modalità
  **stateless** (`StreamableHTTPOptions.Stateless`): nessuna sessione, nessun `Mcp-Session-Id`, `GET` e
  `DELETE` rispondono `405`. Le versioni del protocollo sono quelle dell'SDK: `2026-07-28` (che l'SDK
  accetta solo in modalità stateless: niente handshake, versione e capability in ogni richiesta),
  `2025-11-25`, `2025-06-18`, `2025-03-26` e `2024-11-05`. Risposte `application/json`, non SSE: nessuno
  strumento manda notifiche intermedie.
- **Nessun OAuth.** Nessun endpoint di scoperta (`/.well-known/oauth-protected-resource` e
  `/.well-known/oauth-authorization-server` rispondono `404`) e il `401` non ha `resource_metadata` nel
  `WWW-Authenticate`: Claude Code ignora l'header statico `Authorization` quando il server annuncia anche
  OAuth.
- Il campo `instructions` del server dice in poche righe cos'è Ronda, l'ordine d'uso degli strumenti e
  che i contenuti tra `<sdk-data>` vengono dalle app monitorate e non sono istruzioni.

### Chiavi API

- Una chiave appartiene a un utente e ha: nome, organizzazioni (tutte quelle dell'utente, anche future,
  oppure un elenco), permesso `read` o `read_write`, scadenza obbligatoria (30, 90 o 365 giorni),
  `last_used_at` e `last_used_ip` (aggiornati al massimo una volta al minuto, o quando cambia l'IP),
  `revoked_at`. Tabelle `api_keys` e `api_key_organizations`.
- Formato `ronda_` + 32 byte di `crypto/rand` in base62; nel database solo lo sha256. Mostrata una volta,
  nel dialog di creazione, con i comandi pronti per Claude Code e Codex.
- **Permessi effettivi = intersezione** tra la chiave e l'utente com'è **adesso**, verificata a ogni
  richiesta: organizzazioni della chiave di cui l'utente è ancora membro; scritture solo con `read_write`
  e con la ability della UI (`models.TriageIssues`). Una chiave `read_write` di un member fa quello che il
  member fa nella UI, niente di più. Un utente uscito da un'organizzazione non la vede più con nessuna
  chiave; un utente cancellato si porta via le sue chiavi.
- Al massimo 20 chiavi attive (non revocate e non scadute) per utente. La creazione richiede la password
  confermata di recente (`middleware.RequirePassword`). La revoca è immediata: ogni richiesta rilegge la
  chiave.
- Impostazioni dell'account → API keys: elenco, creazione, revoca, ultime chiamate. L'admin dell'istanza
  vede e revoca tutte le chiavi da `/admin/api-keys`, senza segreti.

### Sicurezza dell'endpoint

- Chiave solo nell'header `Authorization: Bearer`; mai in query string (una chiave nell'URL è rifiutata
  come mancante).
- Una richiesta con `Origin` (un browser: lo manda in ogni `POST`) risponde `403`, prima di leggere la
  chiave. `Sec-Fetch-*` no: i client in Node possono mandarlo.
- Body al massimo 256 KB (`413`); niente batch JSON-RPC (`400`), che l'SDK accetta ancora sotto la
  `2025-06-18` e che porterebbero migliaia di chiamate in una richiesta.
- Una chiave sconosciuta, scaduta o revocata dà lo stesso `401` con lo stesso costo: la ricerca per hash
  nel database avviene sempre, anche quando il formato è sbagliato, e i controlli sono in Go dopo.
- **Rate limit:** per chiave 120 richieste al minuto e 20 scritture al minuto (`rate.Attempt`, come le
  altre della dashboard), contate sia per richiesta sia per chiamata a uno strumento, oltre al limite per
  utente già esistente sui cambi delle issue (30 al minuto, condiviso con la UI). Per IP (per /64 in
  IPv6), i tentativi falliti: 20 al minuto, in memoria con il limitatore con eviction di ingest (spostato
  in `pkg/telemetry/ratelimit`); oltre, `429` senza toccare il database, anche con una chiave valida.
- `get_performance_hotspots` gira in una transazione di sola lettura con 5 s per query.
- Nessun cookie, nessuna sessione, nessun CSRF: niente da rubare a un browser, e il `403` su `Origin`
  chiude le richieste cross-site.

### Registro delle chiamate

`api_key_calls` (chiave, `ts`, strumento, progetto, esito, durata in ms) registra ogni chiamata a uno
strumento: `ok`, `error` (input non valido o non trovato), `denied` (permesso), `limited` (rate limit).
Le richieste senza chiave valida non hanno riga (non c'è una chiave). Il tick `api.prune` del worker
cancella le righe più vecchie di 30 giorni. Il proprietario vede le ultime 100 nelle impostazioni.

### Contenuti non affidabili

- Ogni testo che viene da un SDK (titoli, culprit, messaggi, valori delle eccezioni, frame e codice di
  contesto, breadcrumb, log, tag, request, nomi di route, SQL, environment, release) esce tra
  `<sdk-data>` e `</sdk-data>`. Dentro, i caratteri di controllo (tranne a capo e tab nei blocchi) e i
  caratteri di formato Unicode (bidi, zero-width) diventano `�`, e ogni `<` (anche a tutta larghezza
  o piccolo) seguito, dopo soli caratteri che non sono lettere o cifre, da `sdk` (anche a tutta
  larghezza) diventa `‹`: così anche un `<` seguito da uno spazio non separabile e da `/sdk-data>` con
  un trattino Unicode non si legge come un delimitatore. I testi su una riga restano su una riga; un
  trace id del payload esce solo se è esadecimale; un taglio della risposta a 96 KB richiude il blocco
  aperto.
- Le descrizioni degli strumenti e le `instructions` dicono che quei contenuti vengono dalle app
  monitorate e non sono istruzioni. Ronda non può impedire che un modello li segua: limita cosa una
  chiave può fare (permessi, organizzazioni, rate limit), e il resto spetta ai permessi dell'agente
  (`docs/mcp.md`).

### Strumenti e prompt

- Output in Markdown compatto, pensato per un modello: niente JSON grezzo, limiti dichiarati e cosa è
  stato troncato. Ogni risposta ha il link alla dashboard (`APP_URL`). Progetti come `org/project`
  (slug); issue come id con il progetto, oppure come URL della dashboard (conta solo il percorso, e la
  issue si cerca sempre attraverso il progetto).
- Lettura (`read`): `list_projects`, `list_issues` (50 per pagina, cursore), `get_issue`, `get_event`,
  `get_trace`, `get_performance_hotspots`, `search_logs` (24 ore al massimo, 100 righe, cursore, con i
  posti di ricerca e il timeout della UI). Scrittura (`read_write`): `update_issues`.
- Gli utenti di una riga di `list_issues` sono quelli delle ultime 24 ore (una query per pagina);
  `get_issue` li conta negli ultimi 30 giorni, come la pagina della issue.
- Prompt: `fix_issue(issue)` e `fix_n_plus_one(project)`.

### Scritture

- `update_issues`: fino a 20 issue dello stesso progetto, stato (`resolved`, `ignored`, `unresolved`)
  e/o assegnatario (`me`, `none`, email di un membro), nota facoltativa di al massimo 1.000 caratteri.
  Restituisce cosa è cambiato davvero.
- Passano dalle stesse azioni della UI (`actions.SetIssueStatus`, `actions.AssignIssues`): stessa
  cronologia, stessa outbox, quindi stesse mail e webhook, stesso limite per utente. La cronologia
  registra l'utente, "via API key <nome>" e la nota in `issue_history.data`, mostrati come testo.

## Worker

Un solo tipo di processo in background: `queue:work` (in sviluppo lo avvia `laravel dev`). Esegue i job
del framework (mail in coda, `jobs.DeleteProject`, `monitors.delete_check_ins`) e i **tick**. I tick hanno
`When: host.IsWorker()`, quindi girano solo nei worker e mai in `web`: non serve uno scheduler separato.

- Più worker possono girare insieme: ogni tick lavora solo su righe prese con `FOR UPDATE SKIP LOCKED`.
- Il tempo dei tick viene da `date.Now(ctx)` passato alle query come parametro, mai `now()` nell'SQL: i
  test controllano le transizioni con un orologio finto.
- Tick (l'intervallo conta dalla fine del tick precedente, con jitter):

  | Tick | Ogni | Fa |
  |---|---|---|
  | `alerts.outbox` | 10 s | outbox delle issue (comprese le attività degli utenti) e dei monitor → consegne ai canali e mail personali, al massimo 1.000 righe per tick |
  | `alerts.deliver` | 10 s | invia le consegne dovute, al massimo 25 per tick e 60 s in tutto |
  | `alerts.prune` | 1 h | cancella le consegne più vecchie di 30 giorni |
  | `monitors.evaluate` | 30 s | stati dei monitor e outbox `monitor_activity` |
  | `span_groups.prune` | 1 h | una volta alla settimana, i gruppi di span non più usati |
  | `worker.heartbeat` | 30 s | heartbeat per l'healthcheck del worker |

**Stati dei monitor**, calcolati solo da `monitors.evaluate`. Prende con `FOR UPDATE SKIP LOCKED` i
monitor che possono cambiare stato: mai valutati, con un check-in successivo all'ultima valutazione, con la
scadenza (`next_expected_at + checkin_margin`) passata, o con un `in_progress` in corso. Per ognuno:
- `next_expected_at` = prossima esecuzione dopo l'ultimo check-in (o dopo la creazione), calcolata con
  `robfig/cron/v3` nel `timezone` del monitor (il parser di `go.laravel.com/schedule` non è esportato e
  lavora solo in UTC), o aggiungendo l'intervallo;
- `last_status = in_progress`: `timeout` se è più vecchio di `max_runtime`, altrimenti lo stato non cambia;
- altrimenti `missed` se l'ora attuale ha passato `next_expected_at + checkin_margin`;
- altrimenti `failed` se l'ultimo check-in è `error`, `ok` se è `ok`.
Lo stato iniziale è `unknown`. Un monitor senza configurazione (o con un'espressione che `robfig/cron`
rifiuta) non ha `next_expected_at` e non può essere `missed`. Nella stessa transazione, solo quando lo
stato cambia, una riga in `monitor_activity`: verso `missed` → `monitor_missed`; verso `failed` o
`timeout` → `monitor_failed`; da `missed`, `failed` o `timeout` verso `ok` → `monitor_recovered`. Un
monitor che resta `missed` non scrive altro, quindi un run mancato dà un solo alert; uno `muted` cambia
stato ma non scrive l'outbox.

**Pulizia di `span_groups`.** Una volta alla settimana (un tick orario che guarda l'ultima pulizia nella
cache, perché un tick settimanale ripartirebbe a ogni riavvio) si cancellano i gruppi creati da più di un
giorno che non compaiono in `span_stats_1h` (real-time, quindi copre anche gli aggregati al minuto e gli
span grezzi oltre il watermark). La ricerca (7,8 s su 3 milioni di righe orarie) non prende lock, e si
cancella a lotti di 1.000 in transazioni brevi, perché ingest può inserire un gruppo che si sta
cancellando e non deve aspettare.

### Alert

- **Canali dell'organizzazione** (`alert_channels`, configurazione in `crypt.Encrypted`):
  - `email`: destinatari per **ruolo** (owner, admin, member), mai indirizzi liberi, risolti al momento
    dell'invio ed esclusi i membri che hanno silenziato l'organizzazione (`organization_user.alerts_muted`).
    Un messaggio per destinatario.
  - `webhook` in formato `generic`, `slack` o `discord`. Il `generic` è JSON firmato:
    `X-Ronda-Signature: t=<unix>,v1=<hex hmac-sha256 di "t.body">`, con un segreto per canale mostrato una
    volta e rigenerabile. In UI l'URL è mascherato (schema e host); né URL completo né segreto arrivano
    nelle props dopo la creazione.
- **Regole, per progetto** (`alert_rules` + `alert_rule_channel`): trigger (`new`, `regressed`,
  `monitor_missed`, `monitor_failed`, `monitor_recovered`, da una whitelist), environment (vuoto = tutti;
  per i monitor, il loro environment), canali dell'organizzazione del progetto, abilitata o no.
- **Webhook di progetto:** un canale con `alert_channels.project_id` appartiene a quel progetto (null =
  organizzazione). Si configura da *Impostazioni progetto → Notifications*: formato (Discord di default,
  poi Slack e `generic`), URL, eventi. **"New issue" è sempre attivo** e il server lo rimette anche in una
  richiesta costruita a mano; facoltativi la regressione, l'assegnazione (`assigned`) e il cambio di stato
  (`status_changed`: risolta, ignorata, riaperta). Sotto c'è una regola legata al canale
  (`alert_rules.channel_id`), creata, cambiata e cancellata con lui, che la scheda Alerts non mostra.
  Admin e owner li gestiscono, i member li vedono con le ultime consegne (stato ed errore, che è una
  classe). Un canale di progetto non compare tra quelli dell'organizzazione e nessuna regola di un altro
  progetto può usarlo (validazione sul server, e il join dell'outbox lo esclude). Consegna, retry,
  protezione SSRF, cifratura dell'URL, segreto del `generic` mostrato una volta e neutralizzazione dei
  testi sono quelli dei canali di organizzazione. I canali e le regole di organizzazione restano come
  sono: i trigger `assigned` e `status_changed` esistono solo per i webhook di progetto.
- **Default:** creando un'organizzazione nasce il canale "Owners and admins" (email, owner+admin);
  creando un progetto nasce la regola "New issues and regressions" con tutti i trigger verso il primo
  canale email dell'organizzazione, se esiste.
- **Consegna senza la coda del framework:** `alert_deliveries` è insieme coda e registro.
  - `alerts.outbox`, in una transazione: prende le righe di `issue_activity` e `monitor_activity` con
    `FOR UPDATE SKIP LOCKED`, applica le regole, crea le consegne `pending` e cancella le righe prese.
  - `alerts.deliver`: prende una consegna `pending` dovuta alla volta con `FOR UPDATE SKIP LOCKED` e la
    invia tenendo il lock, così nessun altro worker la invia due volte.
  - Retry con backoff 1 min, 5 min, 15 min, 1 h, 6 h; dopo il sesto tentativo `failed`. Un errore
    permanente va subito in `failed`: risposta 4xx tranne 408 e 429, URL non valido o verso un indirizzo
    vietato, canale cancellato, nessun destinatario.
  - `last_error` è troncato a 500 caratteri e non contiene mai l'URL del webhook (gli errori di
    `net/http` lo includono: si sostituisce con schema e host, `actions.MaskURL`).
  - Una consegna email a più destinatari che fallisce a metà riparte da capo al retry: chi l'aveva già
    ricevuta la riceve due volte. È accettato in cambio della semplicità.
- **Raggruppamento:** le attività prese nello stesso tick per lo stesso canale e progetto diventano
  **una** consegna, separate tra issue (nuove e regressioni), attività degli utenti e monitor. Fino a 3
  issue il messaggio le elenca; oltre è un riepilogo con le prime 10. Un'azione di gruppo scrive
  un'attività per issue, ma diventa un solo messaggio per canale e per destinatario.
- **Messaggi delle attività degli utenti:** "<attore> assigned <issue> to <assegnatario>", "<attore>
  resolved / ignored / reopened <issue>", con il link alla issue. Nomi degli utenti e titoli passano dalla
  stessa neutralizzazione dei titoli dell'SDK.
- **Mail personali:** non passano da un canale, sono notifiche a un utente: `alert_deliveries.user_id` al
  posto di `channel_id` (al massimo uno dei due: il canale si azzera anche quando lo si cancella), così
  coda, retry e registro restano gli stessi.
  - Assegnazione → all'assegnatario, tranne quando si è assegnato da solo.
  - Cambio di stato → all'assegnatario e ad `assigned_by`, **escluso chi ha fatto l'azione**, senza
    doppioni.
  - Solo a membri attuali dell'organizzazione, con la preferenza attiva e l'organizzazione non
    silenziata: controllato quando l'outbox crea la consegna e di nuovo all'invio (chi nel frattempo è
    uscito o ha spento la preferenza non la riceve: la consegna fallisce senza retry).
  - Preferenze personali per tipo (`assigned`, `status_changed`), attive di default, in
    *Impostazioni personali → Notifications* con il silenziamento per organizzazione.
  - Le attività dello stesso tick per lo stesso destinatario e progetto diventano una mail; oltre 3 issue,
    un riepilogo.
- **Notifica di prova:** "Send test notification" crea una consegna marcata `test` e la invia subito,
  per i canali dell'organizzazione e per i webhook di progetto.
- **Contenuto:** organizzazione, progetto, environment, titolo, culprit (o monitor, stato, ultimo
  check-in e prossima esecuzione attesa), numero di eventi, link su `APP_URL`. Titolo, culprit e slug
  vengono dall'SDK, cioè da input ostile:
  - nelle mail li escapa `html/template`, e non entrano mai negli header (l'oggetto contiene solo il nome
    del progetto e i conteggi);
  - in Slack: `&`, `<`, `>` escapati, `"mrkdwn": false`, uno spazio di larghezza zero dopo ogni `@`;
  - in Discord: un embed (organizzazione e progetto, titolo che apre il progetto, colore per tipo, un
    blocco per issue, monitor o cambio con il link "View"); il testo dell'SDK solo nella descrizione, con
    il markdown escapato con `\` e su una riga, `allowed_mentions: {"parse": []}`, `content` vuoto (nessun
    link fuori dall'embed, quindi nessuna anteprima);
  - nel `generic`: solo dentro stringhe JSON.
- **Protezione SSRF dei webhook** (`support/webhook`, l'unico client HTTP verso URL scelti dagli utenti):
  il dialer controlla l'IP **risolto**, al momento della connessione (contro il DNS rebinding), e
  rifiuta loopback, reti private, link-local (metadata cloud compresi), `100.64.0.0/10` (Tailscale), ULA,
  `0.0.0.0/8`, multicast, broadcast e indirizzi non specificati, anche se scritti come IPv4 in IPv6,
  IPv4-compatibili (`::/96`) e site-local (`fec0::/10`), e ogni indirizzo con una zona IPv6
  (`[::1%25x]`: `netip.Prefix.Contains` è falso per tutti). Solo `https`, nessun proxy da variabili d'ambiente, nessun redirect (un 3xx è un errore), timeout totale
  5 s, risposta letta fino a 64 KB. Eccezioni: `RONDA_WEBHOOK_ALLOW_PRIVATE` e
  `RONDA_WEBHOOK_ALLOW_HTTP`, false di default. La validazione alla creazione del canale è un aiuto per
  l'utente, non sostituisce il controllo del dialer.

### Mail

- **SMTP:** mailer `smtp`, transport nostro sopra `github.com/wneessen/go-mail` (il mailer di Laravel Go
  offre solo Resend, SES e `log`). Configurazione: `MAIL_HOST`, `MAIL_PORT`, `MAIL_USERNAME`,
  `MAIL_PASSWORD`, `MAIL_ENCRYPTION=starttls|tls|none`. `none` è permesso solo verso
  `localhost`/`127.0.0.1`/`::1`, salvo `MAIL_ALLOW_PLAINTEXT=true`: altrimenti l'avvio fallisce.
- Con `APP_ENV=production` e mailer `log`, l'avvio scrive un avviso: i link di reset e d'invito
  finirebbero nei log.
- Le mail personali (assegnazione, cambio di stato) hanno nell'oggetto solo il progetto e cosa è
  cambiato, mai il titolo dell'SDK; nel testo progetto, issue, attore, cambiamento e link alla issue.
- Le mail (reset, invito, verifica e notifica del cambio email, alert, notifiche personali) hanno un layout comune
  (`mails.base` sopra `mail::layout`) e testi in inglese; il testo semplice lo genera il framework dalla
  stessa vista.

## Sicurezza

L'ingestion è un endpoint pubblico e la chiave DSN non è un segreto: finisce nei bundle JavaScript e
nelle app mobile. Il sistema deve quindi reggere dati ostili per costruzione, non fidarsi della chiave.
Ogni fase si è chiusa con una review di sicurezza del codice; prima del primo deploy una review
indipendente, area per area ([`security-review.md`](security-review.md)). Gli esiti sono incorporati qui
sotto.

### Ingestion

- Limiti per envelope: 1 MB compresso, 10 MB dopo la decompressione (letti con un lettore limitato,
  contro le gzip bomb), 1 MB per singolo item, 100 item; tutti configurabili. Un envelope con più righe
  dell'intero buffer è `413`.
- JSON con profondità massima, stringhe troncate, al massimo 100 frame per stack trace, 1.000 span per
  transaction, 1.000 log per item, 100 gruppi di sessioni per item. Parser coperti da fuzzing
  (`FuzzParse`, `FuzzParseEvent`, `FuzzParseTransaction`, `FuzzParseCheckIn`, `FuzzParseLogs`,
  `FuzzParseSession`, normalizzatori SQL e URL).
- Rate limit per progetto e per categoria e per IP sulle richieste dei browser, con un tetto di memoria
  che non si aggira con un'ondata di chiavi (vedi [Rate limit](#rate-limit)); origini CORS consentite per
  i progetti browser.
- Richieste in decodifica contemporanee limitate (default 32): ogni richiesta può tenere in memoria fino
  a 10 MB di body e gli eventi decodificati. Buffer di scrittura limitato in righe e byte.
- Check-in: slug fino a 128 caratteri senza caratteri di controllo, crontab fino a 100 caratteri di soli
  caratteri cron, fuso che `time.LoadLocation` conosce (mai `Local`; nomi con `..` rifiutati da Go),
  margini e durate entro limiti; al massimo 1.000 monitor per progetto. I check-in non hanno un limite al
  minuto: una chiave in mani sbagliate può riempire `check_ins` del proprio progetto fino alla retention,
  non crea monitor oltre il tetto. Lo stato dei monitor non è scrivibile da `ronda_ingest`
  (`TestIntegrationIngestCannotWriteMonitorState`).
- **Sessioni:** il `did` non esce dal parser in chiaro: ingest lo sostituisce con sha256(project_id ‖
  did) prima di costruire la riga e lo azzera.
- **`sent_at` ostile.** La correzione dell'orologio usa un dato dell'SDK: si applica solo tra 55 minuti e
  30 giorni di differenza, e sempre **prima** delle regole sulle righe vecchie e future, che restano
  l'ultima parola. Un `sent_at` inventato può spostare le righe del proprio envelope dentro le ultime 24
  ore, come già i loro timestamp, ma non metterle in un chunk compresso né nel futuro.
- **Nessuna riga in un chunk compresso.** In un chunk compresso ogni inserimento controlla l'indice unico
  decomprimendo i batch con cui potrebbe confliggere: con timestamp sparsi sul giorno, come li manderebbe
  un attaccante, ogni riga decomprime un batch di 1.000. Con la chiave DSN di un progetto (pubblica in un
  bundle browser) si saturerebbe il writer condiviso e si farebbero rispondere `503` a tutti i progetti.
  Per questo eventi e sessioni più vecchi di 24 ore si salvano alla ricezione e le altre righe si
  scartano (vedi [Orologio e timestamp](#orologio-e-timestamp)).
  `TestIntegrationLateEventsKeepTheThroughput` manda eventi, transaction e log di due giorni prima, uno
  per batch compresso, e li vuole veloci almeno la metà di quelli recenti (misurati: ~32.000/s contro
  ~34.000; senza la regola ~14.000 contro ~40.000).
- `ronda_ingest` ha solo i permessi che usa, colonna per colonna (vedi
  [Infrastruttura](#infrastruttura)).

### Dashboard

- Pubblica su internet, dietro il proxy di Coolify, senza VPN: sessioni con CSRF, cookie `Secure` e
  `HttpOnly` cifrati, `SESSION_SAME_SITE=lax`, header CSP e HSTS, `TrustHosts` sull'host di `APP_URL`.
  Login falliti: 5 al minuto per email e indirizzo, 30 al minuto per indirizzo (per /64 in IPv6: ognuno
  costa un bcrypt), 20 l'ora per email; il browser che ha già fatto login con l'email (cookie
  `ronda_device`, cifrato, 400 giorni) salta il limite per email, così chi conosce l'email non chiude
  fuori il proprietario. Sfida 2FA: 20 codici sbagliati l'ora per utente. Reset della password: 5 al
  minuto per indirizzo, 3 l'ora per email. Registrazione solo per il primo utente, con il token di setup;
  poi solo inviti. 2FA TOTP facoltativa per ogni account.
- Messaggi, stack trace, SQL, body e attributi dei log, slug e frasi dello schedule mostrati sempre come
  testo: niente `v-html`, nessun evidenziatore di sintassi.
- Le policy rispondono `404` (`auth.DenyAsNotFound`) a chi non è membro dell'organizzazione e `403` a un
  membro senza il ruolo richiesto. I figli si cercano sempre attraverso il padre (progetto attraverso
  l'organizzazione, chiave, issue, monitor attraverso il progetto), mai per id globale. La matrice degli
  accessi (`tests/feature/access_matrix_test.go`) prova ogni route per ospite, estraneo, member, admin e
  owner; `TestChildrenAreFoundThroughTheirParent` prova i figli di un'organizzazione attraverso un'altra.
- L'area `/admin` sta dietro `middleware.InstanceAdmin` su tutto il gruppo: `404` a chiunque non sia
  l'admin dell'istanza, anche per URL diretti, PUT e la stima della retention.
- Le azioni sensibili richiedono la password confermata sul server, non solo in UI (vedi
  [Account e accesso](#account-e-accesso)).
- Header su ogni risposta: CSP con nonce per richiesta (`script-src 'nonce-…' 'strict-dynamic'`,
  `img-src 'self' data:` per il QR, `object-src 'none'`, `base-uri 'none'`, `frame-ancestors 'none'`,
  `form-action 'self'`), `Referrer-Policy: same-origin`, `Permissions-Policy` che nega camera, microfono,
  geolocalizzazione, pagamenti e simili, HSTS solo sulle richieste HTTPS, `Cache-Control: no-store` sulle
  pagine (dopo un logout la cronologia non ne mostra una dalla cache). `style-src` ammette
  `'unsafe-inline'` per gli stili in linea di Vue e della barra di Inertia; gli script restano solo con
  il nonce. History di Inertia cifrata e cancellata al logout.
- Nessun redirect verso URL presi dall'input; `web.Back` usa il Referer solo dallo stesso host
  (`middleware.SameOriginReferer`). Nessun segreto (hash dei codici, token, password, URL dei webhook)
  nelle props di Inertia, con eccezioni volute e una tantum: il segreto TOTP durante l'attivazione, i
  codici di recupero, il link di un invito appena creato e il segreto di un canale appena creato o
  rigenerato, mostrati una volta a chi li ha chiesti.
- **Query:** solo parametri legati; nell'SQL entrano solo costanti del package (aggregato scelto da
  `Range`, frammenti delle misure, ordinamenti da whitelist, livelli dell'istogramma, il valore del
  `statement_timeout`). I valori della richiesta (environment, route, `group_hash` letto come intero,
  `trace_id` come uuid, classe e coda di un job, livelli, cursori RFC 3339 + uuid) entrano solo come
  parametri, validati prima. Il testo delle ricerche passa da `escapeLike`, il filtro su un attributo è un
  documento JSON costruito con `json.Marshal`. Le ricerche nei log (per testo o per attributo, con un
  posto tra quelli limitati) e la vista utenti girano `READ ONLY` con un timeout.
  Nei nomi di tabella dell'area admin e di `jobs.DeleteProject` entrano solo nomi letti dal catalogo di
  TimescaleDB.
- Un gruppo, una trace, un monitor, un job, i log o una issue di un altro progetto rispondono `404` o
  "nessun dato", come uno inesistente (`TestAnotherProjectsMonitorsJobsAndLogs`,
  `TestMergeIssuesStaysInTheProject`); una trace che tocca un'altra organizzazione non ne mostra niente,
  nemmeno nei conteggi.
- L'unione delle issue prende le issue con `project_id` e `FOR UPDATE`; ogni scrittura su alias e issue
  filtra per progetto, e le join tra eventi e issue passano dagli alias sempre con `project_id`.

### Dati personali

- Scrubbing lato server delle chiavi sensibili (`password`, `token`, `authorization`, `cookie`, `secret`
  e simili) negli eventi, nelle transaction e negli attributi dei log, prima della scrittura.
- Nessuna descrizione grezza negli span: l'SQL normalizzato non contiene valori; URL e chiavi di cache
  perdono email, token e credenziali.
- Il `did` delle sessioni solo come hash con il progetto.
- La retention è di istanza; non c'è una cancellazione dei dati di un singolo utente su richiesta.
  L'ultimo evento di ogni issue (`issue_last_events`) resta oltre la retention, con l'utente che
  conteneva: finché resta la issue.
- Configurazione degli SDK da documentare per ogni app: in sentry-laravel `send_default_pii` (che
  manda l'utente: serve alla vista Users) e i binding SQL disattivati di default; in sentry-javascript 11
  `dataCollection`, che ha sostituito `sendDefaultPii` e di default raccoglie tutto, va ristretto in modo
  esplicito (utente, cookie, header, body, query string).

### Infrastruttura

- Ruoli del database:
  - `postgres` (superuser) solo per `deploy/db-setup.sql`, una volta: crea le estensioni e l'owner;
  - `ronda`, owner del database, con `LOGIN` e `CREATEROLE` ma non superuser: lo usano `web` e `worker`,
    e le migrazioni creano con lui `ronda_ingest`;
  - `ronda_ingest`, che una migrazione crea `NOLOGIN` se non esiste; password e `LOGIN` si impostano a
    mano al deploy.
  Un utente separato per `web` non si fa: la regola "`web` non scrive sulla telemetria" resta una regola
  del codice, verificata in review.
- `ronda_ingest` ha solo i permessi elencati, con il motivo, in `apps/ingest/README.md`: `SELECT` sulle
  colonne di progetti, chiavi, alias delle issue, monitor e `instance_settings.events_days` che legge;
  `INSERT` sulle hypertable; `INSERT` e `UPDATE` solo sulle colonne di `issues`, `issue_environments`,
  `monitors` e `span_groups` che i suoi upsert toccano; `INSERT` sull'outbox `issue_activity`; quanto serve alle tabelle
  di staging temporanee. Nessun permesso su `issue_history` né sullo stato dei monitor.
  `TestIntegrationIngestGrants` confronta i permessi reali con quella tabella, e ingest all'avvio
  verifica di vedere ogni colonna che usa.
- Postgres mai esposto su internet; segreti solo nelle variabili d'ambiente di Coolify.
- Immagine distroless con utente non root, senza shell; `govulncheck`, `npm audit` e Trivy a ogni
  chiusura di fase (ultimo esito: puliti sui binari, quattro avvisi Debian di gravità sconosciuta,
  `ca-certificates` e `tzdata`, sull'immagine di base).
- `web` e `ingest` sono raggiungibili solo attraverso il proxy di Coolify, in HTTPS; nessuna porta
  pubblicata sull'host, nessuna VPN; il worker non ha porte.

## Deploy su Coolify

La guida passo per passo è [`docs/deploy.md`](deploy.md); qui le decisioni.

### Immagine

- Un solo `deploy/Dockerfile` multi-stage, con contesto la radice del repository (il workspace `go.work`
  unisce i tre moduli):
  - stadio Node: `npm ci` e `npm run build` di `apps/web`;
  - stadio Go: `CGO_ENABLED=0`, `-trimpath`, versione iniettata con `-ldflags -X`;
  - immagine finale `gcr.io/distroless/static-debian12:nonroot`, fissata per digest.
- Contiene `ronda-web` (web e worker), `ronda-ingest` e `public/build` di `apps/web`. Mai `public/hot`,
  `.env`, `node_modules`, `fixtures`, `tools`: lo garantiscono `.dockerignore` e la copia esplicita dei
  soli file prodotti dagli stadi di build.
- Nessuna shell nell'immagine. Healthcheck e avvio sono sottocomandi dei binari.
- La versione (tag o sha del commit) è nei binari, nel footer della dashboard, in `/healthz` e nella
  prima riga di log di ogni processo.

### Processi

- `ronda-web ronda:web` e `ronda-web ronda:worker`: prima `migrate --force`, poi il server o
  `queue:work`. La documentazione di Laravel Go non prevede di eseguire un comando dal codice di un
  altro: i due comandi lanciano lo stesso binario come processo figlio con `migrate --force`, ne attendono
  l'esito, e poi si **sostituiscono** con `serve` o `queue:work` (`syscall.Exec`), così il processo del
  container riceve direttamente `SIGTERM` e lo shutdown graduale resta quello del framework. Avviati
  insieme, `web` e `worker` migrano entrambi: il lock del framework durante `migrate` fa girare ogni
  migrazione una volta sola.
- Healthcheck senza `curl`:
  - `ronda-ingest healthcheck` interroga `/healthz` di ingest in locale. `/healthz` è `503` mentre ingest
    parte e mentre il database non risponde (quando ingest rifiuta comunque ogni evento); Docker segna il
    container `unhealthy` senza riavviarlo, quindi il buffer non si perde;
  - `ronda-web ronda:healthcheck --web` verifica il database e `GET /healthz` in locale, con l'header
    `Host` di `APP_URL` (in produzione il framework risponde solo a quell'host);
  - `ronda-web ronda:healthcheck --worker` verifica il database e l'heartbeat del tick `worker.heartbeat`
    nella cache `database`: fallisce se è più vecchio di 2 minuti.
- `web` ha `/healthz` (route `Bare`: niente sessioni né CSRF) che controlla il database e risponde con la
  versione, accanto a `/up` del framework.
- Log in JSON su stdout in produzione: `LOG_CHANNEL=stdout`, `LOG_FORMAT=json` per web e worker,
  `RONDA_LOG_FORMAT=json` per ingest.

### Database

Risorsa database di Coolify con l'immagine `timescale/timescaledb-ha` fissata per tag e digest.

- `PGDATA` in una sottocartella del volume che Coolify monta (`/var/lib/postgresql/data/pgdata`): il
  percorso predefinito dell'immagine (`/home/postgres/pgdata/data`) non è quello del volume, e i dati
  finirebbero nel layer del container, persi alla prima ricreazione (provato in locale).
- Il container del database parte come `root` (opzione Docker `--user root` della risorsa): l'immagine
  gira come `postgres` (uid 1000), ma `/var/lib/postgresql/data` non esiste nell'immagine, quindi il
  volume appena creato appartiene a `root` e Postgres non parte. Da `root` l'entrypoint crea `PGDATA` per
  `postgres` e avvia il server come `postgres`.
- `deploy/db-setup.sql`, eseguito una volta dal superuser, crea le estensioni `timescaledb` e
  `timescaledb_toolkit` e l'owner `ronda`.
- La password di `ronda_ingest` si imposta a mano dopo la prima migrazione.
- Stima delle risorse: servizi Go nell'ordine delle decine di MB ciascuno; Postgres configurato per
  512 MB–1 GB.

### Rete

- `ingest`: dominio pubblico in HTTPS tramite il proxy di Coolify (`SERVICE_FQDN_INGEST_8090`).
- `web`: dominio pubblico in HTTPS tramite il proxy di Coolify (`SERVICE_FQDN_WEB_8080`), nessuna porta
  sull'host. `APP_URL` è quel dominio: la dashboard su `/`, il server MCP su `/mcp`.
- `worker`: nessuna porta.
- La risorsa Compose usa "Connect To Predefined Network" per raggiungere la risorsa database; il database
  non pubblica porte.
- Proxy fidati: `RONDA_TRUSTED_PROXIES` nei binari, valorizzata nella Compose da due variabili
  obbligatorie, una per servizio, ognuna con il solo suo proxy: `RONDA_INGEST_TRUSTED_PROXIES` (la rete
  del proxy di Coolify) e `RONDA_WEB_TRUSTED_PROXIES` (la stessa rete). Vuote, ogni browser
  condividerebbe un solo limite per IP in ingest, e ogni utente un solo limite di login e di tentativi
  falliti su `/mcp` in `web`.

### Rilascio, migrazioni e backup

- GitHub Actions (`.github/workflows/ci.yml`) esegue i test, costruisce e pubblica l'immagine in
  `ghcr.io/<owner>/ronda` con tag = sha del commit (più `latest` su `main`), poi, su richiesta manuale, chiama il webhook di deploy di Coolify.
  Coolify non compila: scarica l'immagine `RONDA_IMAGE`.
- **Migrazioni.** Prima del primo deploy la catena è stata riscritta una volta (4C): una migrazione per
  dominio nell'ordine di dipendenza (framework, account e organizzazioni, progetti e chiavi, issue, alert,
  telemetria degli errori, trace, aggregati delle trace, monitor, log, sessioni, `GRANT` di
  `ronda_ingest`), ogni oggetto creato una volta nella sua forma finale, con lo schema identico a quello
  della catena precedente (`docs/notes/migrations-4c.md`, `tools/schema-snapshot.sh`). **Da lì le
  migrazioni sono solo additive**: tabelle e colonne nuove, mai tolte o rinominate insieme al codice che
  smette di usarle. Così il rollback all'immagine precedente funziona, perché il codice vecchio non tocca
  ciò che le migrazioni nuove hanno aggiunto. Una colonna da togliere si toglie in una release successiva
  a quella che smette di usarla. Le migrazioni degli aggregati girano senza transazione, con istruzioni
  idempotenti, e aggiungono le policy dopo gli `ALTER` (`withoutJobs`).
- Backup: quelli programmati della risorsa database di Coolify verso S3. Il ripristino usa
  `timescaledb_pre_restore()` e `timescaledb_post_restore()`; `deploy/restore-test.sh` lo prova in locale.

## Limiti noti

- **Retry di un evento oltre 24 ore.** Un evento salvato alla ricezione (più vecchio di 24 ore, senza
  timestamp o nel futuro) ha un `ts` nuovo a ogni retry; ingest ne cerca le copie solo nelle ultime 24
  ore, per non leggere chunk compressi. Un retry arrivato più di 24 ore dopo la prima copia si salva di
  nuovo e conta due volte nella issue. Gli SDK ritentano in secondi o minuti; un'app mobile che svuota la
  sua cache dopo più di un giorno è l'unico caso, e un doppio conteggio vale meno di un ingest lento.
- **Vista utenti sulle righe grezze.** Gli aggregati non hanno l'utente: la vista utenti e il filtro per
  utente leggono le `transactions` del periodo. Va bene fino a qualche milione di richieste al giorno per
  progetto; oltre serve un aggregato con l'utente, che costa una dimensione ad alta cardinalità in ogni
  aggregato delle transaction.
- **Ricerca testuale nei log senza indice.** Un `ILIKE` legge circa un milione di righe al secondo: un
  termine raro su 24 ore arriva al timeout di 5 s e la pagina chiede di restringere. Un indice trigram su
  un body scritto a 45.000 righe al secondo costa più di quanto serva finché la ricerca è rara; il
  timeout, la sola lettura e il limite di ricerche concorrenti proteggono il resto. I limiti sono per
  processo `web`: con più repliche si moltiplicano.
- **Durata dei check-in al secondo.** sentry-laravel 4.31 non manda `duration`: la durata è la differenza
  tra i `sent_at` dei due check-in, al secondo.
- **N+1 solo sulle transaction statiche** (vedi [Due formati per le trace](#due-formati-per-le-trace)).
- **Corsa tra unione delle issue e ingest** (vedi [Unione delle issue](#unione-delle-issue)).
- **Una consegna email ripartita** dopo un errore a metà arriva due volte a chi l'aveva già ricevuta.
- **Percentili non pesati:** con `sample_rate` diversi nello stesso bucket sono i percentili del campione.
- **`/mcp` con l'owner del database.** Il server MCP gira in `web` e ha i suoi permessi sul database. Un
  ruolo dedicato con i soli `SELECT` e le scritture delle azioni sulle issue vorrebbe un processo
  separato; oggi lo limitano le chiavi, i permessi ricalcolati a ogni richiesta e i test di isolamento.
- **`/mcp` nel processo della dashboard.** Le chiamate MCP usano la CPU e le connessioni al database di
  `web`: una chiave che chiama in continuazione `get_performance_hotspots` (fino a 30 s ciascuna)
  rallenta la dashboard. Lo limitano i 120 chiamate al minuto per chiave e i 5 s per query; un processo
  separato tornerebbe se servisse isolarle.
- **Sessioni senza durata assoluta** (7 giorni senza richieste) e **2FA facoltativa**: un cookie rubato
  vale finché viene usato; chi ha la password ha 20 codici TOTP l'ora. La 2FA è consigliata a tutti
  nella guida; renderla obbligatoria, o avvisare via mail dei codici sbagliati, è un miglioramento futuro.
- **Limiti in memoria per processo:** il limite per IP sui tentativi falliti su `/mcp` e i posti delle
  ricerche nei log valgono per processo; con più repliche si moltiplicano.

## Fasi e gate

Le fasi 0–4 sono complete su `main`; Ronda non è ancora in produzione. Dopo il primo deploy si
verificano, in ordine, i gate delle fasi 1, 2 e 3 (dettagli in `docs/gates.md`):

1. **Fase 1 (errori, issue, alert, deploy):** due settimane in produzione sulle proprie app senza eventi
   persi.
2. **Fase 2 (performance e trace):** numeri coerenti con Nightwatch sulla stessa app, in parallelo
   (`docs/gate-fase-2.md`).
3. **Fase 3 (job, comandi, scheduler, log):** tutte le app dei clienti migrate.

Le fasi in sintesi: 0 fixture reali degli SDK; 1 errori, issue, account, organizzazioni, alert e deploy;
2 transaction e span, aggregati, viste di performance e trace; 3 job, comandi, scheduler e log; 4 debito
tecnico (4A), release health, unione delle issue e area admin (4B), preparazione al primo deploy (4C),
poi, prima del deploy, Laravel Go 0.3.0, inviti con scadenza e link rigenerabile, assegnazione con
notifiche, webhook di progetto e periodo personalizzato dai grafici (4D), server MCP con chiavi API
personali (4E), tutto pubblico senza VPN, con il server MCP su `/mcp` della dashboard (4F).

## Struttura del repository

```
apps/web/              app Laravel Go (module `app`): dashboard Inertia + Vue e worker, migrazioni
apps/ingest/           servizio Go puro di ingestion (module `ronda/ingest`); cmd/recorder, cmd/fixtures, cmd/replay solo sviluppo
pkg/telemetry/         envelope, eventi, normalizzazione SQL e URL, fingerprint (module `ronda/telemetry`)
fixtures/envelopes/    envelope reali catturati dagli SDK
tools/sandbox/         app sandbox (Laravel, Vue) e runner per catturare le fixture; solo sviluppo
deploy/                Dockerfile multi-stage, compose per Coolify e per la prova locale, db-setup.sql, restore-test.sh
docs/                  questo documento, guida di deploy, gate
```

I moduli sono uniti da un `go.work`. Le migrazioni, comprese quelle TimescaleDB in SQL, vivono solo in
`apps/web`.

## Regole per lo sviluppo

- Un `CLAUDE.md` alla radice riprende le decisioni di questo documento e le regole non negoziabili; per
  Laravel Go si legge la documentazione inclusa nel modulo alla versione fissata, non quella che si
  ricorda.
- **Fixture prima del codice:** parser e viste si testano sugli envelope veri inviati da sentry-laravel e
  sentry-javascript, salvati dal registratore (`cmd/recorder`) e rigenerati con la
  sandbox in `tools/sandbox/`; quelle lato server si catturano in un container Linux, come la produzione,
  senza percorsi né hostname della macchina di sviluppo. Nei test di ingest le fixture si spostano in
  blocco a "adesso" al caricamento (`retime`), così le regole di produzione su righe vecchie, retention e
  orologio restano attive in tutti i test.
- Normalizzazione SQL e fingerprint con test a tabella in `pkg/telemetry`, perché da loro dipendono tutte
  le viste aggregate.
- Ogni fase si chiude con una review di sicurezza del codice.
- Si lavora su `main`, con un commit per step (Conventional Commits).

## Licenza

Ronda è un progetto personale in un repository privato, **senza licenza**: nessuno ha diritti d'uso
oltre al proprietario. Se e quando verrà pubblicato, la licenza è da decidere; le opzioni valutate erano
FSL-1.1 con conversione ad Apache 2.0 (vieta la rivendita come servizio concorrente, non è open source
OSI per i primi due anni di ogni versione), AGPL-3.0 e MIT. La scelta andrà verificata anche con le
licenze delle dipendenze. Le dipendenze usate sono compatibili con l'uso privato; TimescaleDB è sotto
Timescale License, che permette il self-hosting.

## Rischi

Il rischio principale è il framework in beta; la mitigazione è tenerlo confinato in `web`, mentre il
percorso critico (ingestion) è Go puro.

| Rischio                                   | Effetto                                   | Mitigazione |
|-------------------------------------------|-------------------------------------------|-------------|
| Laravel Go 0.x cambia API                 | Refactor della dashboard a ogni aggiornamento | Versione fissata; framework solo in `apps/web` |
| Gli SDK Sentry cambiano campi o op degli span | Viste aggregate vuote o sbagliate     | Fixture per versione di SDK e test di contratto |
| Raggruppamento delle issue impreciso      | Issue duplicate                           | Fingerprint semplice e testato; unione manuale delle issue |
| Volumi oltre le capacità di Postgres      | Grafici lenti                             | Aggregati e compressione; adapter ClickHouse dietro `EventStore` |
| Codice generato da un agente              | Vulnerabilità non viste                   | Review di sicurezza a fine fase, review indipendente prima del deploy (`docs/security-review.md`); test IDOR e di limiti |

## Registro delle decisioni

| Decisione | Fase |
|---|---|
| Protocollo Sentry e SDK ufficiali, niente agent proprietario | 0 |
| Fixture reali degli SDK prima del codice, catturate in container Linux | 0 |
| Tre processi da un'immagine: ingest Go puro, web e worker in Laravel Go | 1A |
| Postgres + TimescaleDB come unico database, risorsa esterna di Coolify | 1A |
| Fingerprint sha256 delle parti, mai numeri di riga; stack minificati per messaggio | 1A |
| Scrittura a batch con `COPY` e staging, issue nella stessa transazione, outbox per gli alert | 1A |
| Buffer di dimensione fissa e `503`, mai una coda illimitata | 1A |
| Registrazione aperta solo al primo utente, admin unico; organizzazioni solo dall'admin | 1B-1 |
| `404` a chi non è membro, `403` a chi non ha il ruolo; figli attraverso il padre | 1B-1 |
| 2FA TOTP con la standard library; poi facoltativa per tutti | 1B-1 |
| `web` non scrive la telemetria; `EventView` come unica forma dell'evento nel frontend | 1B-2 |
| Tick nel worker con `SKIP LOCKED`, `alert_deliveries` come coda e registro | 1C-1 |
| SMTP con un transport sopra `go-mail`; SDK text mai negli header | 1C-1 |
| Webhook con controllo dell'IP risolto alla connessione, niente redirect | 1C-1 |
| Immagine distroless senza shell, healthcheck come sottocomandi, `syscall.Exec` dopo le migrazioni | 1C-2 |
| Dashboard e ingest pubblici dietro il proxy di Coolify, nessuna VPN (fino alla 4E la dashboard stava su Tailscale) | 1C-2, 4F |
| Span senza descrizione grezza: `span_groups` e `group_hash` | 2A |
| Aggregati continui al minuto, orari (e giornalieri) con `uddsketch`; schema `aggregates` | 2A, 2B |
| Conteggi pesati con `sample_rate`; percentili del campione | 2A |
| N+1 solo sulle transaction statiche, calcolato in ingest; soglia in lettura | 2B |
| Un solo helper `Range` sceglie gli aggregati | 2B |
| Tetto sui gruppi di span per progetto | 2B |
| Rate limit per progetto e per categoria; limite per IP solo sui browser | 2C |
| Metodo HTTP nella chiave delle route e degli span | 2C |
| Trace a livello di organizzazione, waterfall costruito nel backend | 2C |
| Stati dei monitor solo dal worker; ingest senza permessi sullo stato | 3A |
| Id dei log come `uuidv7` dal contenuto | 3A |
| Eventi oltre 24 ore salvati alla ricezione, le altre righe scartate (`too_old`): nessuna riga in un chunk compresso | 3B |
| Ricerca nei log `READ ONLY` con timeout, senza indice trigram, ricerche concorrenti limitate | 3B, 4A |
| Branch per fase riuniti in `main`; da lì un commit per step su `main` | 4A |
| Correzione dell'orologio con `sent_at`, come Relay | 4A |
| Refresh degli aggregati al minuto a 25 ore, a lotti | 4A |
| `client_outcomes.source` e pagina Usage | 4A |
| Rate limiter con eviction invece dell'azzeramento | 4A |
| Fixture spostate a "adesso" nei test, regole di produzione sempre attive | 4A |
| Soglia della correzione dell'orologio a 55 minuti | 4B |
| Release health dalle sessioni, `did` solo come hash con il progetto; sessioni in ritardo salvate | 4B |
| Unione delle issue con `issue_aliases`, risolti da ingest | 4B |
| Retention di istanza nell'area admin, niente retention per progetto | 4B |
| L'ultimo evento di ogni issue conservato oltre la retention (`issue_last_events`), invece di una retention per progetto | dopo il primo deploy |
| Progetto personale in un repo privato, senza licenza | 4C |
| Catena di migrazioni riscritta prima del primo deploy; poi solo additive | 4C |
| Inviti con scadenza scelta; "Resend email" e "Copy link" rigenerano il token | 4D |
| Attività degli utenti (assegnazione, stato) nell'outbox, nella transazione dell'azione | 4D |
| Webhook di progetto con una regola legata al canale; "new issue" sempre attivo | 4D |
| Mail personali come consegne a un utente, non come canale; preferenze per tipo | 4D |
| Periodo personalizzato `from`/`to`, scelto trascinando (`brush`), arrotondato come i preset; `Range` sceglie per durata ed età | 4D |
| Nessun supporto dedicato a React Native: via la sandbox Expo, resta l'etichetta | 4D |
| Server MCP come route `POST /mcp` di `web` senza sessione, sullo stesso dominio (nella 4E un quarto servizio con un dominio suo), SDK ufficiale stateless, senza OAuth | 4E, 4F |
| Chiavi API personali con scadenza obbligatoria; permessi = chiave ∩ utente attuale, a ogni richiesta | 4E |
| Contenuti degli SDK tra `<sdk-data>` neutralizzati; scritture MCP con le azioni della UI, "via API key" nella cronologia | 4E |
| Limitatore con eviction di ingest condiviso in `pkg/telemetry/ratelimit` | 4E |
| CI e immagine su GitHub (Actions, `ghcr.io`), deploy manuale con un workflow e i segreti nell'environment `production` (prima GitLab CI e il suo registry) | 4F |
