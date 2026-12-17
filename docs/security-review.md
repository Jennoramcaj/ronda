# Review di sicurezza indipendente (4C)

Prima del primo deploy. Il codice era stato scritto e rivisto dallo stesso agente: questa review l'hanno
fatta sette subagent con un contesto nuovo, uno per area. Ognuno ha ricevuto solo i percorsi del codice,
la sezione "Sicurezza" di `docs/architecture.md` e l'elenco delle cose da cercare, non la storia di come
il codice è stato costruito; ha lavorato in sola lettura e ha riportato ogni problema con gravità, file,
riga e scenario.

Ogni segnalazione è stata poi verificata nel codice prima di toccarlo. Le vere sono state corrette con un
test che fallisce prima della correzione (eseguito contro il codice vecchio) e passa dopo; le altre sono
accettate o scartate con il motivo.

**Esiti:** **C** corretta · **A** accettata (rischio residuo, con il motivo) · **F** falso positivo.

**Commit delle correzioni:**
- `aaf15de` fix(ingest);
- `aa5fc01` fix(web);
- `9dc6148` fix(deploy);
- il commit di questo documento, per la sessione cifrata (auth 6).

## Riepilogo

| Area | Critiche | Alte | Medie | Basse | Info | Corrette |
|---|---|---|---|---|---|---|
| 1 · Ingest | 0 | 4 | 2 | 3 | 4 | 9 |
| 2 · Autenticazione | 0 | 0 | 2 | 3 | 4 | 6 |
| 3 · Autorizzazione | 0 | 0 | 0 | 2 | 2 | 4 (+1 bug trovato dalla matrice) |
| 4 · Dati e query | 0 | 0 | 1 | 3 | 2 | 5 |
| 5 · Frontend | 0 | 0 | 0 | 2 | 1 | 2 |
| 6 · Uscite | 0 | 1 | 1 | 5 | 1 | 7 |
| 7 · Deploy | 0 | 0 | 2 | 7 | 4 | 8 |

Nessuna segnalazione critica. Le cinque alte (quattro di ingest, una delle uscite) sono tutte corrette.
Nessuna segnalazione è un falso positivo intero; due lo sono in parte (dati 4, auth 5).

## 1 · Ingest (superficie pubblica)

