package cli

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/bepitulaz/agent-helper/internal/output"
)

// newVersionCommand returns the `version` subcommand.
//
// Two output modes:
//   - text (default): three labeled lines (version, commit, go version) on
//     stdout. Human-friendly, greppable.
//   - --json: a single object on stdout with {version, commit, date,
//     go_version}. Suitable for `jq .commit` in a script.
//
// The build version/commit/date are package-level variables set via
// `-ldflags` at link time (see internal/cli/version.go). The default
// values ("dev"/"none"/"unknown") are safe in an un-stamped build.
func newVersionCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print build version, commit, and Go runtime version",
		Long: `Print the build version, embedded commit, build date, and Go runtime version.

The version and commit are set at link time via -ldflags:

  go build -ldflags "-X github.com/bepitulaz/agent-helper/internal/cli.Version=1.2.3 \
                     -X github.com/bepitulaz/agent-helper/internal/cli.Commit=$(git rev-parse --short HEAD) \
                     -X github.com/bepitulaz/agent-helper/internal/cli.Date=2026-07-12T10:00:00Z" .

The default values ("dev", "none", "unknown") are what an un-stamped
"go build" produces - so the 'version' subcommand is always safe to call, and a
development build is self-describing.

OUTPUT
  Default (text): three labeled lines on stdout.
  --json: a single object on stdout with {version, commit, date, go_version}.

EXIT CODES
  0   always (this command never fails).`,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if asJSON {
				return output.JSON(cmd.OutOrStdout(), map[string]string{
					"version":    Version,
					"commit":     Commit,
					"date":       Date,
					"go_version": runtime.Version(),
				})
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "version:    %s\n", Version)
			fmt.Fprintf(out, "commit:     %s\n", Commit)
			fmt.Fprintf(out, "date:       %s\n", Date)
			fmt.Fprintf(out, "go version: %s\n", runtime.Version())
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit JSON instead of text")
	return cmd
}
