# ingest

Servizio di ingestion di Ronda: riceve gli envelope degli SDK Sentry, scrive eventi, issue, transaction,
span e client report in Postgres. Go con la standard library, `pgx` e i decoder `brotli` e `zstd`. Le decisioni sono
in [`docs/architecture.md`](../../docs/architecture.md) ("Ingestion", "Elaborazione nell'ingestion").

```sh
# dalla radice del repository
RONDA_DATABASE_URL=postgres://ronda_ingest:<password>@127.0.0.1:5433/ronda go run ./apps/ingest/cmd/ingest

# test d'integrazione (ricreano il db ronda_ingest_test e si collegano con role=ronda_ingest)
RONDA_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5433/ronda go test ronda/ingest/...

# benchmark: transaction a ritmo costante (event_id, trace_id, span id e timestamp nuovi a ogni invio),
# lanciato dentro la rete Docker per non misurare il port forwarding; il progetto deve avere un
# transactions_per_minute alto e ingest un RONDA_IP_PER_MINUTE alto
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <chiave> -rate 800 -spans 30 -duration 120s
# log: envelope con un item di 100 log (body ~200 byte, 5 attributi); il progetto deve avere un
# logs_per_minute alto
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <chiave> -rate 450 -logs 100 -duration 60s
# dati per provare le viste: una fixture con i suoi span (-spans -1); le durate variano attorno ai 200 ms;
# più repliche insieme restano sotto RONDA_IP_PER_MINUTE (600 di default)
go run ./apps/ingest/cmd/replay -url http://127.0.0.1:18090 -project 2 -key <chiave> -rate 1 -spans -1 -duration 10m \
  -fixture fixtures/envelopes/sentry.php.laravel/4.31.0/cache-transaction.envelope
```

## Endpoint

| Endpoint | Uso |
|---|---|
| `POST /api/{project_id}/envelope/` | Envelope degli SDK moderni |
| `POST /api/{project_id}/store/` | Evento singolo dei vecchi SDK |
| `OPTIONS /api/{project_id}/{endpoint}/` | Preflight CORS: `403` se l'origine non è tra quelle del progetto |
| `GET /healthz` | `200` quando schema e chiavi sono caricati, `503` prima |
| `GET /metrics` | Contatori in formato Prometheus: eventi e righe di trace (con check-in e log) scritti, eventi, righe e batch persi |

Body in chiaro o compresso con `gzip`, `deflate`, `br` o `zstd`, con lo stesso limite sulla dimensione
decompressa; altri encoding → `415`. `503` porta `Retry-After`.

**Rate limit.** Per progetto e per categoria: `errors_per_minute` per gli item `event`,
`transactions_per_minute` per le transaction e i segmenti degli span v2, `logs_per_minute` per i log (un
gettone per log, non per item); gli altri item, check-in compresi, non hanno un limite proprio. Gli item oltre il limite si scartano (contati in `client_outcomes` con reason
`rate_limited`) e gli altri passano: la risposta è `200` con `X-Sentry-Rate-Limits` per le sole categorie
limitate (`retry_after:categoria:project:project_rate_limit`), e `429` con `Retry-After` solo se l'envelope
era tutto limitato. Il limite per IP vale solo per le richieste con `Origin` (browser) e risponde `429`
su tutte le categorie.

## Configurazione

