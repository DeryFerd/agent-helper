# agent-helper

A small, modular CLI that AI agents (e.g. Claude Code or a Hermes agent) can shell
out to in order to accomplish tasks. Each capability is a self-contained **module**
(subcommand); adding a new one is a single line of wiring.

Modules today span web search, Exa people/company verticals, the Exa Agent API,
Tallinn's open public-transport data, and worldwide weather — see the table below.

> **Using this from an agent?** See **[AGENTS.md](AGENTS.md)** for a copy-pasteable
> tool contract (invocation, output shapes, exit codes), or run `agent-helper <module> --help`.

## Modules

| Module | Description |
|--------|-------------|
| `web_search` | Web search with a unified result model. **Exa** ([exa.ai](https://exa.ai)) is the primary provider. **Brave Search** ([brave.com/search/api](https://brave.com/search/api/)) is the fallback, used automatically when Exa is unavailable (monthly/quota limit, invalid key, or a transient error), or when only `BRAVE_API_KEY` is set. |
| `people_search` / `company_search` | Exa vertical searches for people and companies (`category=people` / `category=company`). Results carry structured details: role/company/location for people; founding year/HQ/size/description for companies. (Exa-only; if Exa is unavailable they fall back to a general Brave web search.) |
| `exa_agent_run` | Run an **Exa Agent** (the asynchronous `/agent/runs` API) with **Connect** data sources such as **Fiber.ai**, for deeper structured research and **B2B lead generation/enrichment**. A run is created, then polled to completion, and returns JSON matching your schema. Premium and slower than `web_search`; each run has a dollar cost (reported as `costDollars`). **Exa-only — no fallback.** |
| `tallinn_transport` | Query Tallinn's open public-transport data (transport.tallinn.ee) for buses, trolleys, and trams. Subcommands: `route` (plan an A→B journey, with transfers via GTFS), `stop_departures` (live departures from a stop, SIRI feed), and `line_info` (a line's directions, operating days, and ordered stops). **No API key and no external provider — the data is open.** Aliases: `tallinn-transport`, `transport`. |
| `weather` | Look up worldwide weather from **Open-Meteo** ([open-meteo.com](https://open-meteo.com)). Subcommands: `current` (current conditions) and `forecast` (a daily forecast, up to 16 days). Give a place name — geocoded via Open-Meteo's free endpoint — or `--lat`/`--lon`; metric by default, `--units imperial` for °F/mph/inch. **No API key required — Open-Meteo is free for non-commercial use.** Alias: `wx`. |

## Features

- Agent-friendly output: readable text by default, `--json` for structured consumption.
- Results always go to **stdout**; notices and errors always go to **stderr**, so `--json`
  stays parseable even when a fallback notice is printed.
- Stable exit codes for scripting.
- No secrets or configuration are hardcoded — everything comes from environment variables.

## Install

```bash
# From a checkout:
go build -o agent-helper .

# Or install to $GOBIN / $GOPATH/bin:
go install github.com/bepitulaz/agent-helper@latest
```

Requires Go 1.26+.

## Configuration

Each setting is resolved from two sources, in order of precedence:

1. **Environment variables** (win if set).
2. **Key file** — `~/.config/agent-helper/env` (or `$XDG_CONFIG_HOME/agent-helper/env`,
   or the path in `$AGENT_HELPER_CONFIG`).

The key file lets agents call the CLI from **any directory without exporting anything** —
set your keys once and forget them.

**All keys are optional.** The CLI itself needs none — it runs, and `--help` works, with
nothing configured. Each **module** reads only the variable(s) it needs and, if a required
key is missing, rejects just that invocation with a config error (exit code `3`) while every
other module keeps working. Configure only the services whose modules you actually use.

| Variable | Needed by | Description |
|----------|-----------|-------------|
| `EXA_API_KEY` | `web_search`\*, `people_search`, `company_search`, `exa_agent_run` | Exa API key — https://dashboard.exa.ai |
| `BRAVE_API_KEY` | `web_search` (fallback / standalone) | Brave Search API key — https://api-dashboard.search.brave.com |
| `AGENT_HELPER_TIMEOUT` | `web_search` | Request timeout as a Go duration (e.g. `15s`). Default `20s`. |
| `EXA_BASE_URL` | search modules | Override the Exa `/search` endpoint (proxy / self-host / testing). |
| `EXA_AGENT_BASE_URL` | `exa_agent_run` | Override the Exa Agent `/agent/runs` endpoint. |
| `BRAVE_BASE_URL` | `web_search` | Override the Brave endpoint. |
| `TALLINN_TRANSPORT_BASE_URL` | `tallinn_transport` | Override the Tallinn transport host (testing only). |
| `WEATHER_BASE_URL` | `weather` | Override the Open-Meteo forecast host (testing only). |
| `WEATHER_GEOCODE_URL` | `weather` | Override the Open-Meteo geocoding host (testing only). |
| `AGENT_HELPER_CONFIG` | all | Override the key-file path. |

\* `web_search` needs **either** `EXA_API_KEY` **or** `BRAVE_API_KEY` (Exa preferred, Brave
fallback); the people/company verticals and `exa_agent_run` require `EXA_API_KEY`.
**`tallinn_transport` and `weather` need no key** — their data sources are open, so they work with nothing configured.

### Recommended: the key file

```bash
mkdir -p ~/.config/agent-helper
cat > ~/.config/agent-helper/env <<'EOF'
EXA_API_KEY=your-exa-key
BRAVE_API_KEY=your-brave-key
EOF
chmod 600 ~/.config/agent-helper/env
```

The file is plain `KEY=VALUE` (a leading `export ` and surrounding quotes are tolerated;
`#` comments and blank lines are ignored). Environment variables still override it.

### Alternative: environment variables

```bash
export EXA_API_KEY="your-exa-key"
export BRAVE_API_KEY="your-brave-key"
```

## Usage

```
agent-helper web_search [flags] <query...>
```

The query can be passed unquoted (all positional args are joined) or quoted:

```bash
agent-helper web_search golang context cancellation
agent-helper web_search --json -n 5 "rust async runtime"
agent-helper web_search --provider brave "open source llm"

# Exa verticals — search explicitly for people or companies:
agent-helper people_search co-founders of Vercel
agent-helper company_search --json "vector database startups"

# Exa Agent + Connect (Fiber.ai) — B2B lead generation (async run, premium):
agent-helper exa_agent_run Find AI infrastructure companies hiring founding designers
agent-helper exa_agent_run --json --source fiber --effort high "seed-stage fintech in the EU"

# Tallinn public transport (with transfers via GTFS) — routes, live departures, line info:
agent-helper tallinn_transport route --from "Viru" --to "Kadriorg"
agent-helper tallinn_transport stop_departures --stop "Viru" --next 5 --json
agent-helper tallinn_transport line_info --line 3 --transport tram

# Weather (Open-Meteo, no key) — current conditions and daily forecast:
agent-helper weather current "Tallinn"
agent-helper weather forecast "Berlin" --days 5 --json
agent-helper weather current --lat 59.44 --lon 24.75 --units imperial
```

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-n`, `--count` | `10` | Number of results (clamped to 1–25; Brave caps at 20). |
| `--json` | `false` | Emit JSON instead of text. |
| `--provider` | `auto` | Provider selection: `auto`, `exa`, or `brave`. |
| `--timeout` | `0` | Override the request timeout (e.g. `15s`). `0` uses the default. |
| `--full` | `false` | Return full snippets (bypass the ~300-char cap). |

### Example output

```
Provider: exa — 2 results for "golang context cancellation"

1. Go Concurrency Patterns: Context
   https://go.dev/blog/context
   The context package makes it easy to pass request-scoped values … cancellation signals across API boundaries

2. context package - Go
   https://pkg.go.dev/context
   Package context defines the Context type
```

## Provider fallback

In `auto` mode (the default) the CLI tries **Exa first**, then **Brave**:

| Exa outcome | Behavior |
|-------------|----------|
| Success | Return Exa results |
| `EXA_API_KEY` not set | Skip Exa; Brave becomes primary |
| Quota / monthly limit (HTTP 402/429), invalid key (401/403) | Fall back to Brave |
| Transient failure (5xx, network, timeout) | Fall back to Brave |
| Malformed request (HTTP 400/422) | Return the error (no fallback) |

A one-line `notice: ...` is written to **stderr** whenever a fallback occurs.

`people_search` / `company_search` fall back to a general Brave web search when Exa
is unavailable. **`exa_agent_run` does not fall back** — it is Exa-only and requires
`EXA_API_KEY`. **`tallinn_transport` and `weather` are unrelated to this** — they use no
Exa/Brave provider and need no key, so they never emit a config error (exit `3`).

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | Success (including zero results) |
| `1` | Runtime failure (network, all providers exhausted, timeout) |
| `2` | Usage error (bad flags/args, empty query, unknown command) |
| `3` | Config error (no provider configured, or a forced provider's key missing) |
| `130` | Canceled via SIGINT |

## Extending: adding a new module

1. Create `internal/<module>/command.go` exposing `func NewCommand() *cobra.Command`.
2. Register it in `internal/cli/root.go`:
   ```go
   root.AddCommand(yourmodule.NewCommand())
   ```
3. Add a **receipt** to your module's section in `AGENTS.md`: one real
   invocation with its input, output, and what an agent should verify before
   trusting it (see [CONTRIBUTING.md](CONTRIBUTING.md)).

Keep provider/business logic in the module package and reuse `internal/output` for rendering.

## Development

```bash
go test ./...     # run the test suite (no network calls)
go vet ./...
go build -o agent-helper .
```

## Contributing

Vibe-coded PRs are welcome. Three rules: (1) AI-written code is fine;
(2) commits with an AI `Co-authored-by:` trailer are auto-rejected by CI;
(3) every module ships a **receipt** (input, tool call, output, and what to
verify) in its AGENTS.md section. See **[CONTRIBUTING.md](CONTRIBUTING.md)**.

## License

MIT — see [LICENSE](LICENSE).
