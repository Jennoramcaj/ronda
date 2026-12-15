# Operazioni

Le operazioni ricorrenti su un'istanza in produzione. Il primo deploy e i dettagli di Coolify sono in
[`deploy.md`](deploy.md); le decisioni in [`architecture.md`](architecture.md).

Nei comandi, `$DB` è il container della risorsa database (l'UUID della risorsa, `docker ps` lo mostra),
`$WEB`, `$WORKER` e `$INGEST` i container dei tre servizi della risorsa Compose.

## Aggiornare Ronda

1. Push su `main`: il workflow `ci` esegue i test e pubblica l'immagine con tag = sha del commit e
   `latest` (`ghcr.io/<owner>/ronda`).
2. Se la release ha migrazioni, controlla che il backup notturno sia recente (risorsa database →
   Backups) o premi **Backup Now**.
3. Avvia a mano il workflow **deploy** (Actions → deploy → Run workflow, su `main`): chiama il webhook di Coolify, che scarica
   `RONDA_IMAGE` e ricrea i servizi. `web` e `worker` eseguono le migrazioni nuove all'avvio, una volta
   sola anche se partono insieme.
4. Controlla: i tre servizi `healthy` in Coolify; il footer della dashboard (dopo il login) mostra lo sha
   nuovo; la prima riga di log di ogni servizio ha la versione.

Le migrazioni sono solo additive: aggiungono tabelle e colonne, mai le tolgono o le rinominano nella
stessa release del codice che smette di usarle. È questo che rende possibile il rollback.

## Rollback

1. Nel pacchetto `ronda` su GitHub (o nella cronologia di `main`) trova lo sha dell'immagine precedente.
2. Nella risorsa Compose metti `RONDA_IMAGE=ghcr.io/<owner>/ronda:<sha>` e fai **Redeploy**.
3. Il codice vecchio gira sullo schema nuovo: le migrazioni non si annullano, e quelle già eseguite
   restano. Funziona perché le release aggiungono soltanto; se una release avesse tolto o rinominato
   qualcosa, il rollback del codice non basterebbe e servirebbe il ripristino di un backup (sotto),
   perdendo i dati ricevuti dopo.
4. Per tornare avanti: `RONDA_IMAGE=…:latest` (o lo sha nuovo) e Redeploy.

Tornando a un'immagine di prima della 4D (assegnazioni, webhook di progetto, mail personali), il codice
vecchio ignora le colonne nuove: le attività degli utenti ancora nell'outbox non corrispondono a nessun
trigger delle sue regole e si scartano, le mail personali ancora in coda falliscono ("the channel was
deleted"), e i webhook di progetto compaiono tra i canali dell'organizzazione finché si torna avanti.

Tornando a un'immagine di prima della 4E (server MCP), `/mcp` risponde `404`: le chiavi e il loro
registro restano nel database, inutilizzati; le righe di cronologia scritte via API key mostrano l'azione
senza "via API key" né la nota.

## Chiavi API e server MCP

- **Revoca d'urgenza di una chiave** (persa, finita in un repository, un client che fa cose strane): il
  proprietario la revoca da Settings → API keys, l'admin dell'istanza da `/admin/api-keys`; la revoca vale
  dalla richiesta successiva. Se la dashboard non è raggiungibile, dalla chiave stessa:

  ```sh
  docker exec -it $DB psql -U postgres -d ronda   # poi, incollando la chiave al posto di <chiave>:
  update api_keys set revoked_at = now() where token_hash = encode(sha256('<chiave>'::bytea), 'hex');
  ```

  Tutte le chiavi di un utente: `update api_keys set revoked_at = now() where revoked_at is null and
  user_id = (select id from users where email = '<email>');`. Per chiudere il server MCP a tutti, revoca
  tutte le chiavi: `update api_keys set revoked_at = now() where revoked_at is null;` (la dashboard
  continua a funzionare).
- **Registro delle chiamate**: ognuno vede le ultime 100 delle sue chiavi in Settings → API keys →
  Activity; il worker tiene 30 giorni (`api.prune`). Per una chiave, con l'esito di ogni chiamata
  (`ok`, `error` per input sbagliato o non trovato, `denied` per permesso, `limited` per rate limit):

  ```sh
  docker exec $DB psql -U postgres -d ronda -c "select c.ts, c.tool, c.outcome, c.duration_ms, p.slug
    from api_key_calls c left join projects p on p.id = c.project_id
    where c.api_key_id = (select id from api_keys where name = '<nome>' and user_id = (select id from users where email = '<email>'))
    order by c.ts desc limit 50"
  ```

  Le modifiche alle issue fatte via chiave sono nella cronologia della issue ("via API key <nome>", con
  la nota); le richieste senza chiave valida non hanno righe (non c'è una chiave): le conta il limite per
  IP in memoria, e i `401` sono nei log di `web`.

## Aggiornare il database

L'immagine `timescale/timescaledb-ha` è fissata per tag e digest. Per un aggiornamento di TimescaleDB
(una versione patch o minor, stesso Postgres):

1. Backup (**Backup Now**) e prova di ripristino del backup (sotto) se l'aggiornamento è minor.
2. Cambia l'immagine della risorsa database e riavviala.
3. Aggiorna le estensioni, come superuser, con una connessione nuova (`-X`: niente `.psqlrc`; `ALTER
   EXTENSION timescaledb UPDATE` deve essere il primo comando della sessione):

   ```sh
   docker exec $DB psql -X -U postgres -d ronda -c "alter extension timescaledb update"
   docker exec $DB psql -X -U postgres -d ronda -c "alter extension timescaledb_toolkit update"
   docker exec $DB psql -U postgres -d ronda -Atc "select extname, extversion from pg_extension"
   ```

4. Riavvia la risorsa Compose. Un cambio di versione major di Postgres (17 → 18) è un'altra cosa:
   dump e ripristino in una risorsa nuova, da pianificare a parte.

## Backup e ripristino

I backup sono quelli programmati della risorsa database di Coolify (ogni notte, su S3; configurazione
in [`deploy.md`](deploy.md), Backup e ripristino). Ogni tanto, e dopo ogni aggiornamento del database:

- controlla nella scheda Backups che l'ultimo sia `success` e abbia una dimensione plausibile;
- **prova un ripristino** in `ronda_restored` con la procedura di `deploy.md` (passi 1–6), senza metterlo
  in uso, poi cancella `ronda_restored`.

Un ripristino vero segue la stessa procedura fino al passo 7, che scambia i nomi dei database. Gli eventi
ricevuti tra il backup e il ripristino sono persi.

## Retention, Storage e Usage

**Retention** (area admin, `/admin/retention`, solo per l'admin dell'istanza): giorni per tipo di dato,
per tutta l'istanza.

| Dato | Default | Limiti |
|---|---|---|
| Span | 7 | 1–30 |
| Eventi e sessioni, transaction, log, check-in, aggregati al minuto | 30 | 7–90 |
| Aggregati orari | 395 | 30–400 |
| Aggregati giornalieri | 395 | 90–800 |

- Ogni livello di aggregato dura almeno quanto quello sotto.
- **Allungarla** non cancella niente e si applica subito alle policy; i dati già cancellati non tornano.
- **Accorciarla** chiede la password e mostra prima quanto cancellerà la prossima esecuzione delle
  policy (entro un giorno): la stima viene dalla dimensione dei chunk oltre il nuovo limite. Non si
  annulla.
- Non c'è retention per progetto: per liberare spazio da un progetto solo, si cancella il progetto.

**Storage** (`/admin/storage`): spazio di ogni hypertable e aggregato (totale, compresso, non compresso,
rapporto, chunk e periodo coperto) e del database. Da guardare una volta alla settimana:

- il **non compresso** di una hypertable dovrebbe essere più o meno un giorno di dati: se cresce, la
  compressione non sta girando (sotto, job);
- il **periodo coperto** di una hypertable non deve superare la sua retention di più di un giorno: se
  lo fa, la retention non sta girando;
- lo spazio del database contro il disco del server: con la crescita attuale, quanti giorni restano.

**Usage** (Settings → Usage di ogni progetto): item salvati e scartati, per motivo e fonte. Un avviso
in testa dice che nelle ultime 24 ore ingest ha scartato dati per il limite al minuto (`rate_limited`:
alza il limite della categoria nelle impostazioni del progetto, o abbassa il campionamento dell'app) o
per timestamp troppo vecchi (`too_old`: l'orologio dell'host o una coda offline svuotata tardi).

## Quando qualcosa non va

| Sintomo | Dove guardare | Cosa fare |
|---|---|---|
| `ingest` `unhealthy` | log di ingest; `/healthz` è `503` prima del caricamento di schema e chiavi e dopo una scrittura fallita | database irraggiungibile o password di `ronda_ingest` sbagliata (`RONDA_DATABASE_URL`); `schema not ready, missing or not granted: …` vuol dire una migrazione non eseguita o un `GRANT` mancante |
| `web` o `worker` `unhealthy` al primo avvio | log del servizio | `the timescaledb_toolkit extension is missing`: esegui `db-setup.sql`; un errore di migrazione: leggi quale e fermati prima di riprovare |
| `worker` `unhealthy` dopo ore | log del worker | l'heartbeat dei tick è più vecchio di 2 minuti: il processo è bloccato o il database non risponde; un riavvio del servizio lo riparte |
| SDK che ricevono `429` | Usage del progetto | limite al minuto della categoria troppo basso: alzalo nelle impostazioni del progetto |
| SDK che ricevono `503` | log di ingest, `/metrics` | buffer pieno o database lento: guarda il carico del database e i job (sotto). Un progetto che da solo occupa tre quarti del buffer riceve lui i `503`, gli altri continuano: se è un progetto vero con picchi, alza `RONDA_BUFFER_ROWS` |
| Eventi persi (`ronda_ingest_events_dropped_total` > 0) | log di ingest, `dropping batch after retries` | il database è stato irraggiungibile più a lungo dei retry: guarda i log del database in quell'intervallo |
| `dropping rows the database refused` nei log di ingest | il progetto e l'errore nella stessa riga | il database ha rifiutato le righe di un envelope (un valore fuori misura, un progetto appena cancellato): si perde solo quell'envelope. Ripetuto per lo stesso progetto, guarda cosa manda il suo SDK |
| Un utente non riesce a fare login: "Too many login attempts" | — | 20 login falliti in un'ora per quella email, da qualunque indirizzo (il browser da cui ha già fatto login con quella email non li conta: che usi quello), o 30 al minuto dal suo indirizzo: aspetta, o cerca chi prova la sua password |
| Tutti ricevono "Too many login attempts", manca l'header HSTS, gli IP delle chiavi sono tutti uguali | `docker inspect coolify-proxy -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}'` | l'IP del proxy di Coolify è cambiato (un aggiornamento di Coolify lo ricrea): aggiorna `RONDA_WEB_TRUSTED_PROXIES` e `RONDA_INGEST_TRUSTED_PROXIES` e fai Redeploy |
| Un utente non riceve le mail di assegnazione o di cambio di stato | le consegne con `user_id` (`select status, last_error from alert_deliveries where user_id = <id> order by id desc limit 5`) | le sue preferenze (Account → Notifications), il silenziamento dell'organizzazione, o non è più membro: `last_error` lo dice. Chi fa l'azione non riceve mai la propria |
| Un webhook di progetto non riceve nulla | Impostazioni del progetto → Notifications, ultime consegne | come per i canali: `last_error`, "Send test notification"; gli eventi scelti decidono cosa riceve, "new issue" sempre |
| Grafici vuoti o fermi, liste piene | job degli aggregati (sotto) | un refresh che fallisce: il messaggio è in `job_errors` |
| Nessun alert | Alerts dell'organizzazione e regola del progetto; consegne `failed` | `last_error` della consegna dice perché (URL rifiutato, SMTP, 4xx del webhook); "Send test notification" prova il canale |
| Monitor sempre `unknown` | worker | senza worker gli stati non si calcolano |
| Un client MCP riceve `401` | Settings → API keys: la chiave è revocata o scaduta | una chiave nuova; con Claude Code, `claude mcp remove ronda` e il comando del dialog. Se il client chiede un login OAuth, l'header `Authorization` non arriva: controlla la configurazione (`docs/mcp.md`) |
| Un client MCP riceve `429` | log di `web`, registro della chiave | 120 chiamate al minuto per chiave, 20 scritture; 20 tentativi falliti al minuto per IP: un client in loop, o un proxy non fidato (`RONDA_WEB_TRUSTED_PROXIES`) che fa sembrare tutti lo stesso IP |
| Disco che si riempie | Storage | compressione o retention ferme (job), o un progetto che manda più del previsto (Usage) |

**Job di TimescaleDB** (refresh degli aggregati, compressione, retention):

```sh
docker exec $DB psql -U postgres -d ronda -c "select j.proc_name, j.hypertable_name, s.last_run_status, s.last_successful_finish, s.total_failures
  from timescaledb_information.jobs j join timescaledb_information.job_stats s using (job_id)
  where s.last_run_status <> 'Success' or s.total_failures > 0 order by 1, 2"
docker exec $DB psql -U postgres -d ronda -c "select job_id, proc_name, finish_time, err_message from timescaledb_information.job_errors order by finish_time desc limit 10"
```

Una riga nella prima query è un job che fallisce; la seconda dice perché.

**Log:** in JSON su stdout, in Coolify (Logs di ogni servizio) o con `docker logs`. La prima riga di
ogni processo ha la versione.

## Comandi da console

Dal container di `web` (stesso binario per `worker`):

```sh
# Organizzazione, progetto e chiave DSN, con lo stesso codice della UI (--owner per un'organizzazione nuova)
docker exec $WEB ronda-web ronda:project:create --org=Acme --owner=tu@example.com --project=Shop --platform=laravel [--origins=https://app.example.com]

# Unire issue di un progetto: restano nella più vecchia
docker exec $WEB ronda-web ronda:issues:merge --project=<id> --issues=<id>,<id>

# Un giro di valutazione dei monitor, outbox e consegne degli alert, subito
docker exec $WORKER ronda-web ronda:alerts:run

# Stato delle migrazioni
docker exec $WEB ronda-web migrate:status

# Job falliti della coda (mail, cancellazione dei progetti) e loro riesecuzione
docker exec $WORKER ronda-web queue:failed
docker exec $WORKER ronda-web queue:retry all
```

Dal database:

```sh
# Progetti con più gruppi di span (tetto RONDA_MAX_SPAN_GROUPS)
docker exec $DB psql -U postgres -d ronda -Atc "select project_id, count(*) from span_groups group by 1 order by 2 desc limit 5"

# Password di ronda_ingest (la stessa va in RONDA_DATABASE_URL, poi riavvia ingest)
docker exec $DB psql -U postgres -d ronda -c "alter role ronda_ingest login password '<nuova-password>'"
```

**Utenti:** Users (`/admin/users`) elenca gli account con organizzazioni, ultimo accesso e 2FA. Un
utente entra solo su invito di un'organizzazione; per toglierlo, lo si rimuove dalle organizzazioni.
