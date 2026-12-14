# Catena di migrazioni riscritta (4C)

Prima del primo deploy la catena di `apps/web/database/migrations` è stata riscritta una volta, l'ultima:
da qui le migrazioni sono solo additive (`CLAUDE.md`, `docs/architecture.md` § Rilascio, migrazioni e
backup).

## Prima e dopo

Prima: 3 migrazioni del framework e 27 nostre, scritte fase per fase dalla 1A alla 4B, con colonne
aggiunte a tabelle create altrove, aggregati cancellati e ricreati (2B, 2C), aggregati orari creati
`materialized_only = true` e poi cambiati, `GRANT` di `ronda_ingest` sparsi in 14 file e due migrazioni di
soli dati (canali e regole di default per organizzazioni e progetti esistenti, trigger dei monitor nelle
regole esistenti), inutili su un'installazione nuova.

Dopo: le 3 del framework, invariate, e 13 nostre, una per dominio nell'ordine di dipendenza:

| Migrazione | Contenuto | Transazione |
|---|---|---|
| `2026_12_16_100000_create_account_tables` | colonne di `users` (admin, 2FA, ultimo accesso), admin unico, `organizations`, `organization_user`, `invitations`, `email_changes`, `instance_settings` | sì |
| `2026_12_16_100001_create_project_tables` | `projects` con origini, cancellazione, soglia N+1 e rate limit; `project_keys` | sì |
| `2026_12_16_100002_create_issue_tables` | `issues`, `issue_activity`, `issue_environments`, `issue_history`, `issue_aliases` | sì |
| `2026_12_16_100003_create_alert_tables` | `alert_channels`, `alert_rules`, `alert_rule_channel`, `alert_deliveries` | sì |
| `2026_12_16_100004_create_error_telemetry_tables` | verifica di `timescaledb_toolkit`, `events`, `client_outcomes` | sì |
| `2026_12_16_100005_create_trace_tables` | `transactions` (con le colonne dei job), `spans`, `span_groups`, `query_repeats` | sì |
| `2026_12_16_100006_create_trace_aggregates` | schema `aggregates`; `transaction_stats`, `span_stats`, `issue_counts`, `job_stats` con compressione e policy | no |
| `2026_12_16_100007_create_monitor_tables` | `monitors`, `check_ins`, `monitor_activity` | sì |
| `2026_12_16_100008_create_log_tables` | `logs` | sì |
| `2026_12_16_100009_create_log_aggregates` | `log_counts_1m` | no |
| `2026_12_16_100010_create_session_tables` | `session_updates` | sì |
| `2026_12_16_100011_create_session_aggregates` | `session_stats` | no |
| `2026_12_16_100012_grant_ronda_ingest` | il ruolo `ronda_ingest` e tutti i suoi permessi, nell'ordine di `apps/ingest/README.md` | sì |

Ogni oggetto nasce una volta nella sua forma finale, con le colonne nell'ordine in cui la catena vecchia
le lasciava (le colonne aggiunte dopo restano in fondo), così lo schema è lo stesso anche nei dettagli. Le
migrazioni degli aggregati girano senza transazione, con istruzioni idempotenti, e aggiungono le policy
dopo aver attivato la compressione (`withoutJobs`). La verifica del toolkit è passata dalla migrazione
delle trace a quella della telemetria degli errori: un'installazione senza toolkit si ferma prima di
creare qualsiasi hypertable (provato: database da `template0` con la sola `timescaledb`, la migrazione
4 fallisce con il messaggio che rimanda a `db-setup.sql` e non resta nessuna hypertable).

## Fotografia dello schema

`tools/schema-snapshot.sh <database>` crea un database vuoto sul TimescaleDB di sviluppo, applica la
catena e stampa, normalizzato:

- `pg_dump --schema-only -n public` (tabelle, indici, vincoli, sequenze, `GRANT`), con i blocchi ordinati
  e senza il token casuale di `\restrict`;
- da `timescaledb_information`: hypertable, dimensioni, impostazioni di compressione, aggregati continui
  con la loro definizione, job e policy con i parametri (intervalli, configurazione, owner, check);
- gli indici delle hypertable di materializzazione degli aggregati;
- ruolo, privilegi su database e schemi, permessi su tabelle, colonne e sequenze di `ronda_ingest` in
  ogni schema (anche le hypertable interne di compressione), estensioni, la riga di `instance_settings`.

Gli id generati (hypertable, chunk, job, hypertable di materializzazione e di compressione) sono
sostituiti, e gli orari assoluti dei job (`initial_start`, `next_start`) esclusi.

## Confronto

| | Catena vecchia (36620ef) | Catena nuova |
|---|---|---|
| Righe della fotografia | 1.692 | 1.692 |
| sha256 | `db1b0480…5d1286` | `db1b0480…5d1286` |
| `diff` | | **nessuna differenza** |

Le uniche differenze tra i due database sono i nomi nella tabella `migrations`, che la fotografia non
contiene (è un dato, non schema). La fotografia è in [`schema-snapshot.txt`](schema-snapshot.txt).

**La fotografia vede le differenze:** due modifiche volute alla catena nuova (tolto `SELECT
(resolved_at)` su `issues` dai permessi di `ronda_ingest`, `compress_orderby` di `logs` da `ts desc` a
`ts`) cambiano il `diff` in tre punti: il `GRANT` nel dump, la colonna nei permessi di `ronda_ingest`, il
verso dell'ordinamento nelle impostazioni di compressione. Due fotografie della stessa catena sono
identiche.

## Prove

- Tutti i test di `app/...` e `ronda/...` passano (con gli integration test di ingest).
- 20 installazioni nuove consecutive (database vuoto, estensioni, `ronda-web migrate`): 20 su 20, ognuna
  sotto il secondo, con 16 migrazioni, 15 aggregati, 60 job e 219 permessi per colonna di `ronda_ingest`.
- `deploy/restore-test.sh` verde sullo stack di `compose.local.yml` ricreato da un database vuoto con la
  catena nuova (dati da tutte le fixture, transaction e log a ritmo costante). Lo script non era stato
  aggiornato con le sessioni della 4B: ora si aspetta 8 hypertable, 15 aggregati e 45 policy di
  compressione e retention, e prova anche la scrittura di una sessione nella copia.
- Il benchmark `TestIntegrationLateEventsKeepTheThroughput` falliva a volte con la suite intera (le due
  misure in momenti diversi, sotto il carico degli altri pacchetti): ora alterna tre giri per tipo e
  confronta i migliori, con la stessa soglia.

Un database di sviluppo creato con la catena vecchia non si aggiorna: `cd apps/web && laravel
migrate:fresh` (o `go run . migrate:fresh`).
