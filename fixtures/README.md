# Fixture di envelope

Gli envelope reali inviati dagli SDK Sentry sono la base dei test di parser, normalizzazione e viste
(vedi `docs/architecture.md`, "Fixture prima del codice"). Il **gate della fase 0** è superato quando
ci sono fixture per tutti gli item usati nelle fasi 1 e 2: `event`, `transaction` e `client_report` da
sentry-laravel; gli stessi più `span` v2 dall'SDK JavaScript. Lo verifica il test di contratto, che
controlla anche il formato di ogni item `span` v2 (`version: 2`, numero di `items` uguale a
`item_count`, `span_id`, `trace_id`, `start_timestamp`, `end_timestamp` su ogni span) e di ogni
`transaction` (`contexts.trace` con `span_id`, `op` e `status`; ogni span con `span_id`,
`parent_span_id`, `op`, `start_timestamp` e `timestamp`):

```sh
go test ./pkg/telemetry/envelope -run Phase0 -v    # si salta finché fixtures/envelopes/ è vuota
```

```
fixtures/_captured/<sdk>/<versione>/<scenario>/          catture grezze, ignorate da git
fixtures/envelopes/<sdk>/<versione>/<scenario>-<tipi>.envelope fixture revisionate, nel repo
```

## Regole

- Si cattura **solo dalle app sandbox** in `tools/sandbox/`, con dati finti: seed fisso, email
  `@example.com`, chiave DSN `public`, PII disattivati. Mai da un'app con dati reali.
- Le catture restano in `fixtures/_captured/` finché non passano `scan` e una revisione a mano.
- `promote` copia i byte così come sono. Se una cattura contiene dati da togliere, si corregge la
  sandbox e si rifà la cattura: non si ritoccano mai i file.

## Flusso automatico (Laravel e Vue)

Quando cambia la versione di un SDK, aggiorna la dipendenza nella sandbox e rifai questi passi.
Requisiti: Go, Docker (Docker Desktop o OrbStack), Node, `jq`. Le porte 8099 (registratore), 8001
(Laravel) e 4173 (Vue) devono essere libere.

```sh
tools/sandbox/capture-laravel.sh        # sentry-laravel: registratore sull'host, app nel container, esegue gli scenari
node tools/sandbox/capture-vue.mjs      # @sentry/vue: Chromium headless con Playwright su vite preview
go run ./apps/ingest/cmd/fixtures scan  # cerca dati personali in fixtures/_captured
go run ./apps/ingest/cmd/fixtures promote
```

`capture-vue.mjs` avvia anche la sandbox Laravel (porta 8001) per gli scenari `distributed` e
`distributed-stream`: la pagina chiama `/scenarios/distributed` con `sentry-trace` e `baggage`
(`tracePropagationTargets`), e la transaction Laravel entra nella trace del browser. Le sue catture
finiscono in `fixtures/_captured/sentry.php.laravel/`. Siccome `promote` sostituisce la cartella intera
di una versione, per aggiungere solo scenari nuovi si promuove in una cartella temporanea
(`promote -to <dir>`, lo scan gira lo stesso) e si copiano i soli file nuovi.

Con `SANDBOX_DSN=<dsn>` i runner mandano gli scenari a quel DSN (per esempio un ingest locale; per
Laravel l'host dev'essere raggiungibile dal container, come `host.docker.internal`) senza avviare il
registratore e senza verificare niente.

Ogni runner cancella le catture precedenti del proprio SDK, avvia il registratore, imposta lo scenario
con `POST /_ronda/scenario`, lo esegue e interroga `GET /_ronda/captures?scenario=<nome>` finché
arrivano gli item attesi (timeout `TIMEOUT=30` secondi). Alla fine stampa la tabella
scenario → item ricevuti → OK/MISSING ed esce con codice ≠ 0 se manca un item obbligatorio.
`client_report` è opzionale: se manca viene segnalato senza fallire.

