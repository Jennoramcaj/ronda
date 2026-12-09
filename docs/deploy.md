# Deploy di Ronda su Coolify

<!-- sections 1-7 and 9-10 are written in phase 1C-2, step 8 -->

## 8. Backup e ripristino

Il database si salva con i backup programmati della risorsa database di Coolify, verso uno storage S3.
TimescaleDB vuole che il ripristino sia racchiuso tra `timescaledb_pre_restore()` e
`timescaledb_post_restore()`: Coolify non lo fa da solo, quindi il ripristino si fa a mano, con i
comandi qui sotto. `deploy/restore-test.sh` prova la stessa procedura in locale.

### Configurare i backup

1. In Coolify, **Settings → S3 Storages → Add**: endpoint, bucket, regione, access key e secret di un
   bucket dedicato. Premi **Validate Connection**.
2. Nella risorsa database, scheda **Backups → Add**:
   - **Frequency**: `0 3 * * *` (ogni notte alle 3);
   - **Databases to backup**: `ronda` (un database specifico, non "All": Coolify usa allora
     `pg_dump --format=custom`, che si ripristina con `pg_restore`);
   - **Save to S3** attivo, con lo storage del punto 1;
   - **Number of backups to keep**: 14 in locale e 30 su S3 (i dati più vecchi di 30 giorni la
     retention di TimescaleDB li ha già cancellati).
3. Premi **Backup Now** e controlla nella lista che il backup sia `success` e abbia una dimensione
   plausibile.
4. **Prova subito il ripristino del primo backup** (sotto, in un database `ronda_restored`) e controlla
   che i `GRANT` di `ronda_ingest` ci siano (passo 6 del ripristino). Se mancano, Coolify esegue
   `pg_dump` con `--no-acl --no-owner`: in quel caso fermati, perché un ripristino perderebbe i
   permessi di `ronda_ingest` e la proprietà delle tabelle di `ronda`, e il backup va fatto in altro
   modo (vedi "Da verificare su Coolify").

### Ripristinare un backup

Si ripristina sempre in un database nuovo (`ronda_restored`), si controlla, e solo dopo si scambiano i
nomi: il database in uso resta intatto finché il ripristino non è verificato.

1. **Scarica il backup.** Dalla scheda Backups copia il percorso del file su S3, poi sul server:

   ```sh
   aws s3 cp s3://<bucket>/<percorso>/pg-dump-ronda-<data>.dmp /tmp/ronda.dmp \
     --endpoint-url <endpoint>
   ```

   (oppure scaricalo dalla console dello storage S3, o prendi l'ultimo backup locale dal percorso che
   Coolify mostra nella stessa scheda).

2. **Copialo nel container del database** (il nome è l'UUID della risorsa, `docker ps` lo mostra):

   ```sh
   DB=<container-del-database>
   docker cp /tmp/ronda.dmp $DB:/tmp/ronda.dmp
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
   TimescaleDB.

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

   Devono esserci `events` (compressione attiva) e `client_outcomes`, tre policy (compressione e
   retention di `events`, retention di `client_outcomes`) con un `next_start`, alcune decine di
   permessi per colonna di `ronda_ingest`, tutte le tabelle di `ronda`, e conteggi plausibili.

7. **Metti in uso il database ripristinato.** Ferma la risorsa Compose di Ronda (Stop), poi:

   ```sh
   docker exec -i $DB psql -U postgres -v ON_ERROR_STOP=1 <<'SQL'
   alter database ronda rename to ronda_broken;
   alter database ronda_restored rename to ronda;
   grant connect, temporary on database ronda to ronda_ingest;
   SQL
   ```

   Riavvia la risorsa Compose (Start): `web` e `worker` eseguono le migrazioni mancanti, se il backup
   era di una versione precedente. Quando tutto funziona, cancella `ronda_broken`.

Gli eventi ricevuti tra il backup e il ripristino sono persi; gli SDK non li rimandano.

### Prova in locale

```sh
cp deploy/local.env.example deploy/local.env   # una volta, poi imposta APP_KEY
docker compose -p ronda-local -f deploy/compose.yml -f deploy/compose.local.yml \
  --env-file deploy/local.env up -d --build
deploy/restore-test.sh
```

Lo script fa `pg_dump -Fc` del database locale, lo ripristina in `ronda_restored` con i passi 3-5,
confronta conteggi, hypertable, chunk compressi, policy e permessi di `ronda_ingest`, e avvia un ingest
sul database ripristinato per verificare che scriva.