Codice: `apps/ingest`, `pkg/telemetry`, permessi di `ronda_ingest`. Minaccia: chiunque su internet, con la
chiave DSN pubblica di un progetto.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| 1 | Alta | Un valore che Postgres rifiuta fa fallire l'intero batch condiviso: numeri JSON che `jsonb` non tiene (`1e200000`), `http_status` oltre lo `smallint`, `user.id` di qualche KB oltre la larghezza dell'indice del filtro utente. Il batch di tutti i progetti viene ritentato e poi perso, e intanto ingest risponde `503` a tutti. | **C** `aaf15de`. Un errore del database sulle righe (SQLSTATE 22, 23, 54) mentre il database risponde al ping è colpa del batch: lo si scrive a pezzi, dimezzando fino all'evento o all'envelope rifiutato, e si perde solo quello. Permessi mancanti, deadlock e connessioni restano interruzioni (`503`). In più `http_status` fuori da 100–599 non si tiene e `user.id` si taglia a 200 caratteri. Test: `TestIntegrationARefusedRowCostsOnlyItsEnvelope` (il progetto 2 perdeva il suo evento e ingest restava in `503`), `TestTransactionValuesFitTheirColumns`. |
| 2 | Alta | I 32 slot di decodifica si prendono prima di leggere il body: 32 upload lenti tengono gli slot per 30 s e tutti gli altri ricevono `503`. | **C** `aaf15de`. Il body (al massimo 1 MB) si legge prima dello slot, entro 10 s; gli slot limitano solo decompressione e parsing. Test: `TestSlowUploadsDontTakeTheDecodeSlots` (`503` dietro 8 upload lenti, ora `200`). |
| 3 | Alta | Gli item `span` senza segmento non costano gettoni, e il buffer è condiviso: una chiave lo riempie e tutti ricevono `503`. | **C** `aaf15de`. Un item `span` senza segmento costa un gettone di transaction. Oltre un quarto del buffer, un progetto aggiunge solo finché il buffer è sotto i tre quarti: l'ultimo quarto resta agli altri, e il `503` va a chi inonda. Test: `TestSpanItemsWithoutSegmentCostAToken`, `TestAProjectLeavesAQuarterOfTheBufferToTheOthers`. La prima versione (un quarto per progetto, sempre) dava il 7% di `503` a un solo progetto a 800 transaction/s nella prova generale; con questa regola e `RONDA_BUFFER_ROWS` portato a 15.000 (un progetto da solo ha le 10.000 righe di prima) tre giri di 30 s hanno dato 0, 71 (0,3%) e 0 `503`, contro 0 e 0 dell'immagine di prima delle correzioni. |
| 4 | Alta | I timestamp degli span figli non si controllano: span di giorni prima finiscono in chunk compressi (il blocco del writer che la regola delle 24 ore evita), span nel futuro creano chunk che la retention non toglie mai. | **C** `aaf15de`. Ogni span e ogni segmento si controlla contro la finestra accettata (non più vecchio delle righe accettate, al più un minuto nel futuro); gli altri si contano (`too_old`, o `span_limit_or_invalid` nel futuro). Test: `TestIntegrationChildSpansOutsideTheWindowAreDropped` (3 span e 2 chunk fuori dal giorno; ora 1 e 0). |
| 5 | Media-alta | I client report creano chiavi illimitate in `client_outcomes` (categorie e motivi sono testo dell'SDK): 10.000 righe per richiesta. | **C** `aaf15de`. Categorie e motivi della lista del protocollo, gli altri diventano `other`; un tipo di item sconosciuto è `other`. Test: `TestClientReportsHaveBoundedKeys` (5.001 chiavi da una richiesta, ora 2). |
| 6 | Media | `normalizeFunction` è quadratica: nomi pieni di `{closure:}` costano 100 volte la CPU, prima del rate limit. | **C** `aaf15de`. Una sola passata. Test: `TestNormalizeFunctionIsLinear` (1.614 allocazioni per 1.600 closure, ora una manciata). |
| 7 | Bassa | Il tetto dei gruppi di span si controlla ogni 30 s. | **A**. È documentato come tetto morbido. I rate limit e la quota del buffer limitano quanto un progetto aggiunge in 30 s, e la correzione 4 toglie i gruppi con `first_seen` nel futuro, che la pulizia non avrebbe mai tolto. |
| 8 | Bassa | Le quantità degli outcome possono superare `bigint`. | **C** `aaf15de`. Le quantità si saturano a 2⁵⁰, nel buffer e nell'SQL. Coperto da `TestClientReportsHaveBoundedKeys`. |
| 9 | Bassa | `sentAt` si corregge dentro il ciclo degli item: il secondo check-in di un envelope riceve la correzione due volte. | **C** `aaf15de`. Test: `TestIntegrationEveryCheckInOfAnEnvelopeGetsOneCorrection` (1 check-in su 2, ora 2). |
| 10a | Info | CORS: un progetto senza origini accetta POST da qualunque `Origin`. | **A**. Serve agli SDK lato server, e la chiave è pubblica comunque. |
| 10b | Info | `/metrics` è pubblico. | **A**. Ha cinque contatori di volume e lo usa il monitor degli eventi persi; la guida lo dice. |
| 10c | Info | Il `did` hashato senza sale si può invertire per valori indovinabili, da chi legge il database. | **A**. Chi legge il database legge già le email degli eventi. Un HMAC con un segreto di istanza in ingest resta un'idea per dopo. |
| 10d | Info | I proxy fidati sono vuoti di default. | **C**, vedi deploy 1. |

## 2 · Autenticazione

Codice: registrazione, login, 2FA, reset, inviti, cambio email, sessioni, conferma della password.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| 1 | Media | I limiti di login e della sfida 2FA sono per IP: chi ha la password prova tutti i codici TOTP cambiando indirizzo. | **C** `aa5fc01`. Oltre ai limiti per indirizzo: codici sbagliati 20 l'ora per utente, login falliti 20 l'ora per email, su qualunque indirizzo. Test: `TestTwoFactorCodesAreLimitedPerUserOnAnyIP`, `TestLoginFailuresAreLimitedPerEmailOnAnyIP`. Il prezzo: chi conosce l'email può bloccare i login di quell'account per un'ora; la dashboard sta sulla tailnet. |
| 2 | Media | Il cambio password e "log out other sessions" controllano la password attuale senza limite: con una sessione rubata si indovina la password, poi si spegne la 2FA. | **C** `aa5fc01`. I due form e la conferma della password usano un solo contatore (5 errori al minuto per utente, `middleware.CheckPassword`). Test: `TestFormsThatCheckThePasswordAreLimited`. |
| 3 | Bassa | Accendere la 2FA non chiede la password: un ladro di sessione si prende il secondo fattore e chiude fuori il proprietario. | **C** `aa5fc01`. `POST`/`PUT /settings/two-factor` stanno dietro `RequirePassword`, e la UI chiede la password. Test: `TestTurningTwoFactorOnNeedsThePassword`. |
| 4 | Bassa | I cambi email non hanno limiti: l'istanza manda mail a indirizzi scelti dall'utente. | **C** `aa5fc01`. 3 l'ora per utente. Test: `TestEmailChangesAreLimited`. |
| 5 | Bassa | L'invitante ha lo stesso link dell'invitato: può creare lui l'account, con l'email segnata come verificata. | **C**, in parte **F** `aa5fc01`. `email_verified_at` non decide nessun accesso, quindi il "verificato" era solo un'affermazione falsa: ora non si imposta. L'invitante può ancora creare l'account per l'indirizzo che ha invitato, nella sua organizzazione; il vero titolare lo riprende con un reset della password. Gli inviti di chi viene rimosso: autorizzazione 1. Test: `TestANewPersonJoinsThroughTheLink` (asserzione invertita). |
| 6a | Info | Accendere o spegnere la 2FA non chiude le altre sessioni. | **A**. La password cambiata le chiude, e così "log out other sessions". |
| 6b | Info | Nessuna durata assoluta delle sessioni, solo 7 giorni di inattività. | **A**. Una scelta documentata; la dashboard è sulla tailnet. |
| 6c | Info | `SESSION_ENCRYPT` non è impostato: codici di recupero e link d'invito flashati restano in chiaro in `sessions.payload` per una richiesta. | **C**, commit di questo documento. `SESSION_ENCRYPT=true` nella Compose di produzione; verificato nella prova generale. |
| 6d | Info | Il reset della password ha un tempo diverso per email esistenti e no. | **A**. Pochi millisecondi, a 5 richieste al minuto per IP. |

## 3 · Autorizzazione

Codice: ogni route di `web`, policy, middleware, matrice degli accessi.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| 1 | Bassa | Gli inviti in sospeso sopravvivono alla rimozione o alla retrocessione di chi li ha mandati: un owner in uscita tiene un link per tornare owner. | **C** `aa5fc01`. Rimuovere o retrocedere un membro revoca gli inviti che il suo ruolo non può più mandare. Test: `TestInvitationsGoWithTheirSendersRole`. |
| 2 | Bassa | I log di una trace e il link "View trace" leggono anche i progetti in cancellazione. | **C** `aa5fc01`. Test: `TestTraceLogsAndLinksSkipDeletedProjects`. |
| 3 | Info | Revocare un invito cerca la riga prima del ruolo: un member distingue gli id esistenti (403 contro 404). | **C** `aa5fc01`. Test: `TestMembersCantProbeInvitations`. |
| 4 | Info | La matrice degli accessi non ha le route dell'account. | **C** `aa5fc01`: undici righe. La matrice ha poi trovato un bug: chiedere i codici di recupero senza 2FA rispondeva `500`, ora un errore di validazione. |

Controlli senza esito della review: route una per una, figli cercati per il padre, id dal body, ruoli
(ultimo owner, inviti, cambi di ruolo), `/admin`, trace tra organizzazioni, unione delle issue.

## 4 · Dati e query

Codice: `apps/web/telemetry`, `actions`, `jobs`, `commands`, lo store di ingest.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| 1 | Media | Cancellare un progetto fa fallire i batch con i suoi eventi (chiave esterna di `issues` e `monitors`) per i 30 s di cache delle chiavi: perdita dei dati degli altri progetti e `503` a tutti. | **C** `aaf15de`, con ingest 1: la violazione della chiave esterna (classe 23) costa solo l'envelope del progetto cancellato. Test: `TestIntegrationARefusedRowCostsOnlyItsEnvelope`. |
| 2 | Bassa-media | I monitor con un run in corso si prendono a ogni tick fino a `max_runtime` (fino a 7 giorni) e riempiono il lotto da 1.000: gli altri monitor, anche di altre organizzazioni, non si valutano e i loro run mancati non danno alert. | **C** `aa5fc01`. Un run in corso si prende solo quando può andare in timeout, e una scadenza passata non lo riprende finché corre (la valutazione non lo cambierebbe). Il tick valuta lotti finché uno torna corto, entro 15 s. Test: `TestRunningMonitorsDontTakeTheBatch` (verificato contro la query vecchia). |
| 3 | Bassa-media | Le ricerche nei log per attributo non prendono uno slot, e senza indice leggono tutto il periodo. | **C** `aa5fc01`. Test: in `TestLogSearchesRunningAtOnce`. |
| 4 | Bassa | Letture grezze senza `statement_timeout`: vista utenti, filtro per utente, trace senza indicazione temporale. | **C** per la vista utenti e la sua attività `aa5fc01`, che ora leggono `READ ONLY` con un timeout di 10 s. Test: `TestUsersViewsHaveATimeout`. **F** per il filtro per utente e la trace: il filtro usa l'indice parziale `(project_id, "user"->>'id', ts)` e legge le sole righe di quell'utente; la trace usa la chiave unica `(project_id, trace_id, …)` (misurata: 50 ms su 7 giorni). |
| 5a | Info | Log di una trace da progetti in cancellazione. | **C**, vedi autorizzazione 2. |
| 5b | Info | La stima della retention prende valori non validati. | **C** `aa5fc01`. Fuori dai limiti non si stima niente. Test: `TestTheRetentionEstimateTakesOnlyValidValues`. |

Controlli senza esito della review:
- nessuna concatenazione SQL di input: solo costanti o valori da whitelist;
- `project_id` in ogni query;
- `ILIKE` sempre escapato;
- unione e azioni sulle issue dentro il progetto;
- canali delle regole dentro l'organizzazione;
- nessuna scrittura della telemetria da `web` fuori dal worker.

## 5 · Frontend

Codice: `resources/js`, viste del server, props di Inertia, header.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| 1 | Bassa | Le pagine non hanno `Cache-Control: no-store`: dopo un logout, la cronologia del browser può mostrare una pagina dalla cache (anche il segreto TOTP durante l'attivazione). | **C** `aa5fc01`. Ogni risposta senza un suo `Cache-Control` ha `no-store`; gli asset tengono il loro. Test: `TestPagesAreNotStored`. |
| 2 | Bassa | Accendere la 2FA senza password. | **C**, è autenticazione 3. |
| 3 | Info | Il documento non dice di `style-src 'unsafe-inline'` né delle eccezioni a "nessun segreto nelle props". | **C**, nel documento di architettura (questo commit). |

Controlli senza esito della review:
- nessun `v-html`, `innerHTML` o `eval`;
- titoli, tooltip di ECharts e link costruiti senza dati ostili come HTML;
- props senza segreti oltre agli usi una tantum;
- CSP con nonce e `strict-dynamic`.

## 6 · Uscite

Codice: `support/webhook`, `support/smtp`, alert, mail.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| 1 | Alta | Un indirizzo IPv6 con zona (`[::1%25x]`, `[fe80::1%25eth0]`) passa il filtro SSRF: `netip.Prefix.Contains` è falso per ogni indirizzo con zona. La review l'ha provato con una connessione reale a loopback. | **C** `aa5fc01`. Gli indirizzi con zona non sono mai pubblici; bloccati anche `::/96` e `fec0::/10` (punto 8). Test: in `TestPrivateAddressesAreRefused` (con il codice vecchio: `connection refused` su `[::1%x]`, cioè la connessione partiva). |
| 2 | Bassa-media | Gli errori di consegna, letti da tutti i membri, contengono gli indirizzi risolti e dicono se un nome interno esiste. | **C** `aa5fc01`. Una consegna fallita tiene una classe di errore. Test: `TestWebhookErrorsAreClasses`. |
| 3 | Bassa | Notifiche di prova senza limite, ognuna con una connessione tenuta per 5 s. | **C** `aa5fc01`. 5 al minuto per utente. Test: in `TestTestNotificationsSendAtOnce`. |
| 4 | Bassa | I webhook lenti di un'organizzazione ritardano gli alert delle altre. | **A**. Al massimo 25 consegne per tick, 5 s l'una; i canali li creano solo admin e owner. Un tetto per canale si aggiunge se serve. |
| 5 | Bassa | Gli a capo nel testo dell'SDK forgiano righe intere nei messaggi Slack e Discord. | **C** `aa5fc01`. Il testo dell'SDK va su una riga (controlli, U+2028, U+2029). Test: in `TestWebhookFormatsSignAndNeutralize`. |
| 6 | Bassa | Slack fa l'anteprima dei link negli alert. | **C** `aa5fc01`. `unfurl_links` e `unfurl_media` falsi. Stesso test. |
| 7 | Bassa | Se il worker prende per primo la consegna di prova, l'handler va in panic su un puntatore nullo. | **C** `aa5fc01`. La consegna di prova non è dovuta per il worker per un minuto, e l'handler regge il caso. |
| 8 | Info | `::/96` e `fec0::/10` non bloccati. | **C**, con il punto 1. |

Controlli senza esito della review:
- redirect e proxy;
- DNS rebinding;
- notazioni IP;
- limiti di tempo e di dimensione;
- URL mai negli errori né nelle props;
- segreti di firma;
- header delle mail;
- SMTP in chiaro rifiutato.

## 7 · Deploy

Codice: Dockerfile, Compose, `db-setup.sql`, CI, guida.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| 1 | Media | `RONDA_TRUSTED_PROXIES` vuota di default. Ingest vede solo il proxy di Coolify, quindi chiunque esaurisce il limite per IP di tutti i browser di tutti i progetti; `web` vede solo il gateway. | **C** `9dc6148`. Due variabili obbligatorie, una per servizio, ognuna con il solo suo proxy (`RONDA_INGEST_TRUSTED_PROXIES`, `RONDA_WEB_TRUSTED_PROXIES` /32). |
| 2 | Media | Il job di deploy manda il token di Coolify senza obbligo di HTTPS, e chiede l'API di Coolify raggiungibile dai runner. | **C** `9dc6148`. `curl --proto '=https' --proto-redir '=https'`; la guida chiede un webhook `https` e consiglia un runner nella tailnet. |
| 3 | Bassa | Il deploy scarica sempre `latest`, non il commit approvato. | **A**, con la regola nella guida: deploy dall'ultima pipeline di `main`, tag sha per fissare una versione. Verificare dal job che la pipeline sia l'ultima chiederebbe l'API di GitLab. |
| 4 | Bassa | `ronda` ha `CREATEROLE` a runtime. | **C** `9dc6148`. `db-setup.sql` crea `ronda_ingest`, e `ronda` non può creare ruoli; la migrazione crea il ruolo solo dove manca. La fotografia dello schema non cambia. |
| 5 | Bassa | Il ripristino gira come superuser su oggetti che `ronda` può scrivere. | **A**. TimescaleDB non lascia ripristinare i chunk a `ronda` (provato: `permission denied for schema _timescaledb_internal`). La guida lo dice: dopo una sospetta compromissione, si ripristina un backup di prima. |
| 6 | Bassa | Immagini di build e di CI non fissate per digest; `govulncheck@latest`. | **C** `9dc6148`. |
| 7 | Bassa | La guida mette password sulla riga di comando e lascia il dump in `/tmp`. | **C** `9dc6148`. `--password-stdin`, `read -s`, `\password`; dump in una cartella privata, cancellato alla fine. |
| 8 | Bassa | Il bucket dei backup non è richiesto privato e cifrato. | **C** `9dc6148`. La guida chiede bucket privato, cifrato, con versioning e chiave senza cancellazione, e `APP_KEY` conservata a parte. |
| 9 | Bassa | `web` è raggiungibile da tutti i container sulla rete di Coolify. | **C** in parte `9dc6148`. `web` si fida solo del gateway (/32), quindi un altro container non può fingersi un client. Raggiungerla resta possibile, come con ogni servizio della rete; il login e la CSRF valgono comunque. |
| 10a | Info | Coolify dà a ogni servizio tutte le variabili della risorsa? | Aggiunto alle verifiche di Coolify nella guida (`docker inspect` di ingest: senza `APP_KEY` né `DATABASE_URL`). |
| 10b | Info | La porta 8080 è fissa in `tailscale serve` e può essere occupata. | **C** `9dc6148`. La guida controlla che la porta sia libera e usa `RONDA_WEB_PORT`. |
| 10c | Info | `/metrics` ha cinque contatori, non tre. | **C**, nella guida. |
| 10d | Info | Chi sulla tailnet raggiunge la dashboard. | **C**, nella guida: le ACL di Tailscale limitano l'host. |

## Strumenti

| Strumento | Esito |
|---|---|
| `govulncheck` v1.11.0 (tre moduli) | nessuna vulnerabilità |
| `npm audit` | 0 vulnerabilità |
| Trivy su `ronda:local` | binari puliti; 4 avvisi Debian di gravità sconosciuta (`ca-certificates`, `tzdata`) sull'immagine distroless di base, già all'ultimo digest pubblicato |
| fuzzing di `ParseEvent` e `ParseTransaction` | 15 s ciascuno, dopo le correzioni del parser, senza crash |

Tutti i test di `app/...` e `ronda/...` passano dopo le correzioni.

## 4D: le parti nuove prima del deploy

Inviti con scadenza e link rigenerabile, assegnazione di gruppo, attività degli utenti nell'outbox,
webhook di progetto, mail personali, periodo personalizzato. Un subagent con un contesto nuovo ha letto
in sola lettura `git diff v0.1.0..HEAD -- apps/web` con le regole di `CLAUDE.md` e le sezioni "Sicurezza"
e "Alert", e un elenco di cose da cercare: destinatari delle mail, isolamento dei canali di progetto, rate
limit dei reinvii, `from`/`to` e i filtri nuovi mai interpolati, neutralizzazione dei messaggi nuovi,
autorizzazione delle route nuove. Nessuna segnalazione alta o media. Le correzioni sono nel commit di
questa sezione, ognuna con un test che fallisce sul codice di prima.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| L1 | Bassa | Cambi di stato e assegnazioni senza limite: un member può assegnare e togliere in ciclo 100 issue a qualcuno, e ogni tick diventa una mail personale e un messaggio per webhook di progetto; `issue_activity` cresce con le richieste. | **C**. 30 cambi al minuto per utente, tra stato e assegnatario (`issues.Throttle`). Test: `TestIssueChangesAreLimitedPerUser`. |
| L2 | Bassa | Il limite dei reinvii si aggira revocando e invitando di nuovo lo stesso indirizzo: mail d'invito illimitate. | **C**. Anche gli inviti hanno un limite: 20 l'ora per utente. Test: `TestInvitationsAreLimitedPerUser`. |
| L3 | Bassa | Un intervallo personalizzato allarga le letture delle righe grezze senza timeout (transaction e issue di una route, filtro per utente, utenti colpiti di una issue) dai 30 giorni del preset più lungo fino alla retention. | **C**. Quelle letture coprono al più gli ultimi 30 giorni dell'intervallo (`Range.raw`, `MaxRawRange`); i totali restano dagli aggregati sull'intervallo intero, e la scheda degli utenti colpiti lo dice. Test: `TestRawReadsCoverAtMostThirtyDays`. |
| I1 | Info | Con il controllo su `kind` allargato, un ingest compromesso potrebbe scrivere attività `resolved` e far partire mail e messaggi. | **C**. Migrazione additiva `issue_activity_data_of_users`: le attività degli utenti hanno sempre `data`, che `ronda_ingest` non può scrivere. Test: `TestOnlyUsersActivityCarriesData`. |
| I2 | Info | Nella mail personale, i conteggi ("And N more", il titolo) vengono dall'outbox anche se all'invio la preferenza toglie qualche riga. | **A**. Solo i numeri possono essere vecchi, mai il contenuto, e solo se la preferenza cambia nei secondi tra outbox e invio. |
| I3 | Info | I destinatari di un cambio di stato sono assegnatario e `assigned_by` al momento dell'outbox, non dell'azione. Nessun limite al numero di webhook di un progetto. | **A**. Sono controllati due volte come membri; i webhook li crea solo chi gestisce gli alert, come i canali di organizzazione. |

Controllato senza esito:
- **Destinatari:** mai l'attore; solo membri attuali, non silenziati, con la preferenza, su progetti non in
  cancellazione, all'outbox e all'invio. Un utente cancellato porta via consegne e preferenze.
- **Canali di progetto:** raggiungibili solo attraverso il loro progetto; esclusi da canali, segreti,
  prove e regole dell'organizzazione e dal join dell'outbox per gli altri progetti. "New issue" sempre
  rimesso; URL e segreto mai nelle props dopo la creazione.
- **Inviti:** ruolo controllato prima di ogni effetto, token sostituito solo su un invito in attesa.
- **SQL:** `from`/`to` letti con `time.Parse` e legati come parametri; condizioni a testo fisso;
  assegnatario da whitelist dei membri.
- **Messaggi:** nomi e titoli passano da `slackEscape`, `discordEscape` e `flat`, o restano dentro
  stringhe JSON e `html/template`; l'oggetto delle mail ha solo il progetto e il cambiamento.
- **Route e frontend:** ogni route nuova ha la sua ability ed è nella matrice degli accessi; niente
  `v-html`, il tooltip dei grafici escapa tutto.

| Strumento (4D) | Esito |
|---|---|
| `govulncheck` v1.11.0 (tre moduli) | nessuna vulnerabilità |
| `npm audit` | 0 vulnerabilità |
| Trivy su `ronda:local` | binari puliti; gli stessi 4 avvisi Debian dell'immagine distroless di base (`ca-certificates`, `tzdata`) |

## 4E: il server MCP

Server MCP pubblico (`ronda:mcp`) con chiavi API personali, strumenti di lettura, `update_issues` e i
due prompt. Un subagent con un contesto nuovo ha letto in sola lettura `git diff v0.1.0..HEAD` con le
regole di `CLAUDE.md`, le sezioni "Server MCP" e "Chiavi API" e i sorgenti dell'SDK, cercando in ordine:
autenticazione delle chiavi, isolamento tra utenti, organizzazioni e progetti, superficie del servizio
pubblico, iniezione nei testi degli SDK, rate limit, SQL, costo degli strumenti. Ha provato il punto M1
con un programma suo contro l'SDK. Una segnalazione media e una medio-bassa, le altre basse o
informative. Le correzioni sono nel commit di questa sezione; quelle con un test lo hanno fallire sul
codice di prima.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| M1 | Media | Il limite di 120 al minuto contava le richieste HTTP, ma l'SDK accetta ancora i batch JSON-RPC sotto il protocollo `2025-06-18` (e senza header lo considera `2025-03-26`): una richiesta di 256 KB portava circa 3.000 chiamate, eseguite in parallelo; con `get_performance_hotspots` su 30 giorni, decine di query ciascuna sul database condiviso con ingest. | **C**. I batch rispondono `400` prima dell'SDK (`noBatches`), e ogni chiamata a uno strumento conta anche lei 120 al minuto per chiave (`countCall`). Test: `TestMCPRefusesJSONRPCBatches`, `TestMCPCountsToolCallsPerKey`. |
| L1 | Medio-bassa | Il trace id dell'evento usciva dal payload, fuori dai delimitatori e senza neutralizzazione: chi ha un DSN (quello di un frontend è pubblico) poteva farci stare 64 byte con a capo e istruzioni. | **C**. Esce solo se è esadecimale (`eventID`). Test: `TestMCPShowsAPayloadsTraceIDOnlyWhenItIsOne`. |
| L2 | Bassa | Delimitatori sosia non neutralizzati: `<` con uno spazio non separabile, il trattino Unicode, `<` a tutta larghezza. | **C**. Ogni `<`, `＜` o `﹤` seguito, dopo soli caratteri che non sono lettere o cifre, da `sdk` (anche a tutta larghezza) diventa `‹`. Test: `TestNeutralize`. |
| L3 | Bassa | Il taglio a 96 KB poteva cadere dentro un blocco `<sdk-data>`, lasciandolo aperto con la nota di Ronda dentro. | **C**. Il taglio richiude il blocco prima della nota (`capOutput`). Test: `TestCapOutputClosesAnOpenBlock`. |
| L4 | Bassa | Limite per IP: richieste concorrenti superano insieme il controllo prima del primo fallimento; un IPv6 cambia indirizzo nel suo /64; un IP esaurito blocca anche le chiavi valide dietro lo stesso NAT. | **C** in parte: in IPv6 si conta per /64. Test: `TestFailuresCountPerAddressOrIPv6Network` (dalla 4F `TestNetworkIsTheAddressOrTheIPv6Slash64`, in `support/clientip`). **A** il resto: la corsa è limitata dalla concorrenza e una chiave da 256 bit non si indovina; lasciar passare le chiavi valide da un IP esaurito vorrebbe dire interrogare il database per ogni richiesta di chi attacca. |
| L5 | Bassa | `get_performance_hotspots` fa decine di query senza `statement_timeout`, limitato solo dai 30 s della route. | **C**. Gira in una transazione di sola lettura con 5 s per query (`telemetry.ReadOnly`), come le ricerche nei log. |
| I1 | Info | La documentazione diceva `403` anche per `Sec-Fetch-Site`, il codice controlla solo `Origin`. | **C**. Il documento dice solo `Origin`: i browser lo mandano in ogni `POST`, i client in Node possono mandare `Sec-Fetch-*`. |
| I2 | Info | `/healthz` di `mcp`, pubblico, mostrava la versione. | **C**. Dice solo se il database risponde. Test: `TestMCPHealthCheckShowsNoVersion` (dalla 4F `TestPublicPagesShowNoVersion`, sul `/healthz` della dashboard). |
| I3 | Info | Nomi di utenti, organizzazioni, progetti e chiavi escono fuori dai delimitatori: un membro può darsi un nome che sembra un'istruzione. | **A**. Sono testi degli utenti di Ronda, non delle app monitorate: su una riga, senza caratteri di controllo, con i delimitatori neutralizzati (`plain`). |
| I4 | Info | Un errore del database nel controllo del ruolo di `update_issues` diventava "denied". | **C**. Solo un rifiuto è `denied` (`auth.Allows`); un errore è un errore. |

Controllato senza esito:
- **Chiavi:** 32 byte di `crypto/rand` in base62, solo lo sha256 in una colonna unica, ricerca sempre
  eseguita e controlli in Go dopo (stesso costo e stesso `401` per chiavi sconosciute, scadute,
  revocate), rilette a ogni richiesta; limite di 20 senza corse (`FOR UPDATE` sull'utente); il token mai
  nei log né nelle props fuori dal flash della creazione, che chiede la password confermata.
- **Isolamento:** organizzazioni ricostruite a ogni richiesta da `organization_user`; progetti per
  organizzazione e non in cancellazione; issue per `project_id`; URL e `org/project#id` risolti di nuovo
  tra le organizzazioni della chiave; `update_issues` su un solo progetto, con il ruolo riletto e
  l'assegnatario membro; trace e log per organizzazione.
- **Superficie:** `mcp.Only` fa passare solo `POST /mcp` e `GET /healthz`; nessuna sessione, CSRF né
  Inertia; `TrustHosts` sull'host di `RONDA_MCP_URL`; l'IP del client è la voce più a destra non fidata di
  `X-Forwarded-For`; body a 256 KB, timeout del server, errori interni senza dettagli.
- **SQL:** solo parametri; ordinamenti, stati e periodi da whitelist; cursori validati; `escapeLike`.
- **Scritture:** 20 al minuto per chiave e 30 cambi al minuto per utente (con la UI), contati per
  chiamata dopo il controllo del ruolo; la nota è testo nella UI e `<sdk-data>` nell'MCP, mai in mail o
  webhook.

Strumenti: `govulncheck` senza vulnerabilità nei tre moduli (l'SDK compreso), `npm audit` 0, Trivy
sull'immagine: binari puliti, gli stessi 4 avvisi `UNKNOWN` di Debian (`ca-certificates`, `tzdata`).

## 4F: tutto pubblico

La dashboard esce da Tailscale: è pubblica dietro il proxy di Coolify come ingest, senza VPN, e il server
MCP diventa la route `POST /mcp` di `web` (non più un servizio con un dominio suo). Un subagent con un
contesto nuovo ha letto in sola lettura i commit della fase e il codice di autenticazione, sessioni,
registrazione, reset, middleware, Compose e guida, cercando: cosa della sessione del browser può
raggiungere `/mcp`, i middleware globali su `/mcp`, i flussi dell'account su internet, le segnalazioni
accettate prima "perché la dashboard sta sulla tailnet", l'esposizione del deploy e le informazioni
nelle pagine pubbliche. Nessuna segnalazione alta; tre medie, tutte sui flussi dell'account ora
pubblici. Le correzioni sono nel commit di questa sezione, con i loro test.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| 1 | Media | Finché l'istanza non ha utenti, chi fa per primo `POST /register` diventa admin. Il certificato del dominio compare nei log di Certificate Transparency in pochi minuti, e i nomi nuovi vengono scansionati; `/register` (200) e `canRegister` del login dicono che l'istanza è libera. | **C**. In produzione la registrazione chiede il token di setup (`services.SetupToken`, `crypto/rand.Text`, per processo), confrontato in tempo costante; `web` scrive il link con il token nel suo log alla prima apertura di `/register` senza token, e la pagina dice di cercarlo lì. In sviluppo e nei test non serve. Test: `TestTheFirstRegistrationNeedsTheSetupToken`. |
| 2 | Media | Nessun limite per solo indirizzo sui login: con un'email nuova a ogni richiesta, un client fa un bcrypt per richiesta senza limite (anche per utenti inesistenti) e riempie la cache di chiavi; qualche decina al secondo satura la CPU di `web`, dashboard e `/mcp` insieme. | **C**. 30 login falliti al minuto per indirizzo (per /64 in IPv6), controllati prima della password e mai azzerati da un login riuscito. `support/clientip.Network` è il raggruppamento che `/mcp` usava già. Test: `TestLoginFailuresAreLimitedPerAddressOnAnyEmail`. |
| 3 | Media | Il limite di 20 login falliti l'ora per email (auth 1, accettato "perché la dashboard sta sulla tailnet") ora è da internet: chi conosce l'email dell'admin (dalle mail di alert e inviti) lo chiude fuori con 20 richieste l'ora, per sempre. | **C**. Cookie del dispositivo (come OWASP): dopo un login completo (password, e la 2FA se c'è) il browser riceve `ronda_device` con l'email, cifrato da `EncryptCookies`, per 400 giorni; un login da quel browser con quell'email salta il limite per email (restano quelli per email e indirizzo e per indirizzo). Gli altri browser restano limitati. Test: `TestAKnownBrowserSkipsTheLimitPerEmail`. |
| 4 | Bassa | Reset della password: solo 5 al minuto per indirizzo; cambiando indirizzo IPv6 si manda a una casella una mail al minuto (circa 1.400 al giorno), a danno anche della reputazione del mittente. | **C**. 3 l'ora per email, con o senza account (la risposta non dice se l'account esiste); l'indirizzo conta per /64. Test: `TestResetLinksAreLimitedPerEmail`. |
| 5 | Bassa | Chi ha la password ha 20 codici TOTP l'ora (con la tolleranza di un passo, 3 codici validi a tentativo): in un anno circa il 40% di probabilità, senza che il proprietario lo sappia. Le sessioni non hanno durata assoluta (auth 6b). | **A**. Serve la password; la guida chiede la 2FA per l'admin e per gli invitati. Avvisare via mail dei codici sbagliati, o una durata assoluta delle sessioni, sono nei limiti noti di `architecture.md`. |
| 6 | Bassa | `RONDA_WEB_TRUSTED_PROXIES` è tutta la sottorete di Coolify: un altro container su quella rete raggiunge `web:8080` con un `X-Forwarded-For` falso e salta i limiti per indirizzo (deploy 9 si fidava solo del gateway). | **C**, nella guida: la sottorete solo al primo avvio, poi l'IP del container del proxy come `/32` (passo 7 della sequenza); `docs/operations.md` dice cosa succede e cosa fare quando Coolify ricrea il proxy con un IP nuovo. |
| 7 | Info | Un CDN in modalità proxy davanti ai domini fa vedere a Coolify gli IP del CDN: limiti per indirizzo condivisi, e con il punto 3 blocchi più facili. | **C**, nella guida: solo DNS. |
| 8 | Info | Deploy 10d (le ACL di Tailscale limitano chi raggiunge la dashboard) non vale più. | Superato: la dashboard è pubblica, la protegge il login (punti sopra). Anche deploy 10b (la porta di `tailscale serve`) non si applica più. |

Controllato senza esito:
- **`/mcp` in `web`:** route `Bare`, quindi nessuna sessione, CSRF né `auth.Session`; nessuna risposta
  con `Set-Cookie`, con o senza chiave; un cookie di sessione senza chiave riceve `401`; un browser
  (`Origin`) `403`; `/.well-known/oauth-*` `404`; `GET` e `DELETE` `405`. Test:
  `TestMCPIsARouteWithoutSessionOrOAuth`.
- **Middleware globali:** `TrimStrings` e `ConvertEmptyStrings` non toccano il body grezzo che legge
  l'SDK (256 KB, `413`); CORS solo su `api/*`; `TrustHosts` sull'host di `APP_URL` in produzione (anche
  contro il DNS rebinding); i 30 s del framework e gli header di sicurezza valgono anche lì.
- **Proxy:** l'IP del client è la voce più a destra non fidata di `X-Forwarded-For`; il limite in
  memoria dei tentativi falliti su `/mcp` resta per processo, con `web` unico.
- **Account:** nessuna enumerazione (stesso messaggio e stesso costo bcrypt per un'email sconosciuta,
  stesso messaggio del reset); sessione rigenerata prima della 2FA; codici TOTP non riusabili, codici di
  recupero monouso; token degli inviti limitati per indirizzo.
- **Deploy:** `web` con solo `expose`, nessuna porta sull'host; il worker senza dominio né porte;
  `APP_ENV=production` e `APP_DEBUG=false` fissati nella Compose; `/up` e `/healthz` dicono solo se il
  servizio risponde; `/broadcasting/auth` senza canali e dietro sessione e CSRF; `/storage` vuoto.
- **Informazioni:** la versione non è più in `/healthz` né nelle props degli ospiti (solo a chi ha fatto
  login, e nell'`initialize` dell'MCP, dopo la chiave). Test: `TestPublicPagesShowNoVersion`.

Accettato in più dalla fase stessa: `/mcp` usa la CPU e le connessioni di `web`, quindi un uso pesante
di una chiave rallenta la dashboard (limiti noti di `architecture.md`). Nessuna dipendenza nuova: gli
esiti di `govulncheck`, `npm audit` e Trivy della 4E valgono ancora.

## Dopo il primo deploy: l'ultimo evento di ogni issue

`issue_last_events` tiene l'ultimo evento di ogni issue oltre la retention. Review fatta da chi ha scritto
la modifica (non un subagent con un contesto nuovo), su migrazione, scrittura di ingest, letture della
dashboard e dell'MCP, unione delle issue.

| # | Gravità | Segnalazione | Esito |
|---|---|---|---|
| 1 | Media | La tabella sopravvive alla retention: con una chiave DSN pubblica (un browser) si creano fino a `errors_per_minute` issue nuove al minuto, ognuna con un payload fino a 1 MiB conservato per sempre. Prima tutto spariva con la retention. | **C**: payload conservato solo fino a 256 KiB (`MaxKeptBytes`) e al più 10.000 eventi conservati per progetto (`MaxKeptEvents`, contati a ogni ricarica delle chiavi); al peggio 2,5 GB per progetto. Test: `TestIntegrationKeptEventsAreCappedPerProject`. |
| 2 | Bassa | Il payload conservato contiene l'utente, se l'SDK lo manda (`send_default_pii`), anche dopo la retention. | **A**, scritto in "Dati personali" di `architecture.md`: resta finché resta la issue, cioè il progetto. |
| 3 | Info | `ronda_ingest` ha `SELECT` sulle colonne di `issue_last_events`, payload compreso: Postgres lo chiede per leggere `excluded.*` nel `DO UPDATE`. | **A**: sono dati che ingest stesso scrive; niente `DELETE`. Il README di ingest ha il motivo riga per riga (`TestIntegrationIngestGrants`). |

Controllato senza esito: `telemetry.KeptEvent` filtra per `project_id` e per la issue trovata attraverso il
progetto; l'evento esce solo come `telemetry.EventView` (pagina) e da `sdkText` (MCP); con una selezione
sul grafico non compare, né compaiono trace, log o navigazione; l'unione delle issue copia l'evento solo
dentro lo stesso progetto; la riga si cancella con la issue (`on delete cascade`), quindi anche con il
progetto. Nessuna dipendenza nuova.