- `scan` blocca su: chiave DSN diversa da `public`, email non `@example.com`, header `Cookie`,
  `Authorization`, `Set-Cookie` con un valore, IP non loopback o di documentazione (`10.0.2.2`
  dell'emulatore Android è consentito), token (JWT, `Bearer`, valori ad alta entropia in campi tipo
  `token`/`secret`/`password`), percorsi assoluti `/Users/…` e `/home/<utente>/…`, hostname `*.local`
  e il nome della macchina che esegue lo scan, in qualsiasi campo.
- `promote` copia in `fixtures/envelopes/` solo se lo scan non ha bloccanti. Per ogni scenario
  raggruppa gli envelope per insieme di tipi di item (per `span` e `log` conta anche il
  `content_type`) e di ogni gruppo tiene il più grande, a parità il primo arrivato:
  `<scenario>-<tipi>.envelope`, con i tipi in ordine alfabetico uniti da `+`
  (`sample-rate-client_report`, `error-component-span`, `cache-transaction`). Le transaction contano
  anche l'`op` di `contexts.trace`: se uno scenario ne ha con op diversi (la richiesta e il job che
  mette in coda), ne tiene una per op con l'op nel nome (`queue-job-transaction-http.server`,
  `queue-job-transaction-queue.process`); un job con più tentativi ne tiene uno per tentativo
  (`messaging.message.retry.count`: `queue-job-failed-transaction-queue.process-retry0`, `-retry1`), e
  gli item `check_in` uno per stato, sempre con lo stato nel nome (`scheduler-check_in-in_progress`,
  `scheduler-check_in-ok`, `scheduler-failed-check_in-error`). Con `--all` li tiene
  tutti, numerati in ordine di arrivo (`queue-job-1`, `queue-job-2`). Ogni `.envelope` ha accanto il
  suo `.meta.json`; lo scenario `unsorted` non viene mai promosso. Ogni cartella
  `<sdk>/<versione>` promossa viene sostituita per intero: ripromuovi sempre tutti gli scenari di
  quella versione.
- Dopo `promote`, rileggi a mano i file (vedi "Revisione") prima di committarli.

### Scenari Laravel (`tools/sandbox/laravel`, route `/scenarios/<nome>`)

| Scenario | Cosa fa | Item obbligatori |
|---|---|---|
| `unhandled-exception` | `throw` in una route | `event`, `transaction` |
| `capture-exception` | `\Sentry\captureException()` | `event`, `transaction` |
| `capture-message` | `\Sentry\captureMessage()` | `event`, `transaction` |
| `user-context` | `setUser` sullo scope (utente finto) + eccezione | `event`, `transaction` |
| `custom-fingerprint` | `setFingerprint` + eccezione | `event`, `transaction` |
| `queries` | 3 query Eloquent diverse (MySQL) | `transaction` |
| `queries-pgsql` | le stesse query e una con placeholder sulla connessione `pgsql` | `transaction` |
| `slow-query` | `select sleep(0.3)` su MySQL | `transaction` |
| `n-plus-one` | 12 autori, `posts` caricati in un ciclo (MySQL) | `transaction` |
| `http-client` | `Http::get` verso una route della stessa app | 2 × `transaction` |
| `http-client-ids` | 3 `Http::get` con id numerico, UUID ed esadecimale nel path e una query string | 4 × `transaction` |
| `cache` | miss, put, hit | `transaction` |
| `cache-keys` | chiavi con id numerico, UUID e data | `transaction` |
| `queue-job` | dispatch (driver `database`) + `queue:work --stop-when-empty` | 2 × `transaction` |
| `queue-job-failed` | job che fallisce, ritentato una volta e poi segnato come fallito | `event`, 3 × `transaction` |
| `queue-job-released` | job che fa `release(0)` al primo tentativo e riesce al secondo | 3 × `transaction` |
| `queue-job-timeout` | job con `$timeout = 1` che dorme 4 secondi, un solo tentativo | `transaction` (solo la richiesta: vedi sotto) |
| `console-command` | `artisan sandbox:digest`, che apre la sua transaction (`console.command`) | `transaction` |
| `scheduler` | `schedule:run` di un comando con `->sentryMonitor()`, ogni minuto in UTC | 2 × `check_in` (`in_progress`, `ok`) |
| `scheduler-failed` | `schedule:run` di un comando che esce con 1, ogni minuto in `Europe/Rome`, margine 2 e durata massima 10 minuti | 2 × `check_in` (`in_progress`, `error`) |
| `log` | `Log::info`/`warning` sul canale `sentry_logs` | `log`, `transaction` |
| `log-structured` | `Log::info`/`error` con placeholder e contesto (anche annidato e una chiave `password`), `\Sentry\logger()->info` con valori `sprintf` | `log`, `transaction` |
| `before-send-discard` | eccezione non gestita scartata da `before_send` | `client_report` (`before_send`, `error`), `transaction` |
| `ignored-transaction` | `GET /up`, che è in `ignore_transactions`: la transaction è scartata da un event processor | `client_report` (`event_processor`) |
| `sample-rate` | 20 richieste con `SENTRY_TRACES_SAMPLE_RATE=0.25` | `transaction` (+ `client_report` opzionale) |

