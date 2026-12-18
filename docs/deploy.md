# Deploy di Ronda su Coolify

Guida da eseguire nell'ordine: la sequenza in breve è la prima sezione, i dettagli seguono. Le decisioni dietro ogni passo sono in
[`docs/architecture.md`](architecture.md#deploy-su-coolify); tutto quello che si può provare senza
Coolify è stato provato in locale con `deploy/compose.local.yml` e `deploy/restore-test.sh`. Quello che
dipende da Coolify è segnato con **Verifica** ed elencato in fondo.

Tre servizi in una risorsa Docker Compose, con la stessa immagine:

| Servizio | Comando | Rete |
|---|---|---|
| `ingest` | `ronda-ingest` | dominio pubblico in HTTPS tramite il proxy di Coolify |
| `web` | `ronda-web ronda:web` | dominio pubblico in HTTPS tramite il proxy di Coolify: la dashboard e il server MCP su `/mcp` |
| `worker` | `ronda-web ronda:worker` | nessuna porta |

Il database è una risorsa separata di Coolify. Tutto è pubblico, dietro il proxy di Coolify: nessuna
VPN, nessuna porta pubblicata sull'host.

## Il primo deploy, in ordine

La sequenza completa; ogni passo rimanda alla sezione con i dettagli. L'ordine conta: la risorsa
Compose scarica un'immagine che la CI deve aver già pubblicato, e le variabili del deploy nella CI
esistono solo dopo la risorsa.

1. **GitHub: repository e immagine.**
   - Il repository **privato** su GitHub (`git@github.com:<owner>/ronda.git`). Il workflow `ci`
     (`.github/workflows/ci.yml`) gira sui runner di GitHub a ogni push: test con TimescaleDB,
     govulncheck, controlli del frontend, `npm audit`, e su un push l'immagine
     `ghcr.io/<owner>/ronda:<sha>` più `:latest` su `main`, nel GitHub Container Registry con il
     `GITHUB_TOKEN` del workflow (niente segreti da configurare).
   - Aspetta il workflow verde in Actions. Il pacchetto `ronda` (profilo → Packages) è privato come il
     repository e collegato a lui.
2. **GitHub: token di lettura** per il server: un personal access token (classic) con il solo scope
   `read:packages`, e login del server a `ghcr.io` ([1. Requisiti](#1-requisiti)).
3. **Coolify: risorsa database** con l'immagine fissata, `PGDATA` e `--user root`, la memoria, il
   setup con `deploy/db-setup.sql` e il test di persistenza ([2. Risorsa database](#2-risorsa-database)).
4. **Coolify: risorsa Compose** con `deploy/compose.yml`, "Connect To Predefined Network", le
   variabili di `deploy/ronda.env.example` e i domini della dashboard e di ingest
   ([3. Risorsa Compose](#3-risorsa-compose)). Al primo avvio `web` e `worker` eseguono le migrazioni;
   `ingest` aspetta il passo 6.
5. **Dashboard pubblica e primo utente:** appena `web` è `healthy`, controlla il dominio e registra il
   primo utente, che diventa admin dell'istanza, con il link di setup che `web` scrive nel suo log
   ([4. Dashboard pubblica](#4-dashboard-pubblica)).
6. **Primo avvio:** password di `ronda_ingest` e riavvio di `ingest`, organizzazione, 2FA, mail di
   prova ([5. Primo avvio](#5-primo-avvio)).
7. **Proxy fidati:** restringi `RONDA_INGEST_TRUSTED_PROXIES` e `RONDA_WEB_TRUSTED_PROXIES` all'IP del
   proxy di Coolify (passo 3.5), poi Redeploy.
8. **Smoke test** con la sandbox ([6. Smoke test](#6-smoke-test)) e **monitoraggio** con Uptime Kuma
   ([7. Monitoraggio](#7-monitoraggio)).
9. **Backup** verso S3 e prova di ripristino del primo backup ([8. Backup e ripristino](#8-backup-e-ripristino)).
10. **GitHub: segreti del deploy** nell'environment `production` (Settings → Environments → New
    environment `production`; se vuoi, "Required reviewers" e "Deployment branches: main"):
    `COOLIFY_WEBHOOK` (Coolify → risorsa Compose → Webhooks; un URL `https`) e `COOLIFY_TOKEN` (Coolify
    → Keys & Tokens → API tokens, permesso di deploy). Prova il workflow manuale **deploy** (Actions →
    deploy → Run workflow, su `main`) ([9. Aggiornamento e rollback](#9-aggiornamento-e-rollback)).
11. **Progetti e SDK:** limiti, SDK, retention, spazio ([9b](#9b-progetti-sdk-e-spazio)), poi le app,
    una alla volta ([10. Migrazione da GlitchTip](#10-migrazione-da-glitchtip)).
12. **Da verificare su Coolify:** l'elenco [in fondo](#da-verificare-su-coolify), durante i passi sopra.
13. **I gate**, in ordine: [`docs/gates.md`](gates.md).

Le operazioni ricorrenti dopo il primo deploy (aggiornamenti, rollback, backup, retention, cosa
guardare quando qualcosa non va) sono in [`docs/operations.md`](operations.md).

## 1. Requisiti

- Un server collegato a Coolify (v4), con almeno 2 GB di RAM: 1 GB al database, il resto ai servizi.
- Il repository su GitHub con il workflow `ci` verde su `main` (l'immagine `ghcr.io/<owner>/ronda`).
- Un **personal access token (classic)** con il solo scope `read:packages` (GitHub → Settings →
  Developer settings → Personal access tokens → Tokens (classic); i token fine-grained non leggono il
  Container Registry), con una scadenza da ricordare. Sul server, come l'utente che esegue Docker per
  Coolify:

  ```sh
  docker login ghcr.io -u <utente-github> --password-stdin   # incolla il token, poi Ctrl-D
  ```

  **Verifica** che Coolify usi queste credenziali per scaricare l'immagine (altrimenti aggiungile in
  Coolify, se la versione ha una sezione per i registry privati).
- Due domini con un record DNS verso il server: uno per la dashboard (es. `ronda.example.com`, che
  serve anche il server MCP su `/mcp`) e uno per ingest (es. `ingest.example.com`, l'host dei DSN).
- Un account SMTP per le mail (reset, inviti, alert) e un bucket S3 per i backup.

## 2. Risorsa database

1. **New Resource → Databases → PostgreSQL.** Nella configurazione:
   - **Image**: `timescale/timescaledb-ha:pg17.12-ts2.32.3-r638.1@sha256:92e315f96bfcaa0cf2a9d59040c92529fb7960d457a6485b6e9df7b45a72de14` (tag e digest fissati: cambiali solo con un
     aggiornamento pianificato, dopo un backup; se Coolify non accetta la forma con `@sha256:`, metti il
     solo tag e confronta il digest con `docker image inspect --format '{{index .RepoDigests 0}}'`);
   - **Username** `postgres` (superuser), **Password** lunga e casuale, **Initial Database** `ronda`;
   - nessuna porta pubblicata, **Make it publicly available** spento.
2. **Volume e utente.** Coolify monta il volume su `/var/lib/postgresql/data`. L'immagine invece tiene i
   dati in `/home/postgres/pgdata/data`, fuori dal volume: con la configurazione predefinita i dati
   finirebbero nel container e si perderebbero alla prima ricreazione (provato in locale). E l'immagine
   gira come `postgres` (uid 1000), che non può scrivere nel volume appena creato, di proprietà di
   `root` (provato in locale: Postgres non parte). Quindi:
   - variabile `PGDATA=/var/lib/postgresql/data/pgdata` (nella sezione Environment Variables della
     risorsa, se c'è, oppure in **Custom Docker Options** con `--env PGDATA=/var/lib/postgresql/data/pgdata`);
   - in **Custom Docker Options** aggiungi `--user root`: l'entrypoint dell'immagine crea `PGDATA` per
     `postgres` e avvia il server come `postgres`, non come `root`.

   **Provato su Coolify 4.7:** la variabile `PGDATA` passa, ma `--user root` nelle Custom Docker Options
   viene ignorato (il container gira come `postgres` e il log dice `mkdir: cannot create directory
   '/var/lib/postgresql/data/pgdata': Permission denied`). Usa quindi l'immagine di ripiego
   `deploy/db.Dockerfile` (stessa immagine, con la cartella del volume già di `postgres` e `PGDATA`
   impostato): la pubblica il workflow manuale **db-image** (Actions → db-image → Run workflow) come
   `ghcr.io/<owner>/ronda-db:pg17.12-ts2.32.3`, privata come l'altra e letta con lo stesso login del
   server. Mettila come **Image** della risorsa, senza le opzioni sopra.
3. **Memoria.** Nei limiti della risorsa metti 1 GB (o 512 MB su un server piccolo) e in **Custom
   PostgreSQL Configuration**:

   ```ini
   # 1 GB (tra parentesi: 512 MB)
   shared_buffers = 256MB            # (128MB)
   effective_cache_size = 768MB      # (384MB)
   work_mem = 4MB                    # (2MB)
   maintenance_work_mem = 64MB       # (32MB)
   max_connections = 50
   max_worker_processes = 16
   timescaledb.max_background_workers = 8
   ```

   Le connessioni servono a `web`, `worker` (i loro pool) e `ingest` (al massimo 4).
4. **Avvia** la risorsa e annota il nome del container (l'UUID della risorsa): è anche l'hostname con cui
   la Compose la raggiunge.
5. **Setup, una volta.** Copia `deploy/db-setup.sql` sul server e, con una password nuova per l'owner
   (letta senza eco, così non resta nella history della shell):

   ```sh
   DB=<container-del-database>
   read -rs RONDA_PASSWORD   # la password di ronda, poi Invio
   docker exec -i $DB psql -U postgres -d ronda -v ronda_password="$RONDA_PASSWORD" -f - < db-setup.sql
   unset RONDA_PASSWORD
   ```

   Crea le estensioni `timescaledb` e `timescaledb_toolkit`, il ruolo `ronda` (owner del database,
   `LOGIN`, né superuser né `CREATEROLE`) e il ruolo `ronda_ingest` (`NOLOGIN` fino al primo avvio).
   Si può rieseguire.
6. **Test di persistenza, subito:**

   ```sh
   docker exec $DB psql -U postgres -d ronda -Atc "show data_directory"   # /var/lib/postgresql/data/pgdata
   docker exec $DB psql -U postgres -d ronda -c "create table persistence_check(x int); insert into persistence_check values (1)"
   ```

   Poi **Restart** della risorsa, e anche **Redeploy** (che ricrea il container), e dopo ognuno:

   ```sh
   DB=<nuovo-nome-se-cambia>
   docker exec $DB psql -U postgres -d ronda -Atc "select count(*) from persistence_check"   # 1
   docker exec $DB psql -U postgres -d ronda -c "drop table persistence_check"
   ```

   Se la tabella sparisce, i dati non sono nel volume: non andare avanti.

## 3. Risorsa Compose

1. **New Resource → Docker Compose Empty** e incolla `deploy/compose.yml` (oppure **Public/Private
   Repository** con build pack **Docker Compose** e percorso `/deploy/compose.yml`: la Compose usa solo
   `image`, quindi Coolify non compila niente).
2. Nelle impostazioni della risorsa attiva **Connect To Predefined Network**: i servizi raggiungono il
   database con l'hostname del suo container.
3. **Environment Variables**: copia tutte le variabili di `deploy/ronda.env.example` con i valori veri:
   - `RONDA_IMAGE=ghcr.io/<owner>/ronda:latest`;
   - `APP_KEY`, generata una volta e conservata (cambiarla rende illeggibili i segreti 2FA e i canali di
     alert):

     ```sh
     docker run --rm ghcr.io/<owner>/ronda:latest ronda-web key:generate --show
     ```

   - `DATABASE_URL` con `ronda` e `RONDA_DATABASE_URL` con `ronda_ingest`, entrambi verso
     `<container-del-database>:5432/ronda`;
   - `APP_URL=https://ronda.example.com` (senza `/` finale); `RONDA_INGEST_URL=https://ingest.example.com`;
   - `RONDA_INGEST_TRUSTED_PROXIES` e `RONDA_WEB_TRUSTED_PROXIES`, obbligatorie: al primo avvio metti
     provvisoriamente la sottorete del passo 5, poi restringila.
4. **Domini pubblici**: nel servizio `web` imposta il dominio `https://ronda.example.com`
   (`SERVICE_FQDN_WEB_8080` indica a Coolify la porta 8080), lo stesso di `APP_URL`, l'unico host a cui
   `web` risponde in produzione; nel servizio `ingest` il dominio `https://ingest.example.com`
   (`SERVICE_FQDN_INGEST_8090`, porta 8090). `worker` resta senza dominio. Se Coolify non legge la porta
   dalla variabile, scrivila nel dominio: `https://ronda.example.com:8080` e
   `https://ingest.example.com:8090` (Coolify instrada su quella porta e pubblica il dominio sulla 443).
5. **Proxy fidati**, per entrambi i servizi solo il proxy di Coolify (senza, ogni browser condivide un
   solo limite per IP in ingest, e ogni utente un solo limite di login e di tentativi falliti su `/mcp`
   in web). Al primo avvio la sottorete della rete di Coolify, poi (sequenza, passo 7) l'IP del container
   del proxy come `/32`, così nessun altro container sulla rete di Coolify può fingersi un client:

   ```sh
   docker network inspect coolify -f '{{range .IPAM.Config}}{{.Subnet}}{{end}}'                  # primo avvio
   docker inspect coolify-proxy -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}'   # poi: l'IP sulla rete coolify, come /32
   ```

   L'IP del proxy può cambiare quando Coolify lo ricrea (un suo aggiornamento): allora la dashboard non
   vede più gli IP dei client, tutti condividono i limiti di login e manca l'header HSTS. Ricontrollalo
   dopo ogni aggiornamento di Coolify (`docs/operations.md`).

6. Il primo avvio di `ingest` aspetta il passo 5 (password di `ronda_ingest`): finché non riesce a
   collegarsi resta `unhealthy` e riprova da solo.

## 4. Dashboard pubblica

`web` non pubblica porte sull'host: lo raggiunge solo il proxy di Coolify, dal dominio del passo 3.4.
Appena `web` è `healthy`, dal tuo computer:

```sh
curl -s https://ronda.example.com/healthz                                   # {"status":"ok"}
curl -sI https://ronda.example.com/login | grep -i strict-transport-security  # HSTS: il proxy è fidato
```

Poi **registra il primo utente**, che diventa admin dell'istanza: apri
`https://ronda.example.com/register`. In produzione la pagina chiede il link di setup: `web` lo scrive
nel suo log (Coolify → servizio `web` → Logs, la riga `registration is open`, con l'URL
`https://ronda.example.com/register?token=…`) e cambia a ogni riavvio. Aprilo e crea l'account: chi
non ha il log non può registrarsi, anche se arriva prima di te. Dopo il primo utente la registrazione è
chiusa e si entra solo su invito.

La dashboard è su internet: login e sfida 2FA hanno limiti per IP (30 login falliti al minuto, per /64
in IPv6), per email (20 l'ora: il browser che ha già fatto login con quell'email non lo conta, così chi
conosce l'email non ti chiude fuori) e per utente; i reset della password 3 l'ora per email; le sessioni
scadono dopo 7 giorni senza richieste. Attiva la **2FA** (passo 5.4) per l'admin e chiedila a chi
inviti.

Niente CDN in modalità proxy davanti ai domini (per esempio la nuvola arancione di Cloudflare): il proxy
di Coolify vedrebbe gli IP del CDN, e tutti i client condividerebbero i limiti per IP. DNS soltanto.

Il proxy di Coolify passa `X-Forwarded-For` e `X-Forwarded-Proto`: con `RONDA_WEB_TRUSTED_PROXIES` giusto
la dashboard vede HTTPS (cookie `Secure`, HSTS) e l'IP del client per i rate limit. La versione in
esecuzione si legge nel footer della dashboard, dopo il login, e nella prima riga di log di `web`
(`ronda starting`); `/healthz`, pubblico, non la dice.

## 5. Primo avvio

1. Quando `web` e `worker` sono `healthy`, le migrazioni sono state eseguite (una volta sola, anche se
   partono insieme) e `ronda_ingest` ha i suoi permessi. Dagli login e password, in una sessione
   interattiva (`\password` chiede la password senza eco e non la scrive nei log):

   ```sh
   docker exec $DB psql -U postgres -d ronda -c "alter role ronda_ingest login"
   docker exec -it $DB psql -U postgres -d ronda -c '\password ronda_ingest'
   ```

   La stessa password va in `RONDA_DATABASE_URL`. Riavvia `ingest` e attendi `healthy`.
2. Il primo utente l'hai registrato al passo 4 (se non l'hai fatto, fallo ora da
   `https://ronda.example.com/register`).
3. Dopo la registrazione la dashboard chiede la prima **organizzazione**: creala.
4. Attiva la **2FA** dal menu dell'account (Two-factor authentication → Set up): chiede la password,
   poi il codice dell'app; conserva i codici di recupero.
5. In **Alert channels** c'è il canale "Owners and admins": premi **Send test notification**, deve
   arrivare la mail.

## 6. Smoke test

1. Crea un progetto (Laravel) dalla dashboard e copia il DSN, `https://<chiave>@ingest.example.com/<id>`.
   Ingest ricarica le chiavi ogni 30 secondi: aspetta mezzo minuto prima di inviare.
2. Dalla tua macchina, con la sandbox del repository (Docker; l'app Laravel con MySQL e Postgres, job,
   comandi, scheduler e log):

   ```sh
   SANDBOX_DSN=https://<chiave>@ingest.example.com/<id> tools/sandbox/capture-laravel.sh
   ```

   Per un frontend, un progetto JavaScript con l'origine `http://127.0.0.1:4173` tra quelle consentite e
   la sandbox Vue (Playwright; `SANDBOX_LARAVEL_DSN` manda la parte Laravel al progetto Laravel, per una
   trace distribuita tra i due progetti):

   ```sh
   cd tools/sandbox && SANDBOX_DSN=https://<chiave-js>@ingest.example.com/<id-js> \
     SANDBOX_LARAVEL_DSN=https://<chiave>@ingest.example.com/<id> node capture-vue.mjs
   ```

3. Controlla: le issue nella pagina del progetto; la mail di alert (entro 20 secondi, il riepilogo delle
   nuove issue); e

   ```sh
   curl -s https://ingest.example.com/metrics | grep -v '^#'   # events_written > 0, dropped 0
   ```

4. Risolvi una issue e rilancia la sandbox: deve arrivare la mail di regressione.

## 7. Monitoraggio

Con Uptime Kuma, da qualunque posto (tutti gli URL sono pubblici):

| Monitor | Tipo | URL | Allarme |
|---|---|---|---|
| Ingest | HTTP(s) | `https://ingest.example.com/healthz` | non 200: ingest fermo o database irraggiungibile |
| Dashboard e server MCP | HTTP(s) | `https://ronda.example.com/healthz` | non 200: web fermo o database irraggiungibile |
| Eventi persi | HTTP(s) - Keyword | `https://ingest.example.com/metrics`, parola `ronda_ingest_events_dropped_total 0` | la parola manca: ingest ha perso eventi |

Intervallo 60 secondi. Note:

- `/healthz` di ingest segnala il database solo dopo una scrittura fallita (senza traffico non lo
  interroga); per questo serve anche il monitor della dashboard, che interroga il database a ogni
  controllo.
- I contatori di `/metrics` ripartono da zero quando ingest si riavvia: un evento perso prima di un
  riavvio resta nei log (`dropping batch after retries`, o `dropping rows the database refused` per
  le righe che il database rifiuta). `/metrics` è pubblico e contiene solo cinque contatori (righe
  scritte e perse): dicono il volume di traffico, nient'altro.
- Il worker non ha porte: il suo stato è l'healthcheck del container (heartbeat dei tick più vecchio di
  2 minuti → `unhealthy`), visibile in Coolify.

- La pagina **Usage** di ogni progetto (Settings → Usage) dice cosa è arrivato e cosa si è perso
  prima di arrivare al database: gli item salvati per categoria e quelli scartati, per motivo e fonte
  (gli SDK con i loro client report, o ingest: `rate_limited`, `too_old`, …), con un avviso in testa se
  nelle ultime 24 ore ingest ha scartato dati per il limite al minuto o per timestamp troppo vecchi.
  `/metrics` conta i batch persi dopo l'accettazione; Usage gli scarti voluti, prima.

**Gate della fase 1:** due settimane senza eventi persi, con il monitor "Eventi persi" sempre verde;
cosa guardare ogni giorno è in [`docs/gates.md`](gates.md).

## 8. Backup e ripristino

Il database si salva con i backup programmati della risorsa database di Coolify, verso uno storage S3.
TimescaleDB vuole che il ripristino sia racchiuso tra `timescaledb_pre_restore()` e
`timescaledb_post_restore()`: Coolify non lo fa da solo, quindi il ripristino si fa a mano, con i
comandi qui sotto. `deploy/restore-test.sh` prova la stessa procedura in locale.

### Configurare i backup

1. Prepara un bucket dedicato: un dump contiene hash delle password, email, sessioni, canali di alert
   e tutta la telemetria. Il bucket è privato (**Block Public Access**), cifrato lato server, con il
   versioning (o object lock), e la access key vale solo per quel bucket, con lettura e scrittura ma
   senza cancellazione: una chiave rubata non svuota i backup. `APP_KEY` non sta nel bucket: conservala
   altrove (un password manager), perché senza di lei i segreti cifrati di un backup sono illeggibili.
2. In Coolify, **Settings → S3 Storages → Add**: endpoint, bucket, regione, access key e secret del
   bucket. Premi **Validate Connection**.
3. Nella risorsa database, scheda **Backups → Add**:
   - **Frequency**: `0 3 * * *` (ogni notte alle 3);
   - **Databases to backup**: `ronda` (un database specifico, non "All": Coolify usa allora
     `pg_dump --format=custom`, che si ripristina con `pg_restore`);
   - **Save to S3** attivo, con lo storage del punto 1;
   - **Number of backups to keep**: 14 in locale e 30 su S3 (i dati più vecchi di 30 giorni la
     retention di TimescaleDB li ha già cancellati).
4. Premi **Backup Now** e controlla nella lista che il backup sia `success` e abbia una dimensione
   plausibile.
5. **Prova subito il ripristino del primo backup** (sotto, in un database `ronda_restored`) e controlla
   che i `GRANT` di `ronda_ingest` ci siano (passo 6 del ripristino). Se mancano, Coolify esegue
   `pg_dump` con `--no-acl --no-owner`: in quel caso fermati, perché un ripristino perderebbe i
   permessi di `ronda_ingest` e la proprietà delle tabelle di `ronda`, e il backup va fatto in altro
   modo (vedi "Da verificare su Coolify").

### Ripristinare un backup

Si ripristina sempre in un database nuovo (`ronda_restored`), si controlla, e solo dopo si scambiano i
nomi: il database in uso resta intatto finché il ripristino non è verificato.

1. **Scarica il backup** in una cartella leggibile solo da te. Dalla scheda Backups copia il percorso
   del file su S3, poi sul server:

   ```sh
   umask 077; RESTORE=$(mktemp -d)
   aws s3 cp s3://<bucket>/<percorso>/pg-dump-ronda-<data>.dmp $RESTORE/ronda.dmp \
     --endpoint-url <endpoint>
   ```

   (oppure scaricalo dalla console dello storage S3, o prendi l'ultimo backup locale dal percorso che
   Coolify mostra nella stessa scheda).

2. **Copialo nel container del database** (il nome è l'UUID della risorsa, `docker ps` lo mostra):

   ```sh
   DB=<container-del-database>
   docker cp $RESTORE/ronda.dmp $DB:/tmp/ronda.dmp
   docker exec -u root $DB chmod 600 /tmp/ronda.dmp
   ```

3. **Crea il database di destinazione e prepara TimescaleDB** (come superuser):

   ```sh
   docker exec -i $DB psql -U postgres -v ON_ERROR_STOP=1 <<'SQL'
   drop database if exists ronda_restored with (force);
   create database ronda_restored owner ronda;
   \c ronda_restored
   create extension if not exists timescaledb;
   select timescaledb_pre_restore();
   SQL
   ```

4. **Ripristina:**

   ```sh
   docker exec $DB pg_restore -U postgres -d ronda_restored --exit-on-error /tmp/ronda.dmp
   ```

   Gli avvisi di `pg_dump`/`pg_restore` sui vincoli circolari di `continuous_agg` sono normali per
   TimescaleDB. Il ripristino va fatto come superuser: TimescaleDB non lascia ricreare i chunk al ruolo
   `ronda` (provato: `permission denied for schema _timescaledb_internal`). Le funzioni e gli indici del
   dump girano quindi come superuser: dopo una sospetta compromissione della dashboard, ripristina un
   backup di prima.

5. **Chiudi il ripristino e ridai i permessi sul database**, che un dump del solo contenuto non porta:

   ```sh
   docker exec -i $DB psql -U postgres -d ronda_restored -v ON_ERROR_STOP=1 <<'SQL'
   select timescaledb_post_restore();
   grant connect, temporary on database ronda_restored to ronda_ingest;
   SQL
   ```

6. **Controlla** (le stesse verifiche di `deploy/restore-test.sh`):

   ```sh
   docker exec -i $DB psql -U postgres -d ronda_restored -At <<'SQL'
   select hypertable_name, compression_enabled from timescaledb_information.hypertables;
   select proc_name, hypertable_name, next_start from timescaledb_information.jobs where hypertable_name is not null;
   select count(*) from information_schema.column_privileges where grantee = 'ronda_ingest';
   select pg_get_userbyid(relowner), count(*) from pg_class where relnamespace = 'public'::regnamespace group by 1;
   select (select count(*) from events) as events, (select count(*) from issues) as issues, (select count(*) from users) as users;
   SQL
   ```

   Devono esserci 8 hypertable (tutte con la compressione tranne `client_outcomes`), 60 job (per ogni
   hypertable compressione e retention, per ognuno dei 15 aggregati refresh, compressione e retention,
   più la retention di `client_outcomes`) con un `next_start`, circa 220 permessi per colonna di
   `ronda_ingest`, tutte le tabelle di proprietà di `ronda`, e conteggi plausibili.

7. **Metti in uso il database ripristinato.** Ferma la risorsa Compose di Ronda (Stop), poi:

   ```sh
   docker exec -i $DB psql -U postgres -v ON_ERROR_STOP=1 <<'SQL'
   alter database ronda rename to ronda_broken;
   alter database ronda_restored rename to ronda;
   grant connect, temporary on database ronda to ronda_ingest;
   SQL
   ```

   Riavvia la risorsa Compose (Start): `web` e `worker` eseguono le migrazioni mancanti, se il backup
   era di una versione precedente. Quando tutto funziona, cancella `ronda_broken` e il dump, nel
   container e sull'host:

   ```sh
   docker exec $DB rm /tmp/ronda.dmp; rm -r $RESTORE
   ```

Gli eventi ricevuti tra il backup e il ripristino sono persi; gli SDK non li rimandano.

### Prova in locale

La stessa configurazione, su questa macchina, con l'immagine costruita qui (`deploy/compose.local.yml`:
database come la risorsa di Coolify, Mailpit, dashboard su http://localhost:18080, ingest su
127.0.0.1:18090; i webhook possono raggiungere un ricevitore locale in http, che la produzione rifiuta).
Da un database vuoto, gli stessi passi delle sezioni 2 e 5:

```sh
C="docker compose -p ronda-local -f deploy/compose.yml -f deploy/compose.local.yml --env-file deploy/local.env"
cp deploy/local.env.example deploy/local.env
$C build                                                    # l'immagine ronda:local
sed -i '' "s|^APP_KEY=$|APP_KEY=$(docker run --rm ronda:local ronda-web key:generate --show)|" deploy/local.env   # GNU sed: -i senza ''
$C up -d --wait db mailpit
$C exec -T db psql -U postgres -d ronda -v ronda_password=local-ronda-password -f - < deploy/db-setup.sql
$C up -d                                                    # web e worker migrano
$C exec -T db psql -U postgres -d ronda -c "alter role ronda_ingest login password 'local-ingest-password'"
$C restart ingest
deploy/restore-test.sh
```

Le password sono quelle di `deploy/local.env.example`, solo locali. Lo script fa `pg_dump -Fc` del database locale, lo ripristina in `ronda_restored` con i passi 3-5,
confronta conteggi, hypertable, chunk compressi, policy e permessi di `ronda_ingest`, e avvia un ingest
sul database ripristinato per verificare che scriva.

## 9. Aggiornamento e rollback

**Aggiornamento.** Ogni push su `main` fa girare il workflow `ci`: test, immagine con tag = sha del
commit e `latest`. Il workflow **deploy** è manuale: avvialo da Actions → deploy → Run workflow, su
`main`, **quando l'ultimo `ci` di `main` è verde**. Chiama il webhook di Coolify, che scarica
`RONDA_IMAGE` (`latest`, cioè l'ultima immagine di `main`) e ricrea i servizi; `web` e `worker` eseguono le migrazioni nuove
all'avvio. Anche un **Redeploy** fatto da Coolify per altri motivi scarica l'ultima `latest`: per
fissare una versione, metti in `RONDA_IMAGE` il suo tag sha. `COOLIFY_WEBHOOK` è un URL `https` (il
workflow rifiuta `http`, che manderebbe il token in chiaro). L'API di Coolify deve essere raggiungibile
dai runner di GitHub, quindi da internet: il token ha il solo permesso di deploy, e i segreti stanno
nell'environment `production`, leggibili solo dal workflow di deploy su `main`. **Verifica** al primo rilascio che Coolify scarichi davvero l'immagine nuova
con lo stesso tag `latest` (altrimenti metti in `RONDA_IMAGE` il tag sha a ogni rilascio).

Prima di un rilascio con migrazioni, controlla che il backup notturno sia recente o premi **Backup
Now**.

**Rollback.** Metti in `RONDA_IMAGE` il tag sha precedente (`ghcr.io/<owner>/ronda:<sha>`, lo trovi nel
pacchetto `ronda` su GitHub o nel commit di `main`) e fai **Redeploy**. Le migrazioni vanno solo in avanti: il codice
vecchio gira sullo schema nuovo. Funziona quando la release ha solo aggiunto tabelle o colonne
(la regola per ogni migrazione); se una release ha tolto o rinominato qualcosa, il rollback del codice
non basta e serve il ripristino di un backup precedente (sezione 8), perdendo i dati ricevuti dopo.

Le migrazioni sono solo additive tra due release (la catena è stata riscritta l'ultima volta prima del
primo deploy), ed è questo che rende possibile il rollback del codice.

## 9b. Progetti, SDK e spazio

Il primo deploy installa le fasi 1–4 insieme: niente passi di aggiornamento tra le fasi. Dopo il primo
avvio:

1. **Verifica** gli aggregati e i loro job:

   ```sh
   docker exec $DB psql -U postgres -d ronda -Atc "select count(*) from timescaledb_information.continuous_aggregates where view_schema = 'aggregates'"   # 15
   docker exec $DB psql -U postgres -d ronda -Atc "select j.hypertable_name, s.last_run_status, s.total_failures from timescaledb_information.jobs j join timescaledb_information.job_stats s using (job_id) where j.proc_name like 'policy_refresh%'"
   ```

   I job partono un intervallo dopo le migrazioni (un minuto i refresh al minuto, un'ora gli orari):
   dopo qualche minuto sono `Success` e senza fallimenti. Se manca `timescaledb_toolkit`, `web` e `worker`
   restano `unhealthy` con `the timescaledb_toolkit extension is missing: run deploy/db-setup.sql ...`:
   esegui `db-setup.sql` (sezione 2) e riavvia la risorsa Compose.
2. **Limiti dei progetti**, nelle impostazioni di ognuno: `Errors per minute` (default 1.000),
   `Transactions per minute` (default 60.000, sopra il picco di richieste al minuto dell'app) e
   `Logs per minute` (default 120.000). Gli item oltre il limite si scartano e si vedono nella pagina
   **Usage** del progetto, con un avviso. `RONDA_IP_PER_MINUTE` vale solo per le richieste dei browser.
   `RONDA_MAX_SPAN_GROUPS` (default 20.000) limita i gruppi di span per progetto: una chiave DSN finita in
   mani sbagliate non può far crescere `span_groups` senza fine. Oltre il tetto gli span nuovi finiscono
   in "(group limit reached)" e si contano come `span_group_limit` (pagina Usage):

   ```sh
   docker exec $DB psql -U postgres -d ronda -Atc "select project_id, count(*) from span_groups group by 1 order by 2 desc limit 5"
   ```
3. **SDK.**
   - Laravel: `Integration::handles($exceptions)` in `->withExceptions(...)` di `bootstrap/app.php`
     (Laravel 11+): senza, richieste e job arrivano come transaction (i job falliti compresi) ma nessuna
     eccezione diventa una issue. `SENTRY_TRACES_SAMPLE_RATE` (per esempio `1.0`, o meno con traffico alto: i conteggi si
     estrapolano); `SENTRY_TRACE_MISSING_ROUTES_ENABLED=true` per avere le 404 senza route tra le
     richieste; `->sentryMonitor('<slug>')` sui comandi schedulati da sorvegliare (`checkInMargin` e
     `maxRuntime` in minuti; senza, 1 e 30); `SENTRY_ENABLE_LOGS=true` e il canale `sentry_logs` nello
     stack per i log. I job in coda arrivano da soli con il tracing attivo. Le variabili da copiare
     sono nella pagina del progetto (DSN, `SENTRY_SEND_DEFAULT_PII`, `SENTRY_TRACES_SAMPLE_RATE`,
     `SENTRY_TRACE_MISSING_ROUTES_ENABLED`, `SENTRY_ENVIRONMENT`). **Dopo ogni modifica alle `SENTRY_*`**
     non basta `php artisan config:cache`: PHP-FPM (con opcache e `validate_timestamps=0`) o Octane e i
     worker della coda tengono la configurazione vecchia finché non si ricaricano, e il sintomo è che
     arriva solo qualche richiesta (`config:show` da console legge già la nuova). Quindi
     `sudo systemctl reload php8.x-fpm` (o `php artisan octane:reload`) e `php artisan queue:restart`.
   - JavaScript: `tracePropagationTargets` con il dominio del backend, così la trace va dal browser al
     server.
4. **Worker.** Lo stato dei monitor lo calcola il tick `monitors.evaluate` (ogni 30 s): senza worker i
   monitor restano `unknown` e non arriva nessun alert. Il worker pota anche i gruppi di span non più
   usati, una volta alla settimana.
5. **Orologi.** Ingest corregge l'orologio di un host con il `sent_at` dell'envelope (oltre 55 minuti
   di differenza, come Relay, fino a 30 giorni). Oltre le 24 ore dopo la correzione, gli eventi prendono l'orario di
   ricezione e il resto si scarta come `too_old`, visibile nella pagina Usage.

6. **Retention e spazio**, nell'area admin (`/admin`, menu dell'account; solo per l'admin
   dell'istanza, il primo account registrato). **Retention** imposta i giorni per tipo di dato, per tutta
   l'istanza (default: span 7, eventi, transaction, log, check-in e aggregati al minuto 30, aggregati
   orari e giornalieri 395) e aggiorna le policy di TimescaleDB; abbassarla chiede la password e mostra
   quanto cancellerà la prossima esecuzione delle policy (entro un giorno). Non ci sono variabili
   d'ambiente per la retention: `RONDA_EVENTS_RETENTION` non esiste più, ingest legge il valore dal
   database ogni 30 secondi. **Storage** mostra lo spazio di ogni hypertable e aggregato (totale,
   compresso, non compresso, rapporto, chunk e periodo coperto) e del database; **Users** gli account
   con organizzazioni, ultimo accesso e 2FA.
7. **Release health.** Gli SDK JavaScript mandano le sessioni da soli con una `release`
   impostata: la tab **Releases** di un progetto mostra crash-free, adozione e issue nuove per release.
   Laravel non manda sessioni: la tab mostra le release note dalle issue.
8. **Notifiche.** I canali dell'organizzazione (Alerts) restano il posto degli alert di tutti; un
   progetto può avere i suoi webhook (Impostazioni del progetto → Notifications: Discord, Slack o JSON
   firmato, "new issue" sempre, e a scelta regressioni, assegnazioni e cambi di stato). Le mail
   personali di assegnazione e di cambio di stato partono da sole con l'SMTP già configurato; ognuno
   le spegne da Account → Notifications.
9. **Server MCP** (facoltativo). Ognuno crea le sue chiavi in Settings → API keys (scadenza obbligatoria,
   sola lettura o lettura e scrittura, tutte le organizzazioni o alcune) e collega Claude Code o Codex con
   i comandi del dialog (l'indirizzo è `https://ronda.example.com/mcp`): [`docs/mcp.md`](mcp.md). Prova
   `list_projects` da un client; l'admin vede tutte le chiavi in `/admin/api-keys`.

**Spazio.**
- Uno span occupa circa 300 byte con i suoi indici finché il suo chunk non è compresso (il primo
  giorno), circa 30 dopo; gli aggregati al minuto, compressi dopo due giorni, sono dello stesso ordine
  degli span compressi. Con 50 transaction al secondo da 30 span sono circa 40 GB per il giorno corrente
  e 4 GB per ognuno dei 6 giorni successivi.
- Un log occupa circa 570 byte con gli indici il primo giorno, 135 dopo la compressione: 10 milioni di
  log al giorno sono ~5,4 GB per il giorno corrente e ~1,3 GB per ognuno dei 29 successivi.

**Prova generale (4C)** su `compose.local.yml`, da un database vuoto, seguendo questa guida: setup del
database, test di persistenza (restart e ricreazione del container), 16 migrazioni al primo avvio (21 dalla 4D, che sullo stesso database ha eseguito le sue 5 come un aggiornamento; 22 dalla 4E), primo
utente, 2FA, organizzazione, un progetto per piattaforma, le sandbox Laravel (MySQL e Postgres, job,
comandi, scheduler, log) e Vue (statica, in streaming, distribuita), dati in ogni scheda, una trace tra
due progetti, alert via mail (issue nuove, monitor `failed` e `missed`) e via webhook firmato,
`restore-test.sh` verde con 6,4 milioni di span, rideploy della stessa immagine senza migrazioni né
dati persi, rollback a un'immagine precedente con lo stesso schema (sessioni comprese). Gli aggregati al
minuto assorbono un backfill a lotti di 3 ore per run: 23 ore arrivate prima del primo refresh sono
complete dopo 13 run (13 minuti); prima, `restore-test.sh` può vedere conteggi orari diversi tra
originale e copia, perché la copia ricalcola il watermark.

## 10. Migrazione da GlitchTip

Ronda riceve gli stessi SDK Sentry: per ogni app basta cambiare il DSN.

1. In Ronda crea un progetto per l'app, con la piattaforma giusta; per un frontend aggiungi le
   **origini consentite** (es. `https://app.example.com`) nelle impostazioni del progetto. Senza, ingest
   salva i dati ma non manda gli header CORS: il browser non legge le risposte e l'SDK conta tutto come
   perso (`network_error` nella pagina Usage).
2. Nell'app sostituisci il DSN di GlitchTip con quello di Ronda:
   - Laravel: `SENTRY_LARAVEL_DSN` nel `.env` e `Integration::handles($exceptions)` in
     `bootstrap/app.php`, poi `php artisan config:cache`, il reload di PHP-FPM (o
     Octane) e `php artisan queue:restart` (sezione SDK sopra);
   - JavaScript/Vue: la variabile del DSN del build (es. `VITE_SENTRY_DSN`), poi un nuovo build;
   Controlla anche le impostazioni nella pagina del progetto (`SENTRY_SEND_DEFAULT_PII`, acceso solo se
   all'app sta bene mandare id ed email dell'utente; `dataCollection` ristretto).
3. Rilascia l'app e verifica che gli eventi arrivino (pagina del progetto e `/metrics`).
4. Passa all'app successiva. Le issue di GlitchTip non si migrano: tieni GlitchTip in sola lettura
   finché ti servono, poi spegnilo quando tutte le app mandano a Ronda e il gate è superato.

## Da verificare su Coolify

Non provabile in locale; da controllare al primo deploy, in quest'ordine:

1. La risorsa database accetta `PGDATA` e `--user root` (passo 2.2); altrimenti l'immagine di ripiego.
2. Il test di persistenza (passo 2.6) passa dopo Restart **e** dopo Redeploy.
3. Coolify scarica l'immagine da `ghcr.io` con il token `read:packages` (passo 1).
4. **Connect To Predefined Network** fa risolvere l'hostname del database dai servizi della Compose.
5. `SERVICE_FQDN_WEB_8080` (scritta nella forma a mappa, `SERVICE_FQDN_WEB_8080:`, perché `web` unisce
   le variabili comuni) e `SERVICE_FQDN_INGEST_8090` instradano i due domini sulle porte 8080 e 8090 con
   HTTPS (certificato di Coolify), e `worker` non ottiene un dominio; altrimenti la porta nel dominio
   (passo 3.4). Dal tuo computer `https://ronda.example.com/healthz` è `200`,
   `…/.well-known/oauth-authorization-server` è `404` e `curl -s -o /dev/null -w '%{http_code}' -X POST
   https://ronda.example.com/mcp` è `401`.
6. Nessuna porta di `web` sull'host: `http://<ip-pubblico-del-server>:8080/healthz` non risponde, la
   dashboard si raggiunge solo dal dominio in HTTPS.
7. I proxy fidati (passo 3.5): con la dashboard su HTTPS la risposta ha l'header
   `Strict-Transport-Security`, il rate limit di ingest vede l'IP del client e non quello del proxy, e
   l'ultimo IP di una chiave in Settings → API keys è quello del tuo computer. Il proxy raggiunge i
   servizi dalla rete `coolify` (la risorsa usa "Connect To Predefined Network"): se l'IP che arriva è di
   un'altra rete, metti quella.
7b. Coolify non dà a ogni servizio tutte le variabili della risorsa: `ingest` deve avere solo le sue,
   senza `APP_KEY` né `DATABASE_URL` (`docker inspect <container-di-ingest> --format '{{.Config.Env}}'`).
7c. Il proxy di Coolify non bufferizza né taglia le risposte di `/mcp` (JSON, fino a qualche decina di KB):
   `claude mcp list` dal tuo computer mostra `ronda` connesso, e una chiamata a `list_issues` risponde.
8. Gli healthcheck dei binari compaiono in Coolify e i servizi diventano `healthy`.
9. I backup programmati conservano proprietari e `GRANT` (passo 8.4): la prova di ripristino del primo
   backup deve passare.
10. Il webhook di deploy con `COOLIFY_TOKEN` ricrea i servizi con l'immagine nuova (sezione 9).
