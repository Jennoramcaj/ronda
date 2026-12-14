# Gate dopo il primo deploy

Le fasi 1–4 sono state costruite prima del primo deploy. In produzione si verificano i loro gate,
**in ordine**: il successivo comincia quando il precedente è passato. Se un gate non passa, si corregge
e si ricomincia il suo periodo.

| Gate | Criterio | Durata | Dove si guarda |
|---|---|---|---|
| 1 · Errori | Nessun evento perso sulle proprie app | due settimane | Usage di ogni progetto, `/metrics` di ingest |
| 2 · Performance | Numeri coerenti con Nightwatch sulla stessa app | un giorno pieno, più i confronti | `docs/gate-fase-2.md` |
| 3 · Job e log | Tutte le app dei clienti migrate | finché non è fatto | la checklist per app qui sotto |

## Gate 1 · Errori: due settimane senza eventi persi

**Prerequisito:** le proprie app (non quelle dei clienti) mandano a Ronda, GlitchTip resta acceso in
parallelo per tutto il periodo (`docs/deploy.md`, Migrazione da GlitchTip).

**Ogni giorno**, per una manciata di minuti:

1. **Usage di ogni progetto** (Settings → Usage, periodo 24h):
   - nessun avviso in testa (ingest ha scartato dati per `rate_limited` o `too_old`);
   - nella tabella degli scarti, la fonte `server` non deve avere `rate_limited`, `too_old`,
     `span_limit_or_invalid`, `log_limit_or_invalid`, `session_invalid`, `monitor_limit` o
     `span_group_limit` che non si sappiano spiegare. Gli scarti con fonte `sdk` sono decisioni degli SDK
     (campionamento, `before_send`, coda piena): annotali, non fanno fallire il gate da soli, ma un
     `queue_overflow` o un `network_error` che cresce vuol dire eventi persi prima di Ronda (per un
     frontend, `network_error` è anche il sintomo di un'origine mancante tra quelle consentite).
2. **`/metrics` di ingest** (pubblico come il resto di ingest, solo contatori; il monitor di Uptime Kuma
   di `docs/deploy.md` lo controlla già):

   ```sh
   curl -s https://ingest.example.com/metrics | grep -v '^#'
   ```

   `ronda_ingest_events_dropped_total`, `ronda_ingest_batches_dropped_total` e
   `ronda_ingest_trace_rows_dropped_total` devono restare a **0**. Crescono quando un batch si è perso
   dopo tutti i tentativi di scrittura (database irraggiungibile più a lungo dei retry), o quando il
   database ha rifiutato le righe di un envelope (log `dropping rows the database refused`). I contatori
   ripartono da zero a ogni riavvio di ingest: annota il valore prima di un rideploy, e cerca nei log di
   ingest le due righe `dropping`.
3. **Confronto con GlitchTip**, una volta alla settimana: per le stesse app e lo stesso periodo, il
   numero di eventi per issue in Ronda e in GlitchTip deve coincidere, salvo i raggruppamenti diversi (una
   issue di GlitchTip può essere due di Ronda o viceversa: confronta i totali per app).
4. **Healthcheck:** i tre servizi `healthy` in Coolify per tutto il periodo; un `unhealthy` di ingest va
   capito (`docs/operations.md`, Quando qualcosa non va).

**Passa** se per 14 giorni consecutivi i contatori di perdita restano a zero, nessuno scarto `server`
resta senza spiegazione e i totali coincidono con GlitchTip. Allora si può spegnere GlitchTip per le
proprie app.

## Gate 2 · Performance: Ronda e Nightwatch in parallelo

Tutto in [`docs/gate-fase-2.md`](gate-fase-2.md): installazione dei due pacchetti sulla stessa app,
periodo, metriche da confrontare (richieste, durate, query, N+1, HTTP in uscita, cache), scostamenti
accettati e motivi delle differenze attese, domande ancora aperte su Nightwatch.

## Gate 3 · Job e log: tutte le app dei clienti migrate

**Passa** quando ogni app dei clienti manda a Ronda e la sua checklist è completa. Si migra un'app alla
volta; la vecchia destinazione (GlitchTip o altro) resta finché la checklist dell'app non è chiusa.

### Checklist per app

Copiala per ogni app (nome, environment, versione di sentry-laravel o dell'SDK JavaScript).

- [ ] **Progetto e DSN.** Un progetto per app nella giusta organizzazione (piattaforma corretta), una
      chiave DSN dedicata; `SENTRY_LARAVEL_DSN` (o `dsn` dell'SDK JavaScript) con l'host di ingest. Per un
      frontend, le **origini consentite** del progetto contengono solo i domini dell'app.
- [ ] **Errori.** Un'eccezione di prova (`php artisan sentry:test`, o un errore lanciato in un ambiente di
      staging) arriva come issue con environment e release giusti.
- [ ] **Release.** `SENTRY_RELEASE` (o `release` nell'SDK) impostata a ogni deploy dell'app: le issue
      nuove e regredite per release e, per i frontend e le app mobile, la scheda Releases dipendono da lei.
- [ ] **`traces_sample_rate`.** `SENTRY_TRACES_SAMPLE_RATE` scelto per il traffico dell'app (1.0 con poco
      traffico, meno con tanto: i conteggi si estrapolano), e `Transactions per minute` del progetto sopra
      il picco di richieste al minuto. Nella pagina Usage nessun `rate_limited` dopo un giorno.
- [ ] **`send_default_pii`.** Deciso e scritto: con `SENTRY_SEND_DEFAULT_PII=true` sentry-laravel manda
      l'utente (id, email) e la scheda Users funziona; senza, niente utenti. In sentry-javascript 11,
      `dataCollection` ristretto in modo esplicito (utente, cookie, header, body, query string). I binding
      SQL restano disattivati. Verifica con il cliente che cosa può uscire dalla sua app.
- [ ] **Query, cache, HTTP.** `SENTRY_TRACE_SQL_QUERIES_ENABLED`, `SENTRY_TRACE_CACHE_ENABLED`,
      `SENTRY_TRACE_HTTP_CLIENT_REQUESTS_ENABLED` attivi (default di sentry-laravel 4.31); le schede
      Queries, Cache e Outgoing HTTP hanno dati dopo un giorno.
- [ ] **Job.** Con il tracing attivo i job arrivano da soli: la scheda Jobs mostra le classi dei job
      dell'app, con i tentativi.
- [ ] **Log.** `SENTRY_ENABLE_LOGS=true` e il canale `sentry_logs` nello stack di `config/logging.php` (o
      `Sentry.logger` nel frontend); la scheda Logs ha i log dell'app, con il livello minimo voluto.
- [ ] **Monitor dello scheduler.** `->sentryMonitor('<slug>')` su ogni comando schedulato da sorvegliare,
      con `checkInMargin` e `maxRuntime` adatti; nella scheda Scheduler ogni monitor ha lo schedule giusto
      e arriva a `ok`. Un run saltato apposta (in staging) porta il monitor a `missed` e manda l'alert.
- [ ] **Alert.** La regola del progetto manda nuove issue, regressioni e monitor ai canali giusti; una
      "Send test notification" arriva.
- [ ] **Vecchia destinazione spenta** dopo una settimana senza differenze.