Variabili d'ambiente, con i default: `RONDA_INGEST_ADDR` (`127.0.0.1:8090`), `RONDA_DATABASE_URL`
(obbligatoria, come `ronda_ingest`), `RONDA_MAX_BODY_BYTES` (1 MB), `RONDA_MAX_DECOMPRESSED_BYTES`
(10 MB), `RONDA_MAX_ITEM_BYTES` (1 MB), `RONDA_MAX_ITEMS` (100), `RONDA_KEY_REFRESH` (`30s`, anche per la retention degli eventi, letta da `instance_settings`),
`RONDA_FLUSH_INTERVAL` (`500ms`), `RONDA_FLUSH_ROWS` (1000),
`RONDA_BUFFER_ROWS` (15000; un progetto da solo ne usa tre quarti, l'ultimo resta agli altri), `RONDA_BUFFER_BYTES` (64 MB), `RONDA_WRITE_RETRIES` (3),
`RONDA_SHUTDOWN_TIMEOUT` (`15s`), `RONDA_MAX_CONCURRENT` (32), `RONDA_IP_PER_MINUTE` (600, solo per le richieste
dei browser, con `Origin`),
`RONDA_RATE_LIMIT_KEYS` (100000), `RONDA_MAX_SPAN_GROUPS` (20000), `RONDA_TRUSTED_PROXIES` (CIDR separati da virgola; solo da questi si
legge `X-Forwarded-For`).

## Limiti noti

- **Deduplica per `(project_id, event_id, ts)`.** TimescaleDB vuole la colonna di partizione in ogni
  indice unico, quindi un retry dell'SDK è riconosciuto solo se ha lo stesso timestamp. Un evento senza
  timestamp, più vecchio di 24 ore (`store.LateAfter`) o più di 1 minuto nel futuro prende l'orario di
  ricezione, e per lui si cercano le copie già salvate nelle ultime 24 ore prima dell'insert: un retry
  arrivato più di 24 ore dopo la prima copia viene salvato una seconda volta, contando due volte nella
  issue.
- **Correzione dell'orologio.** Con `sent_at` nell'header, una differenza con la ricezione oltre 60 s
  (e fino a 30 giorni) sposta tutti i timestamp dell'envelope prima delle altre regole, come Relay di
  Sentry (docs/architecture.md, "Elaborazione nell'ingestion").
- **Fonte degli scarti.** In `client_outcomes` `source` è `sdk` per i client report degli SDK (reason e
  categoria come li mandano) e `server` per quello che scarta ingest (`rate_limited`, `too_old`,
  `unsupported_item`, `span_group_limit`, `monitor_limit`, `span_limit_or_invalid`,
  `log_limit_or_invalid`): un client report può usare gli stessi nomi, la fonte no.
- **Timestamp vecchi.** Le 24 ore tengono ogni riga fuori dai chunk compressi, dove un inserimento
  decomprime un batch per controllare l'indice unico (docs/architecture.md, "Sicurezza"). Il timestamp
  originale resta nel payload, e la regressione di una issue risolta si decide su quello. Fuori dagli
  eventi le righe più vecchie di 24 ore si scartano e si contano in `client_outcomes` con reason
  `too_old` (`transaction` e `span` per una trace intera, `log_item` log per log, `monitor` per un
  check-in, sul suo `sent_at`), senza consumare il rate limit. Una trace più di 1 minuto nel futuro si
  sposta prima tutta alla ricezione, e la regola si applica dopo: una trace spostata non è vecchia.
- **Batch persi.** Se la scrittura fallisce dopo `RONDA_WRITE_RETRIES` tentativi, il batch si scarta: gli
  SDK hanno già ricevuto `200`. La perdita si vede in `/metrics`
  (`ronda_ingest_events_dropped_total`) e nei log.
- **Transaction e span** si scrivono nello stesso batch degli eventi; il buffer conta le righe vere (una
  transaction con 50 span sono 51 righe), quindi `RONDA_BUFFER_ROWS` deve contenerne almeno 1001. Un envelope con più righe dell'intero buffer riceve
  `413`, non `503`: non entrerebbe mai.
  Deduplica per `(trace_id, segment_id, ts)` sulle transaction e `(segment_id, span_id, ts)` sugli span:
  un envelope rimandato ha gli stessi id e timestamp, e gli span di uno v2 rimandato senza il suo
  segmento si riconoscono da soli. Uno span v2 senza `sentry.segment.id` si scarta; gli span v2 scartati
  (non validi o oltre i 1000) si contano in `client_outcomes` con reason `span_limit_or_invalid`.
- **N+1 e tetto sui gruppi.** Per ogni item `transaction` le query (`db.*`) ripetute almeno 2 volte vanno
  in `query_repeats`, nello stesso batch; gli span v2 non ne producono. Un progetto con almeno
  `RONDA_MAX_SPAN_GROUPS` gruppi in `span_groups` (contati a ogni ricarica delle chiavi, quindi il tetto
  è morbido di 30 secondi) non ne crea di nuovi: i suoi span di gruppi sconosciuti vanno nel gruppo 0,
  "(group limit reached)", e si contano in `client_outcomes` con reason `span_group_limit`.
- **Job** (3A): le transaction `queue.process` portano `message_id`, `retry_count`, `queue` e
  `queue_latency_ms` dagli attributi `messaging.*`.
- **Check-in** (3A): una riga in `check_ins` e il monitor creato o aggiornato (configurazione, ultimo
  check-in), mai il suo stato, che calcola il worker. `ts` è il `sent_at` dell'envelope (l'item non ha
  timestamp): senza `sent_at` o nel futuro la ricezione, più vecchio di 24 ore scartato; deduplica per `(check_in_id, status, ts)`. Al
  massimo 1.000 monitor per progetto: i check-in di slug nuovi oltre il tetto si contano in
  `client_outcomes` con categoria `monitor` e reason `monitor_limit`. Un check-in non valido (id,
  slug o stato mancanti o sconosciuti) rifiuta l'envelope con `400`, come un evento; un
  `monitor_config` non valido si ignora e il check-in si salva.
