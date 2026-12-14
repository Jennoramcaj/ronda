# Gate della fase 2: Ronda e Nightwatch in parallelo

Criterio del gate (`docs/architecture.md`, "Funzionalità per fasi"): numeri coerenti con Nightwatch sulla
stessa app, in parallelo. Questo documento dice come far girare i due strumenti sulla stessa app
Laravel, quali metriche confrontare, quale scostamento accettiamo e perché ci aspettiamo differenze.

Le definizioni di Nightwatch vengono dalla sua documentazione pubblica (consultata il 9 dicembre 2026,
pagine elencate in fondo). Dove la documentazione non dice niente, la cella dice **da verificare** e la
domanda precisa è nell'elenco finale: non è una definizione dedotta.

## 1. Installazione in parallelo

Un'app Laravel in produzione (o in staging con traffico vero), con entrambi i pacchetti:

```sh
composer require laravel/nightwatch           # PHP 8.2+, Laravel 10+ (requisiti di Nightwatch)
composer require sentry/sentry-laravel        # 4.x, la versione delle fixture di Ronda è 4.31.0
php artisan sentry:publish --dsn=<DSN del progetto Ronda>
```

`.env` dell'app:

```sh
# Nightwatch: l'agente deve girare come processo a sé (supervisor, systemd o un servizio Coolify)
NIGHTWATCH_TOKEN=<token dell'environment>
NIGHTWATCH_REQUEST_SAMPLE_RATE=1              # il default è già 100%; esplicito per il confronto
# php artisan nightwatch:agent                 # processo dell'agente; `php artisan nightwatch:status` lo controlla

# Sentry → Ronda: tutte le transaction, con query, cache e HTTP in uscita (i default di sentry-laravel 4.31)
SENTRY_LARAVEL_DSN=<DSN del progetto Ronda>
SENTRY_TRACES_SAMPLE_RATE=1.0
SENTRY_TRACE_SQL_QUERIES_ENABLED=true
SENTRY_TRACE_CACHE_ENABLED=true
SENTRY_TRACE_HTTP_CLIENT_REQUESTS_ENABLED=true
SENTRY_TRACE_MISSING_ROUTES_ENABLED=true      # default false: senza, le 404 senza route non sono transaction
SENTRY_TRACE_CONTINUE_AFTER_RESPONSE=true     # default true: la transaction include il lavoro dopo la risposta
SENTRY_ENVIRONMENT=production
```

Su Ronda, nelle impostazioni del progetto:

- `Transactions per minute` sopra il picco di richieste al minuto dell'app: le transaction oltre il
  limite si scartano e si contano in `client_outcomes` (`rate_limited`), e il confronto sarebbe falsato;
- soglia N+1 come la si vuole leggere (default 5).

Prima di cominciare, controlla che in `client_outcomes` del progetto non crescano `rate_limited`,
`span_limit_or_invalid` e `span_group_limit`, e che `ronda_ingest_trace_rows_dropped_total` in `/metrics`
resti a zero: sono richieste che Ronda non conterebbe.

## 2. Periodo e raccolta

- **Periodo allineato:** un giorno intero in UTC, chiuso da almeno due ore (così gli aggregati orari e
  giornalieri di Ronda sono materializzati). Le viste di Ronda finiscono "adesso" e i 7 e 30 giorni
  partono dalla mezzanotte UTC: per il confronto si leggono i numeri con le query qui sotto, sullo stesso
  intervallo che si sceglie in Nightwatch. Come Nightwatch allinea i periodi e in che fuso orario è
  **da verificare** (domanda 9).
- **Stessa popolazione:** stesso environment in entrambi, stesse route; i comandi e i job si confrontano
  a parte (fase 3).
- **Raccolta lato Ronda** (database, come `postgres`; `$P` è l'id del progetto, `$FROM`/`$TO` l'intervallo):

```sql
-- Richieste per route: conteggio pesato, media e p95
select coalesce(http_method || ' ', '') || name as route, sum(weighted_count) as requests,
       sum(duration_sum * weighted_count / count) / sum(weighted_count) as avg_ms,
       approx_percentile(0.95, rollup(durations)) as p95_ms,
       sum(status_4xx) as s4xx, sum(status_5xx) as s5xx
from aggregates.transaction_stats_1h
where project_id = $P and op = 'http.server' and bucket >= $FROM and bucket < $TO
group by 1 order by 2 desc;

-- Query: chiamate e tempo totale per SQL normalizzato
select g.description, sum(s.weighted_count) as calls, sum(s.duration_sum * s.weighted_count / s.count) as total_ms
from aggregates.span_stats_1h s join span_groups g using (project_id, group_hash)
where s.project_id = $P and (s.op = 'db' or s.op like 'db.%') and s.op <> 'db.transaction'
  and s.bucket >= $FROM and s.bucket < $TO
group by 1 order by 3 desc;

-- Cache: hit rate per chiave normalizzata
select g.description, sum(s.cache_hits) as hits, sum(s.cache_lookups) as lookups,
       sum(s.cache_hits)::float / nullif(sum(s.cache_lookups), 0) as hit_rate
from aggregates.span_stats_1h s join span_groups g using (project_id, group_hash)
where s.project_id = $P and s.op like 'cache.%' and s.bucket >= $FROM and s.bucket < $TO
group by 1 order by 3 desc;
```

