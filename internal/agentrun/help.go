package agentrun

const agentRunLong = `Run an Exa Agent (the asynchronous /agent/runs API) and print its result.

WHEN TO USE
  Deeper, structured research that a single web search can't answer — especially
  B2B lead generation and enrichment backed by Exa Connect data sources (Fiber.ai
  and friends). The agent plans, searches, and returns JSON matching your schema.
  This is PREMIUM and SLOWER than web_search: a run is created, then polled to
  completion (seconds to minutes), and each run has a dollar cost (see "Cost").

USAGE
  agent-helper exa_agent_run [flags] <query words...>
  The query is every positional argument joined with spaces; quoting is optional.

PROVIDER
  Exa only — there is NO fallback (unlike web_search). Set EXA_API_KEY (environment
  or ~/.config/agent-helper/env). Attach Connect data sources with --source.

DATA SOURCES (--source, repeatable; default "fiber")
  fiber · similarweb · baselayer · affiliate · particle · financial-datasets · jinko
  Each Connect provider adds its own per-call charge on top of agent compute.

OUTPUT
  Results go to stdout; notices/errors go to stderr (so --json stays clean).

  Default (text): a header, the run cost, then the structured JSON output
  (or the run's text when no schema was requested) —
      Run agent_run_… — completed
      Cost: $0.0123

      { …schema-validated JSON… }

  With --json: the full run object —
      {"id":"…","status":"completed",
       "output":{"text":"…","structured":{…},"grounding":…},
       "usage":{…},"costDollars":{"total":0.0123, …}}

COST
  Every run reports costDollars (agent compute + search + any Connect provider
  charge). It is printed in text mode and included under "costDollars" in --json.

EXIT CODES
  0   success (completed run)
  1   runtime failure (network, run failed/cancelled, timeout, bad key)
  2   usage error (empty query, bad flag, invalid --schema/--effort)
  3   config error (EXA_API_KEY not set)
  130 canceled (SIGINT)`

const agentRunExample = `  agent-helper exa_agent_run Find AI infrastructure companies hiring founding designers
  agent-helper exa_agent_run --json --source fiber "seed-stage fintech startups in the EU"
  agent-helper exa_agent_run --schema @leads-schema.json --effort high "vector DB vendors with open roles"`