- **Log** (3A): righe in `logs`, con `id` uuidv7 ricavato dal contenuto, così un envelope rimandato non
  le duplica. Al massimo 1.000 log per item: quelli oltre e quelli non validi si contano in
  `client_outcomes` (`log_item`, `log_limit_or_invalid`). Rate limit `logs_per_minute` per progetto
  (categoria `log_item`), un gettone per log.
- **Sessioni** (4B): gli item `session` e `sessions` vanno in `session_updates`, una riga per
  aggiornamento o per gruppo, con i conteggi già pronti per gli aggregati; il `did` si salva solo come
  sha256 di progetto e `did`. Orario corretto come un evento: più vecchio di 24 ore o nel futuro, si salva
  all'arrivo. Rate limit nella categoria `session`, un gettone per riga, con il valore di
  `transactions_per_minute`. Un item senza release o con uno stato sconosciuto, e i gruppi oltre i 100 di
  un item `sessions`, si contano in `client_outcomes` (`session`, `session_invalid`).
- **Item non gestiti** (`otel_log`, profile, replay, span in un formato diverso da v2, tipi
  sconosciuti): accettati e contati in `client_outcomes` con reason `unsupported_item`, non salvati.
- **`/metrics` è pubblico** come il resto di ingest: espone solo contatori aggregati.

## Permessi del ruolo `ronda_ingest`

`ronda_ingest` nasce `NOLOGIN` da una migrazione di `apps/web`; password e `LOGIN` si impostano a mano al
deploy. Sul database ha `CONNECT` e `TEMPORARY` (la tabella di staging di ogni batch è temporanea) e
`USAGE` sullo schema `public`. Sulle tabelle ha esattamente questi permessi;
`TestIntegrationIngestGrants` li confronta con `information_schema`.

Postgres chiede `SELECT` anche per scrivere in certi modi: sulle colonne della chiave di
`ON CONFLICT`, su quelle lette da `DO UPDATE` e da `WHERE`, e su quelle restituite da `RETURNING`.