Configurazione rilevante (letta dal `vendor/` della versione installata):

- `SENTRY_ENABLE_LOGS=true` e `LOG_STACK=single,sentry_logs` per gli item `log`.
- `send_client_reports` è disattivato di default in sentry-php 4.x e i report non vengono mai inviati
  da soli: la sandbox lo attiva e chiama `ClientReportAggregator::flush()` a fine richiesta.
  Anche così, sentry-laravel 4.31 non chiude le transaction non campionate, quindi lo scarto per
  `sample_rate` non produce client report: il `client_report` di Laravel viene da `before-send-discard`.
- `before_send` è il callable `[App\Sentry\BeforeSend::class, 'handle']` e non una closure, perché
  `config:cache` non serializza le closure. La documentazione installata di sentry-laravel non ne
  parla: sentry-php accetta qualsiasi `callable`.
- L'app gira in un container Linux (`tools/sandbox/compose.yml`, PHP CLI ufficiale, `hostname: sandbox`,
  codice in `/app`, `vendor/` in un volume): `abs_path`, `server_name` e `kernel_version` sono quelli
  del container, come in produzione. Il container raggiunge il registratore sull'host con
  `host.docker.internal`, che con Docker Desktop e OrbStack su macOS arriva al `127.0.0.1` dell'host.
- `artisan serve` gira con `--no-reload`: serve per `PHP_CLI_SERVER_WORKERS=4` e per far arrivare
  `SENTRY_TRACES_SAMPLE_RATE` al server.
- Il database principale è MySQL (`mysql:8.4.13`), come nelle app in produzione: l'SQL di SQLite non è
  rappresentativo. `queries-pgsql` usa un Postgres separato (`postgres:17.12-alpine`), non il database
  di sviluppo di Ronda. Eloquent scrive nell'SQL, senza binding, gli interi dell'eager loading
  (`in (1)`) e i `limit`.
- sentry-laravel 4.31 crea transaction solo per i comandi schedulati (`console.command.scheduled`); per
  un comando lanciato a mano registra solo breadcrumb e scope. `console-command` apre la transaction nel
  comando, come farebbe un'app che vuole tracciarli, e sentry-php la lascia senza `status`.
- Le descrizioni `http.client` di sentry-laravel hanno metodo e URL senza query string.
- **Job** (`queue.process`): una transaction per tentativo, con `messaging.message.id` (uguale in tutti i
  tentativi), `messaging.message.retry.count` (`attempts() - 1`), `messaging.destination.name` (la coda)
  e `messaging.message.receive.latency` in **secondi**, calcolata da `sentry_publish_time` del payload,
  che un `release()` o un retry non cambiano. Un tentativo che lancia è `internal_error`; un `release()`
  non lancia e il suo tentativo è `ok`. Con un timeout (il container ha `pcntl`, come i server di
  produzione) il worker si uccide: sentry-laravel non manda né la transaction del tentativo né un
  evento, e il job finisce in `failed_jobs` senza traccia in Sentry.
