package search

const webSearchLong = `Search the web and print results for an AI agent to read.

WHEN TO USE
  Look up current information, documentation, APIs, or sources on the web —
  anything outside your own knowledge or that may have changed recently.
  To find people or companies specifically, use people_search / company_search.

USAGE
  agent-helper web_search [flags] <query words...>
  The query is every positional argument joined with spaces; quoting is optional.

PROVIDERS
  Exa is queried first. Brave Search is used automatically as a fallback when Exa
  is unavailable (quota/monthly limit, invalid key, or a transient error). Keys
  come from EXA_API_KEY / BRAVE_API_KEY (environment or ~/.config/agent-helper/env).

OUTPUT
  Results go to stdout; notices and errors go to stderr (so --json stays clean).

  Default (text): a header line, then one numbered block per result —
      Provider: exa — 3 results for "query"

      1. <title>
         <url>
         <snippet>

  With --json: a single JSON object —
      {"query":"...","provider":"exa|brave",
       "results":[{"title":"...","url":"...","snippet":"..."}]}

  Snippets are capped (~300 chars) to keep output compact; pass --full to return
  them uncapped. Zero results is a success (exit 0) and prints:
  No results found for "query".

  --safe with --json strips C0/DEL/C1 control characters from title, url, and
  snippet so a hostile upstream page cannot smuggle terminal escape sequences or
  other unprintable bytes into the agent's context. Text output is always
  sanitized via output.Line; --safe is the opt-in equivalent for --json.

EXIT CODES
  0   success (including zero results)
  1   runtime failure (network, all providers failed, timeout)
  2   usage error (bad flags/args, empty query)
  3   config error (no API key configured)
  130 canceled (SIGINT)`

const webSearchExample = `  agent-helper web_search golang context cancellation
  agent-helper web_search --json -n 5 "rust async runtime"
  agent-helper web_search --provider brave "open source llm"`

const peopleSearchLong = `Search for PEOPLE using Exa's people vertical (category=people).

WHEN TO USE
  The user explicitly wants to find people — engineers, founders, authors,
  employees, experts. Encode every constraint in the query itself (role,
  company, seniority, location); domain and date filters are not supported.

USAGE
  agent-helper people_search [flags] <query words...>

PROVIDER
  Exa serves the people vertical. If Exa is unavailable, the CLI falls back to a
  general Brave web search (NOT people-specific) so you still get some results.
  Set EXA_API_KEY (and optionally BRAVE_API_KEY).

OUTPUT
  Same shape as web_search (results on stdout, notices on stderr; --json for
  JSON). Each result is a person: the title is their name/role, the url is
  usually a LinkedIn profile, and the snippet summarizes their current role,
  company, and location.

EXIT CODES
  0 success · 1 runtime · 2 usage · 3 config (no key) · 130 canceled`

const peopleSearchExample = `  agent-helper people_search co-founders of Vercel
  agent-helper people_search --json "senior ML engineers at fintech startups"`

const companySearchLong = `Search for COMPANIES using Exa's company vertical (category=company).

WHEN TO USE
  The user explicitly wants to find companies — startups, vendors, competitors,
  organizations. Encode every constraint in the query itself (industry,
  location, stage); domain and date filters are not supported.

USAGE
  agent-helper company_search [flags] <query words...>

PROVIDER
  Exa serves the company vertical. If Exa is unavailable, the CLI falls back to a
  general Brave web search (NOT company-specific). Set EXA_API_KEY (and
  optionally BRAVE_API_KEY).

OUTPUT
  Same shape as web_search (results on stdout, notices on stderr; --json for
  JSON). Each result is a company: the title is its name, the url is its website,
  and the snippet summarizes founding year, headquarters, size, and description.

EXIT CODES
  0 success · 1 runtime · 2 usage · 3 config (no key) · 130 canceled`

const companySearchExample = `  agent-helper company_search vector database startups
  agent-helper company_search --json "fintech companies in Switzerland"`