| Permesso | Motivo |
|---|---|
| `SELECT projects.(id, errors_per_minute, transactions_per_minute, allowed_origins)` | Cache delle chiavi: progetto, rate limit per categoria e origini CORS |
| `SELECT projects.logs_per_minute` | Cache delle chiavi: rate limit della categoria `log_item` (3A) |
| `SELECT project_keys.(project_id, public_key, revoked_at)` | Cache delle chiavi attive (`revoked_at is null`) |
| `INSERT events` | Scrittura degli eventi dalla tabella di staging |
| `SELECT events.(project_id, event_id, ts)` | Chiave di `ON CONFLICT DO NOTHING`, `RETURNING` delle righe inserite davvero e ricerca delle copie di un evento salvato alla ricezione |
| `INSERT issues.(project_id, fingerprint, fingerprint_parts, title, culprit, level, platform, first_seen, last_seen, times_seen, first_release, last_release, created_at, updated_at)` | Creazione di una issue nuova nell'upsert |
| `UPDATE issues.(times_seen, last_seen, last_release, updated_at)` | `DO UPDATE` dell'upsert per gli eventi inseriti |
| `UPDATE issues.(status, resolved_at, regressed_at)` | Regressione: da `resolved` a `unresolved`, azzera `resolved_at` e segna quando |
| `SELECT issues.(project_id, fingerprint)` | Chiave di `ON CONFLICT`, `WHERE` della regressione e `RETURNING` per `issue_environments` |
| `SELECT issues.status` | `WHERE status = 'resolved'` della regressione |
| `SELECT issues.resolved_at` | La regressione vale solo per eventi con `ts` successivo a `resolved_at` |
| `SELECT issues.(times_seen, last_seen, last_release)` | Letti da `DO UPDATE` (somma, `greatest`, `coalesce`) |
| `SELECT issues.id` | `RETURNING id` per l'outbox e per `issue_environments` |
| `SELECT issues.created_at` | `RETURNING created_at = now()` riconosce le issue nuove (`xmax` richiederebbe `SELECT` su tutta la tabella) |
| `USAGE issues_id_seq` | Default `bigserial` dell'id di una issue nuova |
| `INSERT issue_environments.(issue_id, environment, first_seen, last_seen, times_seen)` | Conteggi per environment delle righe inserite davvero |
| `UPDATE issue_environments.(first_seen, last_seen, times_seen)` | `DO UPDATE` dell'upsert per environment |
| `SELECT issue_environments.(issue_id, environment)` | Chiave di `ON CONFLICT` dell'upsert per environment |
| `SELECT issue_environments.(first_seen, last_seen, times_seen)` | Letti da `DO UPDATE` (`least`, `greatest`, somma) |
| `INSERT issue_last_events` | L'ultimo evento di ogni issue, conservato oltre la retention degli eventi: scritto con la issue, nella stessa transazione |
| `UPDATE issue_last_events.(event_id, ts, received_at, level, platform, environment, release, trace_id, payload)` | `DO UPDATE`: un evento più recente di almeno un'ora sostituisce quello conservato |
| `SELECT issue_last_events.(issue_id, ts)` | Chiave di `ON CONFLICT`, `WHERE` del `DO UPDATE` e la issue che ha già un evento conservato |
| `SELECT issue_last_events.project_id` | Eventi conservati per progetto, contati a ogni ricarica delle chiavi: oltre `MaxKeptEvents` (10.000) una issue nuova non ne riceve uno |
| `SELECT issue_last_events.(event_id, received_at, level, platform, environment, release, trace_id, payload)` | Letti da `DO UPDATE` come `excluded.*`: Postgres chiede `SELECT` sulle colonne lette anche dalla riga proposta. Sono dati che ingest stesso scrive |
| `INSERT issue_activity.(issue_id, kind, environments)` | Outbox delle issue nuove e delle regressioni, con gli environment degli eventi che le hanno prodotte |
| `USAGE issue_activity_id_seq` | Default `bigserial` dell'id dell'outbox |
| `INSERT client_outcomes` | Upsert dei conteggi dei client report (`source` `sdk`) e degli scarti di ingest (`server`) |
| `SELECT client_outcomes.(bucket, project_id, source, category, reason)` | Chiave di `ON CONFLICT` dell'upsert |
| `SELECT client_outcomes.quantity` | Letto da `DO UPDATE` (`quantity + excluded.quantity`) |
| `UPDATE client_outcomes.quantity` | `DO UPDATE` dell'upsert |
| `INSERT transactions` | Scrittura delle transaction dalla tabella di staging, con `spans_dropped` |
| `SELECT transactions.(project_id, trace_id, segment_id, ts)` | Chiave di `ON CONFLICT DO NOTHING`: una transaction rimandata non si duplica |
| `INSERT spans` | Scrittura degli span dalla tabella di staging |
| `SELECT spans.(project_id, segment_id, span_id, ts)` | Chiave di `ON CONFLICT DO NOTHING`: gli span di una transaction o di un item v2 rimandati non si duplicano |
| `INSERT span_groups` | Un gruppo nuovo con la sua descrizione normalizzata e, per una query, la connessione (`db.name`) |
| `SELECT span_groups.(project_id, group_hash)` | Chiave di `ON CONFLICT DO NOTHING`; numero di gruppi per progetto alla ricarica delle chiavi; gruppi già noti nel tetto e nelle ripetizioni |
| `INSERT query_repeats` | Le query ripetute almeno 2 volte in una transaction statica (N+1) |
| `SELECT query_repeats.(project_id, segment_id, group_hash, ts)` | Chiave di `ON CONFLICT DO NOTHING`: una transaction rimandata non duplica le sue ripetizioni |
| `INSERT monitors.(project_id, environment, slug)` | Un monitor nuovo al primo check-in del suo slug; il resto ha i default |
| `UPDATE monitors.(schedule_type, schedule_value, schedule_unit, timezone, checkin_margin, max_runtime)` | Configurazione dal `monitor_config` del check-in più recente. `state`, `next_expected_at`, `evaluated_at` e `muted` non sono scrivibili: sono del worker e della dashboard |
| `UPDATE monitors.(last_checkin_at, last_status, updated_at)` | Ultimo check-in del monitor; `updated_at` dice al worker di rivalutarlo |
| `SELECT monitors.(id, project_id, environment, slug)` | Chiave di `ON CONFLICT DO NOTHING` della creazione, tetto di monitor per progetto, `monitor_id` dei check-in |
| `SELECT monitors.last_checkin_at` | Il check-in aggiorna il monitor solo se è più recente di quello che ha |
| `USAGE monitors_id_seq` | Default `bigserial` dell'id di un monitor nuovo |
| `INSERT check_ins` | Scrittura dei check-in dalla tabella di staging |
| `SELECT check_ins.(project_id, check_in_id, status, ts)` | Chiave di `ON CONFLICT DO NOTHING` e `RETURNING` dei check-in inseriti davvero: solo quelli aggiornano il monitor |
| `INSERT logs` | Scrittura dei log dalla tabella di staging |
| `SELECT issue_aliases.(project_id, fingerprint, issue_id)` | Un evento con il fingerprint di una issue unita a un'altra va a quella (`issue_fingerprint`) |
| `SELECT instance_settings.(events_days)` | La retention degli eventi, riletta a ogni ricarica delle chiavi: un timestamp più vecchio diventa quello di ricezione |
| `INSERT session_updates` | Aggiornamenti delle sessioni e gruppi degli item `sessions` (release health) |
| `SELECT session_updates.(project_id, key, ts)` | Chiave di `ON CONFLICT DO NOTHING`: un item rimandato non conta due volte |
| `SELECT logs.(project_id, id, ts)` | Chiave di `ON CONFLICT DO NOTHING`: un envelope rimandato ha gli stessi id |

Non ha altri permessi: niente `DELETE`, niente `TRUNCATE`, niente accesso a utenti, sessioni o code.
La separazione dei permessi di `web` e `worker` arriva nella fase 1C.
