package search

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bepitulaz/agent-helper/internal/config"
	"github.com/bepitulaz/agent-helper/internal/httpx"
)

const (
	defaultCount = 10
	minCount     = 1
	maxCount     = 25
)

// NewCommand returns the `web_search` module command.
func NewCommand() *cobra.Command {
	var (
		count    int
		asJSON   bool
		provider string
		timeout  time.Duration
		full     bool
	)

	cmd := &cobra.Command{
		Use:     "web_search [query...]",
		Aliases: []string{"web-search", "search"},
		Short:   "Search the web via Exa (primary) with Brave fallback",
		Long: `Search the web and print results for an AI agent to read.

WHEN TO USE
  Look up current information, documentation, APIs, or sources on the web —
  anything outside your own knowledge or that may have changed recently.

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

EXIT CODES
  0   success (including zero results)
  1   runtime failure (network, all providers failed, timeout)
  2   usage error (bad flags/args, empty query)
  3   config error (no API key configured)
  130 canceled (SIGINT)`,
		Example: `  agent-helper web_search golang context cancellation
  agent-helper web_search --json -n 5 "rust async runtime"
  agent-helper web_search --provider brave "open source llm"`,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			terms := strings.TrimSpace(strings.Join(args, " "))
			if terms == "" {
				return &UsageError{Msg: "missing search query; usage: agent-helper web_search [query...]"}
			}
			if count < minCount {
				count = minCount
			}
			if count > maxCount {
				count = maxCount
			}

			cfg := config.Load()
			effTimeout := cfg.Timeout
			if timeout > 0 {
				effTimeout = timeout
			}

			orch, err := NewOrchestrator(Options{
				ExaKey:       cfg.ExaAPIKey,
				BraveKey:     cfg.BraveAPIKey,
				Provider:     provider,
				Client:       httpx.New(),
				ExaBaseURL:   cfg.ExaBaseURL,
				BraveBaseURL: cfg.BraveBaseURL,
				Notice: func(format string, a ...any) {
					fmt.Fprintf(cmd.ErrOrStderr(), format, a...)
				},
			})
			if err != nil {
				return err
			}

			// One deadline spans the primary request and any fallback.
			ctx, cancel := context.WithTimeout(cmd.Context(), effTimeout)
			defer cancel()

			resp, err := orch.Search(ctx, Query{Terms: terms, Count: count})
			if err != nil {
				return err
			}
			applySnippetPolicy(resp, full)
			return Render(cmd.OutOrStdout(), resp, asJSON)
		},
	}

	cmd.Flags().IntVarP(&count, "count", "n", defaultCount, "number of results (1-25)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit JSON instead of text")
	cmd.Flags().StringVar(&provider, "provider", "auto", "provider: auto|exa|brave")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "request timeout, e.g. 15s (0 = default)")
	cmd.Flags().BoolVar(&full, "full", false, "return full snippets (no length cap)")

	return cmd
}
