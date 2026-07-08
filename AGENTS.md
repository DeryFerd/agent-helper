# AGENTS.md — using `agent-helper`

This file tells an AI agent how to use the `agent-helper` CLI. It is safe to paste
the "Tool contract" section directly into an agent's system prompt or tool docs.

`agent-helper` is a modular command-line tool. Each capability is a subcommand
("module"). The tool prints results to **stdout** and all notices/errors to
**stderr**, and returns a **stable exit code** — so you can script it reliably.

Discover anything at runtime with:

```
agent-helper --help                # list modules
agent-helper <module> --help       # usage, flags, output format, exit codes
```

---

## Module: `web_search`

Search the web and read the results.

### Tool contract

- **Command:** `agent-helper web_search [flags] <query words...>`
- **Query:** every positional argument, joined with spaces. Quoting is optional
  (`agent-helper web_search rust async runtime` == `agent-helper web_search "rust async runtime"`).
- **When to use:** to look up current information, documentation, APIs, or sources
  on the web — anything outside your knowledge or that may have changed.
- **Providers:** Exa is queried first; Brave Search is used automatically as a
  fallback if Exa is unavailable. You do not choose this — it is automatic.

### Flags

| Flag | Default | Meaning |
|------|---------|---------|
| `-n`, `--count <int>` | `10` | Number of results (1–25). |
| `--json` | off | Emit a JSON object instead of text. Use this for parsing. |
| `--full` | off | Return full snippets (bypass the ~300-char cap). |
| `--provider <auto\|exa\|brave>` | `auto` | Force a provider. Leave as `auto`. |
| `--timeout <dur>` | default 20s | e.g. `15s`. |

### Output

Results go to **stdout**; a one-line fallback `notice:` (if any) and errors go to
**stderr**. Prefer `--json` when you need to parse.

**Text (default):**

```
Provider: exa — 3 results for "golang context cancellation"

1. Go Concurrency Patterns: Context
   https://go.dev/blog/context
   The context package makes it easy to pass request-scoped values … cancellation signals …

2. ...
```

**JSON (`--json`):**

```json
{
  "query": "golang context cancellation",
  "provider": "exa",
  "results": [
    { "title": "…", "url": "https://…", "snippet": "…" }
  ]
}
```

- `provider` is the backend that actually served the results (`exa` or `brave`).
- Snippets are capped at ~300 characters unless `--full` is passed.
- Zero results is a **success** (exit 0): text prints `No results found for "query".`
  and JSON has an empty `results` array.

### Exit codes

| Code | Meaning | What to do |
|------|---------|-----------|
| `0` | Success (including zero results) | Read stdout. |
| `1` | Runtime failure (network, all providers failed, timeout) | Retry or report; check stderr. |
| `2` | Usage error (bad flags/args, empty query) | Fix the command. |
| `3` | Config error (no API key configured) | Keys are missing — see Configuration. |
| `130` | Canceled (SIGINT) | The call was interrupted. |

### Examples

```bash
# Basic lookup (text)
agent-helper web_search golang context cancellation

# Parseable, 5 results
agent-helper web_search --json -n 5 "rust async runtime"

# Full-length snippets
agent-helper web_search --full "postgres logical replication tutorial"
```

### Recommended usage pattern

```bash
if out=$(agent-helper web_search --json -n 5 "your query"); then
    # exit 0: parse "$out" as JSON
    echo "$out"
else
    # non-zero: inspect stderr and the exit code above
    echo "search failed (exit $?)" >&2
fi
```

---

## Module: `people_search`

Find **people** via Exa's people vertical (`category=people`).

- **Command:** `agent-helper people_search [flags] <query words...>`
- **When to use:** the user explicitly wants to find people — engineers, founders,
  authors, employees, experts. Encode every constraint in the query (role,
  company, seniority, location); domain and date filters are not supported.
- **Same flags, output shape, and exit codes as `web_search`.** Each result is a
  person: `title` is the name, `url` is usually a LinkedIn profile, and `snippet`
  summarizes their current role, company, and location.
- **Fallback:** Exa-only vertical. If Exa is unavailable it falls back to a
  general Brave web search (not people-specific).

```bash
agent-helper people_search co-founders of Vercel
agent-helper people_search --json "senior ML engineers at fintech startups"
```

## Module: `company_search`

Find **companies** via Exa's company vertical (`category=company`).

- **Command:** `agent-helper company_search [flags] <query words...>`
- **When to use:** the user explicitly wants to find companies — startups,
  vendors, competitors, organizations. Encode every constraint in the query
  (industry, location, stage); domain and date filters are not supported.
- **Same flags, output shape, and exit codes as `web_search`.** Each result is a
  company: `title` is the name, `url` is the website, and `snippet` summarizes
  founding year, headquarters, size, and description.
- **Fallback:** Exa-only vertical. If Exa is unavailable it falls back to a
  general Brave web search (not company-specific).

```bash
agent-helper company_search vector database startups
agent-helper company_search --json "fintech companies in Switzerland"
```

---

## Module: `exa_agent_run`

Run an **Exa Agent** (the asynchronous `POST /agent/runs` API) with **Connect**
data sources such as **Fiber.ai**. Use it for deeper, structured research —
especially **B2B lead generation and enrichment** — where a single web search is
not enough. The agent plans, searches, and returns JSON matching your schema.

> **This is premium and slower than `web_search`.** A run is *created* and then
> *polled* to completion (seconds to minutes), and **each run costs money**
> (agent compute + search + any Connect provider charge). It is **Exa-only —
> there is no Brave fallback.**

### Tool contract

