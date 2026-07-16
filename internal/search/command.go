package search

import (
	"context"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bepitulaz/agent-helper/internal/config"
	"github.com/bepitulaz/agent-helper/internal/httpx"
	"github.com/bepitulaz/agent-helper/internal/log"
)

const (
	defaultCount   = 10
	minCount       = 1
	maxCount       = 25
	maxQueryLength = 2048 // Reasonable cap; Exa/Brave reject longer queries with opaque errors
)

// commandSpec parameterizes a search subcommand. An empty category is a general
// web search; "people" and "company" select Exa verticals.
type commandSpec struct {
	use      string
	aliases  []string
	short    string
	long     string
	example  string
	category string
}

// NewCommand returns the general `web_search` module command.
func NewCommand() *cobra.Command {
	return newSearchCommand(commandSpec{
		use:     "web_search [query...]",
		aliases: []string{"web-search", "search"},
		short:   "Search the web via Exa (primary) with Brave fallback",
		long:    webSearchLong,
		example: webSearchExample,
	})
}

// NewPeopleCommand returns the `people_search` command (Exa people vertical).
func NewPeopleCommand() *cobra.Command {
	return newSearchCommand(commandSpec{
		use:      "people_search [query...]",
		aliases:  []string{"people-search", "people"},
		short:    "Search for people via Exa's people vertical",
		long:     peopleSearchLong,
		example:  peopleSearchExample,
		category: "people",
	})
}

// NewCompanyCommand returns the `company_search` command (Exa company vertical).
func NewCompanyCommand() *cobra.Command {
	return newSearchCommand(commandSpec{
		use:      "company_search [query...]",
		aliases:  []string{"company-search", "company"},
		short:    "Search for companies via Exa's company vertical",
		long:     companySearchLong,
		example:  companySearchExample,
		category: "company",
	})
}

func newSearchCommand(spec commandSpec) *cobra.Command {
	var (
		count    int
		asJSON   bool
		provider string
		timeout  time.Duration
		full     bool
	)

	cmd := &cobra.Command{
		Use:           spec.use,
		Aliases:       spec.aliases,
		Short:         spec.short,
		Long:          spec.long,
		Example:       spec.example,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			terms := strings.TrimSpace(strings.Join(args, " "))
			if terms == "" {
				return &UsageError{Msg: "missing search query; usage: agent-helper " + commandName(spec.use) + " [query...]"}
			}
			if len(terms) > maxQueryLength {
				return &UsageError{Msg: "search query too long (max 2048 characters)"}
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

			exaBase, braveBase := cfg.Get(envExaBaseURL), cfg.Get(envBraveBaseURL)
			if err := httpx.ValidateKeyedBaseURL(envExaBaseURL, exaBase); err != nil {
				return &ConfigError{Msg: err.Error()}
			}
			if err := httpx.ValidateKeyedBaseURL(envBraveBaseURL, braveBase); err != nil {
				return &ConfigError{Msg: err.Error()}
			}

			orch, err := NewOrchestrator(Options{
				ExaKey:       cfg.Get(envExaKey),
				BraveKey:     cfg.Get(envBraveKey),
				Provider:     provider,
				Client:       httpx.New(),
				ExaBaseURL:   exaBase,
				BraveBaseURL: braveBase,
				Notice:       log.NoticeForCommand(cmd, "web_search", "notice"),
			})
			if err != nil {
				return err
			}

			// One deadline spans the primary request and any fallback.
			ctx, cancel := context.WithTimeout(cmd.Context(), effTimeout)
			defer cancel()

			resp, err := orch.Search(ctx, Query{Terms: terms, Count: count, Category: spec.category})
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

// commandName returns the first token of a cobra Use string (e.g. "web_search").
func commandName(use string) string {
	if fields := strings.Fields(use); len(fields) > 0 {
		return fields[0]
	}
	return use
}