- **Scheduler:** `SANDBOX_SCHEDULE` sceglie il comando che `schedule:run` esegue (`heartbeat` o
  `failing`), così ogni scenario ha solo i suoi check-in. sentry-laravel manda `monitor_config` sia con
  `in_progress` sia con il check-in finale, e `duration: null` in entrambi. La transaction
  `console.command.scheduled` di un comando che esce con 1 è `ok`; il fallimento arriva come check-in
  `error` e come evento (`Scheduled command [...] failed with exit code [1]`). L'item `check_in` non ha
  timestamp: l'header dell'envelope ha `sent_at`, al secondo.
- **Log:** Monolog sostituisce i placeholder `{x}` prima di sentry-laravel, che non manda il template;
  il contesto diventa attributi appiattiti con il punto (`customer.plan`). Solo
  `\Sentry\logger()->info('… %d …', [$valore])` manda `sentry.message.template` e
  `sentry.message.parameter.N`.

### Scenari Vue (`tools/sandbox/vue`)

| Scenario | Cosa fa | Item obbligatori |
|---|---|---|
| `error-component` | apre `/broken`, che lancia nel `setup` | `event` |
| `error-handler` | clic su un bottone che lancia nell'handler | `event` |
| `pageload` | apre `/` con `traceLifecycle: 'static'` | `transaction` |
| `navigation` | da `/` a `/about` con `traceLifecycle: 'static'` | `transaction` |
| `pageload-stream` | apre `/` con il default dell'SDK (`stream`) | `span` |
| `navigation-stream` | da `/` a `/about` con il default (`stream`) | `span` |
| `fetch` | apre `/items`, che fa due `fetch` con id numerico e UUID nel path, `traceLifecycle: 'static'` | `transaction` |
| `fetch-stream` | lo stesso con il default (`stream`) | `span` |
| `sample-rate` | 20 caricamenti con `tracesSampleRate=0.25` | `transaction` (+ `client_report` opzionale) |
| `logs` | `Sentry.logger.info` con `Sentry.logger.fmt` (template) e `Sentry.logger.warn` con una chiave `password` | `log` |

In streaming gli span `http.client` si chiamano solo `GET <host>`: path e URL stanno negli attributi
`url.full` e `url.path`, e l'op in `sentry.op`. La query string non arriva perché la sandbox spegne
`dataCollection.urlQueryParams`.

In `@sentry/vue` 11 i log non hanno più un'opzione `enableLogs`: `Sentry.logger` li manda sempre, con
`severity_number` e l'attributo `sentry.timestamp.sequence`.

`@sentry/vue` 11 ha `traceLifecycle: 'stream'` come default: gli span arrivano come item `span`
(`application/vnd.sentry.items.span.v2+json`) e non come `transaction`. Per questo gli scenari di
tracing esistono in entrambe le varianti. In v11 `sendDefaultPii` non esiste più: la sandbox spegne
ogni categoria di `dataCollection`. I `client_report` partono quando la pagina diventa nascosta: il
runner chiama `Sentry.flush()` e poi naviga su `about:blank`.

## Flusso manuale: React Native (`tools/sandbox/react-native`)

La sandbox Expo (expo-router + `@sentry/react-native`) si lancia a mano sul simulatore:

```sh
go run ./apps/ingest/cmd/recorder                 # terminale 1, dalla radice
cd tools/sandbox/react-native && npm ci           # terminale 2
npx expo run:ios                                  # oppure: npx expo run:android
```

`expo run` fa una development build con i moduli nativi di Sentry (le sessioni arrivano dall'SDK
nativo). Con Expo Go funziona solo la parte JavaScript. L'upload delle source map è disattivato
(`disableAutoUpload` nel plugin di `app.json`).

