// Package cli wires the root command, registers modules, and maps errors to
// stable exit codes for calling agents.
package cli

import (
	"github.com/spf13/cobra"

	"github.com/bepitulaz/agent-helper/internal/agentrun"
	"github.com/bepitulaz/agent-helper/internal/search"
	"github.com/bepitulaz/agent-helper/internal/transport"
	"github.com/bepitulaz/agent-helper/internal/weather"
)

// NewRootCommand builds the root command and registers every module. Adding a
// future module is one AddCommand line here plus its package.
func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "agent-helper",
		Short: "Helper CLI that AI agents call to accomplish tasks",
		Long: "agent-helper is a modular CLI that AI agents invoke to accomplish tasks.\n" +
			"Each capability is a subcommand (module).\n\n" +
			"Run \"agent-helper <command> --help\" for a command's usage, output format,\n" +
			"and exit codes. Results are printed to stdout; notices and errors to stderr.",
		SilenceErrors: true, // we print to stderr and choose exit codes ourselves
		SilenceUsage:  true,
	}
	// --verbose / -v switches every module's stderr notice sink from
	// one-line human text to one-record-per-line JSON, for agents that
	// want to pipe stderr into `jq` or a log collector.
	var verbose bool
	root.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false,
		"emit structured JSON records to stderr for notices")
	// Turn cobra flag-parsing errors into UsageErrors so they map to the usage
	// exit code uniformly.
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &search.UsageError{Msg: err.Error()}
	})

	// Register modules — one line per module.
	root.AddCommand(search.NewCommand())        // web_search
	root.AddCommand(search.NewPeopleCommand())  // people_search (Exa people vertical)
	root.AddCommand(search.NewCompanyCommand()) // company_search (Exa company vertical)
	root.AddCommand(agentrun.NewCommand())      // exa_agent_run (Exa Agent + Connect)
	root.AddCommand(transport.NewCommand())     // tallinn_transport (Tallinn open transit data)
	root.AddCommand(weather.NewCommand())       // weather (Open-Meteo, no key)

	return root
}