## 3. Metriche da confrontare

| Metrica | Ronda | Nightwatch | Scostamento accettato |
|---|---|---|---|
| Richieste per route | Transaction `op = http.server`, raggruppate per metodo + nome della route di sentry-laravel (il path della route, `GET /users/{id}`); conteggio pesato `sum(1/sample_rate)` | Route con "method and path (e.g., `GET /users`)"; totale delle richieste nel periodo | ±1% per route con almeno 1.000 richieste; le route con meno si confrontano solo a vista |
| Classi di stato | Conteggi pesati 2xx, 3xx, 4xx, 5xx | Successful (2xx), client errors (4xx), server errors (5xx) | ±1% sui 4xx e 5xx; i 3xx Nightwatch non li nomina per le richieste (da verificare) |
| Errori di una route | Solo i 5xx | Nessun "error rate" definito: mostra i conteggi 4xx e 5xx | Si confrontano i 5xx: ±1% |
| Durata media per route | `sum(duration_sum × weighted_count / count) / sum(weighted_count)`; durata della transaction di sentry-laravel | "Average request duration"; come si misura la durata è **da verificare** | ±10% o ±5 ms (il maggiore) |
| p95 per route | `approx_percentile(0.95)` da `uddsketch(200, 0.001)`, errore relativo misurato 0,8–3,2%; non pesato con il campionamento | "P95 shows the performance experienced by your slowest 5% of requests"; esatto o approssimato **da verificare** | ±10% o ±10 ms (il maggiore) |
| Query: chiamate | Span `db.*`, raggruppati per SQL normalizzato da Ronda (letterali e placeholder → `?`, `IN` compattate) | Raggruppate per "SQL statement, connection"; i binding non si mostrano; normalizzazione oltre ai placeholder **da verificare** | ±1% sul totale delle chiamate; per gruppo, dopo aver accoppiato i gruppi a mano dove la normalizzazione differisce |
| Query: tempo totale | `sum(duration_sum × weighted_count / count)`; durata dello span di sentry-laravel (tempo dell'evento `QueryExecuted`) | Calls, average e p95 sono documentati; il tempo totale **da verificare** (calls × average) | ±5% |
| Hit rate della cache | `cache_hits / cache_lookups` degli span `cache.get` (del campione); per chiave normalizzata, tutte le operazioni insieme | Eventi `hit`, `miss`, `write`, `delete`, `fail` per chiave (le prime 100); il tasso di hit non è definito: lo calcoliamo come hit / (hit + miss) | ±2 punti percentuali sul progetto; per chiave solo dove la normalizzazione coincide |
| N+1 | Coppie (route, query) con almeno N ripetizioni nella stessa transaction (default 5), solo transaction statiche | **Nessuna** vista N+1 né rilevamento del lazy loading nella documentazione | Nessun confronto numerico: si verifica a mano che le N+1 di Ronda siano vere aprendo le trace d'esempio |
| HTTP in uscita | Span `http.client` per host e per endpoint; errore = 5xx o, senza codice, status non ok | Per host ("aggregates all outgoing requests by their host domain"); successful (1xx–3xx), 4xx, 5xx, average, P95 | ±1% sulle chiamate per host; p95 ±10% |

## 4. Differenze attese, e perché

- **Durata della richiesta.** La transaction di sentry-laravel parte da `LARAVEL_START` (comprende il
  bootstrap, lo span `app.bootstrap`) e con `continue_after_response` (default `true`) arriva fino alla
  fine dell'applicazione, callback di terminazione comprese. Se Nightwatch misura dall'avvio del kernel o
  fino all'invio della risposta, le medie di Ronda saranno più alte di un tratto fisso per richiesta.
  È la prima cosa da verificare (domanda 1): se lo scarto è costante, non è un errore.
- **Percentili da sketch.** Ronda calcola p50, p95 e p99 da `uddsketch` uniti con `rollup`: l'errore
  relativo è 0,8% su distribuzioni strette e fino a 3,2% su distribuzioni larghe (misurato nella 2A).
  Con un campionamento < 1 i percentili sono quelli del campione, non pesati.
- **Letterali normalizzati.** Ronda normalizza l'SQL che riceve: Eloquent scrive nell'SQL gli interi
  dell'eager loading (`in (1, 2, 3)`) e i `limit`, che Ronda porta a `?` e compatta. Se Nightwatch
  raggruppa sull'SQL così come Laravel lo esegue, avrà più gruppi dove Ronda ne ha uno (`where id in
  (1, 2)` e `in (3)` separati). Si confronta prima il totale delle chiamate, poi i gruppi accoppiati.
- **404 non conteggiati come errori.** Per Ronda un errore di una richiesta è un 5xx; un 404 è nella
  classe 4xx ma non è un guasto. Nightwatch mostra 4xx e 5xx separati: si confrontano le classi, non un
  "tasso d'errore".
- **404 senza route.** sentry-laravel non crea transaction per le richieste senza una route
  (`missing_routes`, default `false`): per questo la configurazione sopra lo accende. Se resta spento,
  Ronda avrà meno richieste di Nightwatch, tutte 404 senza route.
- **Metodo nella route.** Dalla 2C Ronda separa GET e POST dello stesso path anche negli span (query,
  cache, HTTP per route), come Nightwatch, che mostra metodo e path.
- **Cache.** Ronda vede solo le operazioni che sentry-laravel trasforma in span (`cache.get`,
  `cache.put`, `cache.remove`, `cache.flush`), senza i fallimenti; Nightwatch dalla versione dell'ottobre
  2025 ignora di default gli eventi di cache interni del framework. Le chiavi interne possono comparire in
  Ronda e non in Nightwatch.
- **Limiti di Ronda.** Una transaction tiene al più 1.000 span (i più lenti); oltre, `spans_dropped`. Le
  query delle transaction molto grandi possono quindi mancare. Un progetto ha al più 20.000 gruppi di
  span (`RONDA_MAX_SPAN_GROUPS`).

## 5. Domande aperte su Nightwatch

Da chiarire sulla documentazione, con il supporto o misurando, prima di giudicare uno scostamento:

1. **Durata della richiesta:** da quando a quando? Da `LARAVEL_START` o dall'avvio del kernel? Fino
   all'invio della risposta o fino alla fine dei callback di terminazione? La "timeline" del dettaglio
   mostra le fasi (bootstrap, middleware, controller, render, invio, terminazione)?
2. **P95:** esatto o approssimato (quale algoritmo)? Calcolato su tutte le richieste del periodo o su
   bucket pre-aggregati?
3. **Campionamento:** con `NIGHTWATCH_REQUEST_SAMPLE_RATE` < 1, i conteggi della dashboard sono
   estrapolati (divisi per il tasso) o sono le richieste campionate?
4. **Classi di stato:** dove finiscono 1xx e 3xx nella vista delle richieste (la pagina delle richieste
   nomina solo 2xx, 4xx e 5xx; quella delle richieste in uscita mette 1xx–3xx tra le riuscite)?
5. **Raggruppamento delle query:** oltre ai placeholder dei binding, normalizza i letterali scritti
   nell'SQL (interi dell'eager loading, `limit`) e le liste `IN` di lunghezza diversa?
6. **Tempo totale delle query:** è mostrato, o va calcolato come chiamate × media?
7. **Hit rate della cache:** è mostrato? Con quale formula (hit / (hit + miss), o sulle sole letture)?
8. **N+1 / lazy loading:** Nightwatch li rileva in qualche forma (la documentazione non ne parla)?
9. **Periodi:** quali periodi offre la dashboard oltre a 24 ore, 7 e 30 giorni (citati per le
   eccezioni), e in che fuso orario allinea l'inizio di un giorno?
10. **Richieste senza route:** le 404 senza route compaiono tra le richieste, e con quale nome?

## Fonti

Documentazione di Nightwatch: [richieste](https://nightwatch.laravel.com/docs/requests),
[query](https://nightwatch.laravel.com/docs/queries), [cache](https://nightwatch.laravel.com/docs/cache),
[richieste in uscita](https://nightwatch.laravel.com/docs/outgoing-requests),
[filtri e campionamento](https://nightwatch.laravel.com/docs/filtering),
[eccezioni](https://nightwatch.laravel.com/docs/exceptions),
[avvio](https://nightwatch.laravel.com/docs/start-guide),
[requisiti](https://nightwatch.laravel.com/docs/requirements),
[eventi](https://nightwatch.laravel.com/docs/events), [changelog](https://nightwatch.laravel.com/docs/changelog).
Configurazione di sentry-laravel 4.31: `tools/sandbox/laravel/config/sentry.php`.