- **Command:** `agent-helper exa_agent_run [flags] <query words...>`
- **Query:** every positional argument joined with spaces (quoting optional). Put
  every constraint in the query itself (industry, stage, location, signal).
- **When to use:** the user wants lead lists / enrichment / structured research
  backed by Connect data providers — not a quick lookup (use `web_search` for that).
- **Provider:** Exa only. Requires `EXA_API_KEY`. No fallback.

### Flags

| Flag | Default | Meaning |
|------|---------|---------|
| `--json` | off | Emit the full run object as JSON (id, status, output, usage, `costDollars`). Use for parsing. |
| `--source <name>` | `fiber` | Connect data source; repeatable (`--source fiber --source similarweb`). Known: `fiber`, `similarweb`, `baselayer`, `affiliate`, `particle`, `financial-datasets`, `jinko`. |
| `--effort <level>` | server's | Cost/effort preset: `minimal\|low\|medium\|high\|xhigh\|auto`. |
| `--schema <json\|@file>` | `{"type":"object"}` | Output JSON Schema — inline JSON or `@path/to/file`. Constrains the structured result. |
| `--timeout <dur>` | `3m` | Overall deadline spanning create + polling, e.g. `5m`. |

### Output

Results go to **stdout**; notices/errors to **stderr** (so `--json` stays clean).

**Text (default):** a header, the run cost, then the structured JSON output (or
the run's text when no schema was requested):

```
Run agent_run_… — completed
Cost: $0.0342

{
  "companies": [ { "name": "Acme AI", "role": "Founding Designer", "url": "…" } ]
}
```

**JSON (`--json`):** the full run object —

```json
{
  "id": "agent_run_…",
  "status": "completed",
  "output": { "text": "", "structured": { }, "grounding": … },
  "usage": { "searches": 7, "agentComputeUnits": 3.2 },
  "costDollars": { "total": 0.0342, "agentCompute": 0.02, "search": 0.0142 }
}
```

- The structured result is under `output.structured` (validated against `--schema`).
- Every run reports its dollar cost under `costDollars` (also printed in text mode).

### Exit codes

Same contract as the other modules:

| Code | Meaning | What to do |
|------|---------|-----------|
| `0` | Success (completed run) | Read stdout. |
| `1` | Runtime failure (network, run failed/cancelled, timeout, bad key) | Retry or report; check stderr. |
| `2` | Usage error (empty query, bad flag, invalid `--schema`/`--effort`) | Fix the command. |
| `3` | Config error (`EXA_API_KEY` not set) | Set the key — see Configuration. |
| `130` | Canceled (SIGINT) | The call was interrupted. |

### Examples

```bash
# B2B lead-gen via Fiber (text)
agent-helper exa_agent_run Find AI infrastructure companies hiring founding designers

# Parseable, with a data source and effort level
agent-helper exa_agent_run --json --source fiber --effort high "seed-stage fintech in the EU"

# Constrain the columns with your own schema
agent-helper exa_agent_run --schema @leads-schema.json "vector DB vendors with open design roles"
```

---

## Configuration (keys)

**All keys are optional.** The CLI needs none to run; each module reads only the
key(s) it uses and rejects just that call with exit code `3` if a required key is
missing — other modules keep working. Configure only the services you use.
Resolution per variable: **environment variable first, then the key file.**

- `EXA_API_KEY` — used by `web_search` (preferred), `people_search`, `company_search`,
  `exa_agent_run` (https://dashboard.exa.ai)
- `BRAVE_API_KEY` — used by `web_search` as fallback / standalone
  (https://api-dashboard.search.brave.com)

`web_search` needs either key; the people/company verticals and `exa_agent_run`
need `EXA_API_KEY`.

Key file (recommended so any agent can call the tool from any directory with no
`export`): `~/.config/agent-helper/env` (or `$XDG_CONFIG_HOME/agent-helper/env`, or
`$AGENT_HELPER_CONFIG`), one `KEY=VALUE` per line:

```
EXA_API_KEY=your-exa-key
BRAVE_API_KEY=your-brave-key
```

Exit code `3` from a module means a key it needs was not resolvable.

---

## For agents working ON this repository

- **Language/layout:** Go (1.26+). Entry point `main.go`; code under `internal/`
  (`agentrun`, `cli`, `clierr`, `config`, `httpx`, `output`, `search`). Cobra for
  commands. Module packages own their provider/business logic; `clierr` holds the
  error types whose Go type drives the process exit code.
- **Build:** `go build -o agent-helper .` · **Install:** `go install .`
- **Test:** `go test ./...` (no network — providers are tested against `httptest`;
  the orchestrator against stubs). **Vet/format:** `go vet ./...`, `gofmt -w .`
- **Add a module:** create `internal/<module>/command.go` exposing
  `func NewCommand() *cobra.Command`, then register it in `internal/cli/root.go`
  with `root.AddCommand(<module>.NewCommand())`. Reuse `internal/output` for
  rendering and keep the stdout=results / stderr=diagnostics discipline. Return
  `clierr.UsageError` / `clierr.ConfigError` for bad-invocation / missing-key
  failures so they map to the usage (2) / config (3) exit codes.
- **Config is service-agnostic:** a module declares its OWN env-var names and reads
  them via `config.Load().Get("MY_KEY")` (env first, then key file), then validates —
  return `clierr.ConfigError` if a required key is empty. Do **not** add per-service
  fields to `internal/config`; no key is ever globally required, so unrelated modules
  keep working when a given service is unconfigured.
- **Constraints:** open-source repo — never hardcode API keys, secrets, or PII;
  keys come only from the environment or the key file.
