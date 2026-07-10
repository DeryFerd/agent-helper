package agentrun

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bepitulaz/agent-helper/internal/clierr"
	"github.com/bepitulaz/agent-helper/internal/config"
	"github.com/bepitulaz/agent-helper/internal/httpx"
	"github.com/bepitulaz/agent-helper/internal/log"
)

// defaultRunTimeout bounds one exa_agent_run invocation (create + polling). Agent
// runs can take minutes, so the default is far higher than web_search's.
const defaultRunTimeout = 3 * time.Minute

// Environment variables owned by this module.
const (
	envExaKey          = "EXA_API_KEY"        // shared with the search module (both use Exa)
	envExaAgentBaseURL = "EXA_AGENT_BASE_URL" // optional: override the /agent/runs endpoint
)

// defaultSchema is sent when --schema is omitted: a permissive object schema that
// still asks Exa for structured output (mirrors the documented default).
var defaultSchema = json.RawMessage(`{"type":"object"}`)

// validEfforts are the cost/effort presets accepted by --effort.
var validEfforts = map[string]bool{
	"minimal": true, "low": true, "medium": true,
	"high": true, "xhigh": true, "auto": true,
}

// NewCommand returns the `exa_agent_run` module command.
func NewCommand() *cobra.Command {
	var (
		asJSON  bool
		sources []string
		effort  string
		schema  string
		timeout time.Duration
	)

	cmd := &cobra.Command{
		Use:           "exa_agent_run [query...]",
		Aliases:       []string{"exa-agent-run", "agent_run", "agent-run"},
		Short:         "Run an Exa Agent (async /agent/runs) with Connect data sources",
		Long:          agentRunLong,
		Example:       agentRunExample,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.TrimSpace(strings.Join(args, " "))
			if query == "" {
				return &clierr.UsageError{Msg: "missing query; usage: agent-helper exa_agent_run [query...]"}
			}

			outputSchema, err := resolveSchema(schema)
			if err != nil {
				return err
			}
			effort = strings.TrimSpace(strings.ToLower(effort))
			if effort != "" && !validEfforts[effort] {
				return &clierr.UsageError{Msg: fmt.Sprintf("invalid --effort %q (want minimal, low, medium, high, xhigh, or auto)", effort)}
			}

			cfg := config.Load()
			effTimeout := defaultRunTimeout
			if timeout > 0 {
				effTimeout = timeout
			}

			endpoint := cfg.Get(envExaAgentBaseURL)
			if err := httpx.ValidateKeyedBaseURL(envExaAgentBaseURL, endpoint); err != nil {
				return &clierr.ConfigError{Msg: err.Error()}
			}

			client := NewClient(Options{
				APIKey:   cfg.Get(envExaKey),
				Client:   httpx.New(),
				Endpoint: endpoint,
				Notice:   log.NoticeForCommand(cmd, "exa_agent_run", "notice"),
			})

			// One deadline spans the create request and the whole poll loop.
			ctx, cancel := context.WithTimeout(cmd.Context(), effTimeout)
			defer cancel()

			run, err := client.Run(ctx, Request{
				Query:        query,
				OutputSchema: outputSchema,
				DataSources:  cleanSources(sources),
				Effort:       effort,
			})
			if err != nil {
				return err
			}
			return Render(cmd.OutOrStdout(), run, asJSON)
		},
	}

	cmd.Flags().BoolVar(&asJSON, "json", false, "emit the full run object as JSON instead of text")
	cmd.Flags().StringSliceVar(&sources, "source", []string{"fiber"}, "Connect data source(s), repeatable (fiber, similarweb, baselayer, …)")
	cmd.Flags().StringVar(&effort, "effort", "", "cost/effort preset: minimal|low|medium|high|xhigh|auto (default: server's)")
	cmd.Flags().StringVar(&schema, "schema", "", "output JSON Schema: inline JSON or @path/to/file.json (default: {\"type\":\"object\"})")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "overall timeout for create+poll, e.g. 5m (0 = 3m default)")

	return cmd
}

// maxSchemaFileBytes caps the size of a --schema @file payload. A 1 MiB
// JSON Schema is well past any realistic schema (real schemas are < 100 KB);
// anything larger is almost certainly a mistake or an attempt to ship a
// local file's contents to the upstream provider.
const maxSchemaFileBytes = 1 << 20 // 1 MiB

// resolveSchema turns the --schema flag into an outputSchema payload: the default
// object schema when empty, the file contents for "@path", otherwise the value as
// inline JSON. It validates that the result is well-formed JSON and that any
// "@file" payload is within the size cap.
func resolveSchema(flag string) (json.RawMessage, error) {
	flag = strings.TrimSpace(flag)
	if flag == "" {
		return defaultSchema, nil
	}

	raw := []byte(flag)
	if strings.HasPrefix(flag, "@") {
		path := strings.TrimSpace(flag[1:])
		if path == "" {
			return nil, &clierr.UsageError{Msg: "--schema: no file path after '@'"}
		}
		// The CLI is driven by LLM agents; requiring a .json extension keeps a
		// prompt-injected "--schema @~/.aws/credentials"-style flag from
		// shipping an arbitrary local file to the upstream provider.
		if !strings.HasSuffix(strings.ToLower(path), ".json") {
			return nil, &clierr.UsageError{Msg: fmt.Sprintf("--schema: file %q must have a .json extension", path)}
		}
		// Stat first so we reject oversize files without allocating a
		// multi-gigabyte buffer. os.ReadFile below would still respect the
		// limit, but the early check gives a clear error and a tighter bound
		// on peak memory.
		if fi, err := os.Stat(path); err == nil && fi.Size() > maxSchemaFileBytes {
			return nil, &clierr.UsageError{Msg: fmt.Sprintf(
				"--schema: file %q is %d bytes, exceeds limit of %d bytes",
				path, fi.Size(), maxSchemaFileBytes,
			)}
		} else if err != nil && !os.IsNotExist(err) {
			// Stat failed for a reason other than "file doesn't exist" (which
			// os.ReadFile will report more clearly below). Surface it as a
			// usage error rather than silently falling through.
			return nil, &clierr.UsageError{Msg: fmt.Sprintf("--schema: cannot stat file %q: %v", path, err)}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, &clierr.UsageError{Msg: fmt.Sprintf("--schema: cannot read file %q: %v", path, err)}
		}
		// Race-window defense: a file that grew between Stat and ReadFile
		// would slip past the early check. Reject it here too.
		if len(data) > maxSchemaFileBytes {
			return nil, &clierr.UsageError{Msg: fmt.Sprintf(
				"--schema: file %q is %d bytes, exceeds limit of %d bytes",
				path, len(data), maxSchemaFileBytes,
			)}
		}
		raw = data
	}

	if !json.Valid(raw) {
		return nil, &clierr.UsageError{Msg: "--schema is not valid JSON"}
	}
	return json.RawMessage(raw), nil
}

// cleanSources trims blanks so an empty/whitespace --source sends no dataSources.
func cleanSources(sources []string) []string {
	var out []string
	for _, s := range sources {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
