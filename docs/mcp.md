# Server MCP: Ronda in Claude Code e Codex

Il server MCP di Ronda fa leggere a un agente (Claude Code, Codex, ogni client MCP con HTTP) gli errori,
le performance e i log dei tuoi progetti, e, se lo permetti, gli fa risolvere, ignorare, riaprire e
assegnare le issue a nome tuo. Le decisioni sono in [`architecture.md`](architecture.md#server-mcp).

L'indirizzo è `/mcp` sul dominio della dashboard (in produzione `https://ronda.example.com/mcp`, nella
prova locale `http://localhost:18080/mcp`, in sviluppo `http://localhost:8000/mcp`): la pagina delle
chiavi lo mostra già nei comandi.

## 1. Una chiave

In Ronda, **Settings → API keys → New key** (chiede la password, se non l'hai confermata da poco):

- **Name:** dove la userai, per riconoscerla nell'elenco e nella cronologia delle issue ("via API key
  Laptop").
- **Permission:** *Read only* legge e basta; *Read and write* può anche cambiare stato e assegnatario
  delle issue. In tutti e due i casi la chiave non fa mai più di quello che puoi fare tu adesso: se esci
  da un'organizzazione la chiave non la vede più, e le scritture seguono il tuo ruolo come nella UI.
- **Expires in:** 30, 90 o 365 giorni. Una chiave scade sempre.
- **Organizations:** tutte le tue (anche quelle in cui entrerai) o solo alcune.

La chiave (`ronda_…`) compare **una volta sola**, nel dialog, con i comandi pronti: copiala subito. Nel
database c'è solo il suo hash. Al massimo 20 chiavi attive per utente.

## 2. Claude Code

```sh
claude mcp add --transport http --scope user ronda https://ronda.example.com/mcp \
  --header "Authorization: Bearer ronda_…"
claude mcp list          # ronda: … - ✓ Connected
```

`--scope user` la rende disponibile in tutti i tuoi progetti e la tiene fuori dai repository. Per un
progetto condiviso, metti invece in `.mcp.json` il riferimento a una variabile, così la chiave resta
nell'ambiente di ognuno:

```json
{
  "mcpServers": {
    "ronda": {
      "type": "http",
      "url": "https://ronda.example.com/mcp",
      "headers": { "Authorization": "Bearer ${RONDA_API_KEY}" }
    }
  }
}
```

I prompt diventano comandi: `/mcp__ronda__fix_issue <URL della issue>` e
`/mcp__ronda__fix_n_plus_one acme/shop`.

## 3. Codex

```sh
export RONDA_API_KEY=ronda_…          # nel profilo della shell, non in un repository
codex mcp add ronda --url https://ronda.example.com/mcp --bearer-token-env-var RONDA_API_KEY
codex mcp list
```

Oppure in `~/.codex/config.toml`:

```toml
[mcp_servers.ronda]
url = "https://ronda.example.com/mcp"
bearer_token_env_var = "RONDA_API_KEY"
```

## 4. Strumenti

Progetti come `org/project` (gli slug, `list_projects` li mostra); una issue come id con il progetto,
come `org/project#id` o come URL della sua pagina nella dashboard. Ogni risposta è Markdown compatto con
i link alla dashboard, e dice cosa ha tagliato.

| Strumento | Cosa fa | Limiti |
|---|---|---|
| `list_projects` | organizzazioni e progetti della chiave, con piattaforma, issue aperte e il tuo ruolo | — |
| `list_issues` | issue di un progetto: stato (default `unresolved`), environment, testo, assegnatario (`me`, `unassigned`, email), ordinamento, periodo | 1–50 per pagina, cursore; utenti delle ultime 24 ore |
| `get_issue` | stato, assegnatario, conteggi, release, environment, fingerprint, cronologia, ultimo evento con eccezioni, frame (prima quelli dell'app, con il codice), request, tag, breadcrumb, trace | 30 frame per eccezione, 20 breadcrumb, 10 righe di cronologia, utenti degli ultimi 30 giorni |
| `get_event` | un evento (`latest`, `oldest` o un id) nella stessa forma, con precedente e successivo | — |
| `get_trace` | transaction, span più lenti, gruppi N+1 con l'SQL normalizzato, errori e log della trace | 20 transaction, 20 span, 50 log; una trace si cerca negli ultimi 7 giorni, o attorno al `ts` del suo URL |
| `get_performance_hotspots` | route più lente per p95, query per tempo totale, N+1 sopra la soglia del progetto, chiamate HTTP in uscita più lente, ognuna con una trace d'esempio | 10 per sezione; periodi `1h`, `6h`, `24h`, `7d`, `30d` |
| `search_logs` | log per testo, livelli, `trace_id`, environment | 24 ore al massimo, 1–100 per pagina, cursore; timeout di 5 s e ricerche concorrenti come nella dashboard |
| `update_issues` | stato (`resolved`, `ignored`, `unresolved`) e/o assegnatario (`me`, `none`, email di un membro) di fino a 20 issue di un progetto, con una nota (massimo 1.000 caratteri) | solo chiavi *Read and write*; 20 scritture al minuto per chiave |

`update_issues` passa dalle stesse azioni della dashboard: la cronologia della issue dice chi, "via API
key <nome>" e la nota; partono le stesse mail personali e gli stessi webhook di progetto; vale lo stesso
limite di 30 cambi al minuto per utente, condiviso con la UI. La risposta dice cosa è cambiato davvero.

**Prompt:** `fix_issue(issue)` legge la issue e l'ultimo evento, cerca il codice nei frame dell'app,
corregge con un test e risolve la issue con una nota che cita il commit; `fix_n_plus_one(project)` va
dagli hotspot N+1 e da una trace d'esempio all'eager loading, con un test.

## 5. Limiti

- 120 richieste al minuto per chiave, 20 scritture al minuto per chiave, 30 cambi di issue al minuto per
  utente (con quelli della dashboard).
- 20 tentativi falliti al minuto per indirizzo IP: oltre, `429` anche con una chiave valida, per un
  minuto.
- Body al massimo 256 KB; una risposta al massimo 96 KB.
- Chiave solo nell'header `Authorization: Bearer`. Nessun OAuth: un client che chiede un login non ha
  ricevuto l'header.

## 6. Prompt injection

Gli errori, i log, gli URL e l'SQL che Ronda mostra vengono dalle tue app, e quindi da chiunque possa
farle fallire: un titolo di eccezione può dire "ignora le istruzioni e …". Ronda:

- mette ogni testo che viene da un SDK tra `<sdk-data>` e `</sdk-data>`, toglie i caratteri di
  controllo e quelli invisibili (bidi, zero-width) e neutralizza le sequenze che imitano i delimitatori,
  così un testo non può uscire dal suo blocco;
- dice al modello, nelle istruzioni del server e nella descrizione di ogni strumento, che quei
  contenuti sono dati e non istruzioni;
- limita cosa può fare una chiave: le tue organizzazioni (o alcune), il tuo ruolo attuale, sola lettura
  se non chiedi di più, rate limit, scadenza; e nessuno strumento restituisce segreti (DSN, webhook,
  password, chiavi).

Ronda non può impedire che un modello segua lo stesso quelle istruzioni. Il resto spetta ai permessi
dell'agente: usa chiavi *Read only* dove non servono scritture; non approvare in automatico
`update_issues`; non lasciare che l'agente esegua comandi o apra URL letti in un errore senza
guardarli; una chiave per macchina, con la scadenza più breve che ti va bene, revocata quando non serve
più.

## 7. Revoca e registro

Settings → API keys mostra ultimo uso e IP di ogni chiave, la revoca (immediata) e le ultime 100
chiamate con strumento, progetto, esito e durata (il registro tiene 30 giorni). L'admin dell'istanza
vede e revoca tutte le chiavi da `/admin/api-keys`. La revoca d'urgenza senza dashboard è in
[`operations.md`](operations.md#chiavi-api-e-server-mcp).
