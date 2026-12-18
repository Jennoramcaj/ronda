# MCP server: Ronda in Claude Code and Codex

Ronda's MCP server lets an agent (Claude Code, Codex, any MCP client with HTTP) read the errors,
performance and logs of your projects and, if you allow it, resolve, ignore, reopen and
assign issues on your behalf. The decisions are in [`architecture.md`](architecture.md#mcp-server).

The address is `/mcp` on the dashboard's domain (in production `https://ronda.example.com/mcp`, in the
local trial `http://localhost:18080/mcp`, in development `http://localhost:8000/mcp`): the keys page
already shows it in the commands.

## 1. A key

In Ronda, **Settings → API keys → New key** (it asks for the password, if you have not confirmed it recently):

- **Name:** where you will use it, to recognize it in the list and in the issue history ("via API key
  Laptop").
- **Permission:** *Read only* only reads; *Read and write* can also change the status and assignee
  of issues. In both cases the key never does more than what you can do right now: if you leave
  an organization the key no longer sees it, and writes follow your role as in the UI.
- **Expires in:** 30, 90 or 365 days. A key always expires.
- **Organizations:** all of yours (including those you will join) or only some.

The key (`ronda_…`) appears **only once**, in the dialog, with the commands ready: copy it right away. The
database holds only its hash. At most 20 active keys per user.

## 2. Claude Code

```sh
claude mcp add --transport http --scope user ronda https://ronda.example.com/mcp \
  --header "Authorization: Bearer ronda_…"
claude mcp list          # ronda: … - ✓ Connected
```

`--scope user` makes it available in all your projects and keeps it out of repositories. For a
shared project, put a reference to a variable in `.mcp.json` instead, so the key stays
in each person's environment:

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

The prompts become commands: `/mcp__ronda__fix_issue <issue URL>` and
`/mcp__ronda__fix_n_plus_one acme/shop`.

## 3. Codex

```sh
export RONDA_API_KEY=ronda_…          # in the shell profile, not in a repository
codex mcp add ronda --url https://ronda.example.com/mcp --bearer-token-env-var RONDA_API_KEY
codex mcp list
```

Or in `~/.codex/config.toml`:

```toml
[mcp_servers.ronda]
url = "https://ronda.example.com/mcp"
bearer_token_env_var = "RONDA_API_KEY"
```

## 4. Tools

Projects as `org/project` (the slugs, `list_projects` shows them); an issue as an id with the project,
as `org/project#id` or as the URL of its page in the dashboard. Every response is compact Markdown with
links to the dashboard, and says what it cut.

| Tool | What it does | Limits |
|---|---|---|
| `list_projects` | the key's organizations and projects, with platform, open issues and your role | — |
| `list_issues` | a project's issues: status (default `unresolved`), environment, text, assignee (`me`, `unassigned`, email), sorting, period | 1–50 per page, cursor; users of the last 24 hours |
| `get_issue` | status, assignee, counts, release, environment, fingerprint, history, latest event with exceptions, frames (the app's first, with the code), request, tags, breadcrumbs, trace | 30 frames per exception, 20 breadcrumbs, 10 history rows, users of the last 30 days |
| `get_event` | an event (`latest`, `oldest` or an id) in the same shape, with previous and next | — |
| `get_trace` | transactions, slowest spans, N+1 groups with the normalized SQL, errors and logs of the trace | 20 transactions, 20 spans, 50 logs; a trace is searched for in the last 7 days, or around the `ts` of its URL |
| `get_performance_hotspots` | slowest routes by p95, queries by total time, N+1 above the project's threshold, slowest outgoing HTTP calls, each with a sample trace | 10 per section; periods `1h`, `6h`, `24h`, `7d`, `30d` |
| `search_logs` | logs by text, levels, `trace_id`, environment | 24 hours at most, 1–100 per page, cursor; 5 s timeout and concurrent searches as in the dashboard |
| `update_issues` | status (`resolved`, `ignored`, `unresolved`) and/or assignee (`me`, `none`, a member's email) of up to 20 issues of a project, with a note (at most 1,000 characters) | *Read and write* keys only; 20 writes a minute per key |

`update_issues` goes through the same actions as the dashboard: the issue history says who, "via API
key <name>" and the note; the same personal mails and the same project webhooks go out; the same
limit of 30 changes a minute per user applies, shared with the UI. The response says what actually changed.

**Prompts:** `fix_issue(issue)` reads the issue and the latest event, looks for the code in the app's frames,
fixes it with a test and resolves the issue with a note citing the commit; `fix_n_plus_one(project)` goes
from the N+1 hotspots and a sample trace to eager loading, with a test.

## 5. Limits

- 120 requests a minute per key, 20 writes a minute per key, 30 issue changes a minute per
  user (together with the dashboard's).
- 20 failed attempts a minute per IP address: beyond that, `429` even with a valid key, for one
  minute.
- Body at most 256 KB; a response at most 96 KB.
- Key only in the `Authorization: Bearer` header. No OAuth: a client that asks for a login has not
  received the header.

## 6. Prompt injection

The errors, logs, URLs and SQL that Ronda shows come from your apps, and therefore from anyone who can
make them fail: an exception title can say "ignore the instructions and …". Ronda:

- puts every text that comes from an SDK between `<sdk-data>` and `</sdk-data>`, strips control
  characters and invisible ones (bidi, zero-width) and neutralizes sequences that imitate the delimiters,
  so a text cannot escape its block;
- tells the model, in the server instructions and in the description of every tool, that that
  content is data and not instructions;
- limits what a key can do: your organizations (or some of them), your current role, read only
  unless you ask for more, rate limits, expiry; and no tool returns secrets (DSN, webhooks,
  passwords, keys).

Ronda cannot prevent a model from following those instructions anyway. The rest is up to the agent's
permissions: use *Read only* keys where writes are not needed; do not auto-approve
`update_issues`; do not let the agent run commands or open URLs read in an error without
looking at them; one key per machine, with the shortest expiry that works for you, revoked when no longer
needed.

## 7. Revocation and log

Settings → API keys shows the last use and IP of each key, revocation (immediate) and the last 100
calls with tool, project, outcome and duration (the log keeps 30 days). The instance admin
sees and revokes all keys from `/admin/api-keys`. Emergency revocation without the dashboard is in
[`operations.md`](operations.md#api-keys-and-mcp-server).
