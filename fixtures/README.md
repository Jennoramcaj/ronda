# Fixture di envelope

Gli envelope reali inviati dagli SDK Sentry sono la base dei test di parser, normalizzazione e viste
(vedi `docs/architecture.md`, "Fixture prima del codice"). Questa guida spiega come catturarli per
superare il **gate della fase 0**: fixture salvate per tutti gli item usati nelle fasi 1 e 2.

```
fixtures/_captured/                          catture grezze, ignorate da git
fixtures/envelopes/<sdk>/<versione>/<scenario>.envelope   fixture revisionate, nel repo
```

## Regole

- Si cattura **solo da un'app sandbox con dati finti**: utenti, email, query e payload inventati.
  Mai da un'app di produzione o da un database con dati reali.
- Le catture finiscono in `fixtures/_captured/` e lì restano finché non sono revisionate.
- Una cattura passa in `fixtures/envelopes/` solo dopo la revisione dei dati personali (sotto).
  Si copia il `.envelope` così com'è, senza modificarlo: se contiene dati da togliere, si rifà la
  cattura con dati diversi invece di ritoccare i byte.

## Avviare il registratore

Dalla radice del repository:

```sh
go run ./apps/ingest/cmd/recorder
```

Ascolta su `127.0.0.1:8099` e salva in `fixtures/_captured/<sdk.name>/<sdk.version>/`.
Flag utili: `-addr`, `-dir`, `-max-body` (default 20 MB dopo la decompressione).

DSN da usare in tutti gli SDK:

```
http://public@127.0.0.1:8099/1
```

La chiave è accettata qualunque sia, ma finisce nell'header dell'envelope (`dsn`), che viene salvato
byte per byte: usa sempre una chiave finta come `public`.

Per ogni envelope il registratore scrive una riga di log (SDK, tipi di item, byte) e salva:

- `<timestamp>-<seq>-<tipi>.envelope`: il body dopo la decompressione, identico a quanto ricevuto;
- `<timestamp>-<seq>-<tipi>.meta.json`: metodo, path, query, header (chiavi oscurate), encoding, orario.

### Dispositivi e emulatori

- Simulatore iOS: `127.0.0.1` funziona così com'è.
- Emulatore Android: usa `http://public@10.0.2.2:8099/1`.
- Dispositivo fisico: avvia con `-addr 0.0.0.0:8099` (il registratore stampa un avviso: chiunque
  sulla rete può inviargli dati) e usa l'IP della macchina nella LAN. Fermalo appena finito.

## Checklist degli scenari

Imposta `traces_sample_rate`/`tracesSampleRate` a `1.0` salvo dove indicato. Spunta uno scenario solo
quando nel log del registratore compaiono gli item attesi.

### sentry-laravel (`sentry/sentry-laravel`)

In `.env` dell'app sandbox: `SENTRY_LARAVEL_DSN=http://public@127.0.0.1:8099/1` e
`SENTRY_TRACES_SAMPLE_RATE=1.0`. `php artisan sentry:test` è una prima verifica veloce.

| Scenario | Come | Item attesi |
|---|---|---|
| Eccezione non gestita | Route che lancia un'eccezione | `event` (+ `transaction`) |
| `captureException` | `\Sentry\captureException($e)` in un `try/catch` | `event` |
| `captureMessage` | `\Sentry\captureMessage('...')` | `event` |
| Contesto utente | Utente finto autenticato (o `\Sentry\configureScope`) + eccezione | `event` con `user` |
| Fingerprint custom | `withScope` + `$scope->setFingerprint([...])` + eccezione | `event` con `fingerprint` |
| Richiesta con query normali | Route che fa 2–3 query Eloquent diverse | `transaction` con span `db.sql.query` |
| Richiesta con N+1 | Lista di modelli con relazione senza `with()` (≥ 10 righe) | `transaction` con la stessa query ripetuta |
| HTTP in uscita | `Http::get(...)` verso un servizio locale | span `http.client` |
| Cache | `Cache::put` / `Cache::get` (hit e miss) | span `cache.*` |
| Job in coda | Job dispatchato e processato da `queue:work` (non `sync`) | `transaction` con op `queue.process` (+ span `queue.publish` nella richiesta) |
| Comando schedulato | `->sentryMonitor()` su un comando, eseguito con `schedule:run` | `check_in` (in corso + esito) |
| Log | Log channel di Sentry abilitato (vedi la documentazione della versione di sentry-laravel installata) | `log` |
| Sample rate < 1 | `SENTRY_TRACES_SAMPLE_RATE=0.25`, almeno 20 richieste | `transaction` con `sample_rate` nel trace context, `client_report` |

### sentry-javascript (`@sentry/vue`)

```ts
Sentry.init({
    app,
    dsn: 'http://public@127.0.0.1:8099/1',
    integrations: [Sentry.browserTracingIntegration({ router })],
    tracesSampleRate: 1.0,
});
```

| Scenario | Come | Item attesi |
|---|---|---|
| Errore | Errore in un componente e un `throw` in un handler | `event` |
| Pageload | Caricamento della prima pagina | `transaction` con op `pageload` |
| Navigation | Cambio di route con vue-router | `transaction` con op `navigation` |
| Sample rate < 1 | `tracesSampleRate: 0.25`, varie navigazioni, poi chiudi la scheda | `client_report` |

L'SDK browser invia l'envelope cross-origin: il preflight `OPTIONS` è gestito dal registratore.

### sentry-react-native (`@sentry/react-native`), con la sandbox Expo

La sandbox è in `tools/sandbox/react-native` (Expo + expo-router + `@sentry/react-native`). Non c'è un
runner automatico: si lancia a mano sul simulatore.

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
almeno una cattura anche con una build di release (`npx expo run:ios --configuration Release`).

### Client report

Gli SDK inviano i `client_report` in modo asincrono (a intervalli, alla chiusura della pagina o
dell'app). Se dopo gli scenari con sample rate < 1 non ne compare nessuno per un SDK, annotalo qui
sotto invece di forzarlo: è un'informazione utile per la fase 1.

## Revisione prima di promuovere una cattura

Apri il `.envelope` (è testo, salvo gli allegati) e controlla:

- `dsn` nell'header: chiave finta.
- `user`: id, email, username, `ip_address` finti.
- `request`: header (`Cookie`, `Authorization`), query string, body, URL.
- `server_name`, `contexts.device`/`os`, nomi host: niente nomi della tua macchina se non vuoi
  pubblicarli.
- Stack trace: `abs_path` e `filename` contengono percorsi locali come `/Users/<nome>/...`.
- Span `db.sql.query`: SQL senza dati reali (i binding sono disattivati di default, verificalo).
- Breadcrumb e log: messaggi senza token o dati personali.

Poi copia il file in `fixtures/envelopes/<sdk>/<versione>/<scenario>.envelope`, con `<sdk>` uguale a
`sdk.name` (es. `sentry.php.laravel`) e `<scenario>` in kebab-case (es. `n-plus-one.envelope`).

## Stato

Aggiorna questa tabella man mano che le fixture entrano nel repo.

| SDK | Versione | Scenari coperti | Note |
|---|---|---|---|
| sentry-laravel | — | — | |
| sentry-javascript (vue) | — | — | |
| sentry-react-native | — | — | |