Il DSN si ricava dalla piattaforma: `127.0.0.1` sul simulatore iOS, `10.0.2.2` sull'emulatore Android.
Per un dispositivo fisico avvia il registratore con `-addr 0.0.0.0:8099` e imposta
`EXPO_PUBLIC_RONDA_HOST=<IP della LAN>` prima di `expo run`.

Ogni bottone chiama `/_ronda/scenario` prima di agire, quindi le catture finiscono già nella cartella
dello scenario giusto:

| Bottone | Scenario | Item attesi |
|---|---|---|
| `throw` | `throw` | `event` (in debug compare la redbox; in release l'app si chiude e l'evento può arrivare al riavvio) |
| `captureException` | `capture-exception` | `event` |
| `navigation` | `navigation` | `transaction` della navigazione verso `/second` |
| `sample rate 0.25` | `sample-rate` | qualche `transaction` su 20 navigazioni, `client_report` (manda l'app in background per farli partire) |
| `session` | `session` | `session`: dopo il bottone manda l'app in background e riaprila |

Controlla cosa è arrivato con `curl 'http://127.0.0.1:8099/_ronda/captures?scenario=<nome>'`. Fai
almeno una cattura anche con una build di release (`npx expo run:ios --configuration Release`). Poi
`scan` e `promote` come sopra. Attenzione: `promote` prende tutti gli scenari presenti in
`fixtures/_captured/`, non solo quelli di React Native.

## Registratore

```sh
go run ./apps/ingest/cmd/recorder     # flag: -addr (default 127.0.0.1:8099), -dir, -max-body
```

DSN: `http://public@127.0.0.1:8099/1`. La chiave è accettata qualunque sia, ma finisce nell'header
dell'envelope (`dsn`), salvato byte per byte: usa sempre `public`. Endpoint di controllo:

- `POST /_ronda/scenario` con `{"name": "..."}` (solo `[a-z0-9-]`, max 64): scenario corrente,
  default `unsorted`.
- `GET /_ronda/captures?scenario=<nome>`: envelope ricevuti per lo scenario, con SDK, versione e tipi.

Per ogni envelope salva `<timestamp>-<seq>-<tipi>.envelope` (il body decompresso, identico a quanto
ricevuto) e `<timestamp>-<seq>-<tipi>.meta.json` (metodo, path, query, header con chiavi oscurate,
encoding, orario).

## Checklist di riferimento

Il flusso manuale per un SDK senza sandbox: punta il DSN al registratore, imposta
`traces_sample_rate`/`tracesSampleRate` a `1.0` e copri gli stessi scenari delle tabelle sopra:
eccezione non gestita, `captureException`, `captureMessage`, contesto utente, fingerprint custom, query
normali e N+1, HTTP in uscita, cache, job in coda, comando schedulato con `->sentryMonitor()`, log,
errori frontend, pageload e navigation, sessioni, e almeno una cattura con sample rate < 1 per i
`client_report`.

## Revisione prima di committare

`scan` trova i casi più comuni, ma rileggi comunque i file promossi:

- `dsn` e `trace.public_key` nell'header: `public`.
- `user`: id, email, username, `ip_address` finti.
- `request`: header, query string, body, URL.
- `server_name`, `contexts.device`/`os`, nomi host.
- Stack trace: `abs_path` e `filename` con percorsi locali come `/Users/<nome>/...` (bloccati dallo scan).
- Span `db.sql.query`: SQL senza valori (i binding sono disattivati di default).
- Breadcrumb e log: messaggi senza token o dati personali.

## Stato

Aggiorna questa tabella quando le fixture entrano nel repo.

| SDK | Versione | Scenari coperti | Note |
|---|---|---|---|
| sentry-laravel | 4.31.0 (sentry-php 4.39.0, PHP 8.6) | tutti i 21 della tabella | catturate nel container con MySQL e Postgres; manca il `client_report` per `sample_rate` (limite dell'SDK) |
| sentry-javascript (vue) | 11.23.0 | tutti i 9 della tabella | `span` v2 anche in `static`: span INP `ui.interaction.click` |
| sentry-react-native | — | — | sandbox pronta, non ancora catturata |
