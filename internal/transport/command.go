package transport

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bepitulaz/agent-helper/internal/clierr"
	"github.com/bepitulaz/agent-helper/internal/config"
	"github.com/bepitulaz/agent-helper/internal/httpx"
	"github.com/bepitulaz/agent-helper/internal/log"
)

// NewCommand returns the `tallinn_transport` module command: a parent that groups
// the route, stop_departures, and line_info subcommands.
func NewCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "tallinn_transport",
		Aliases:       []string{"tallinn-transport", "transport"},
		Short:         "Plan routes, list departures, and describe Tallinn public-transport lines",
		Long:          moduleLong,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	cmd.AddCommand(newRouteCommand(), newDeparturesCommand(), newLineInfoCommand())
	return cmd
}

// maxTransfersCap bounds --max-transfers so the planner can't be asked for an
// unreasonable search depth.
const maxTransfersCap = 5

// newRouteCommand builds `tallinn_transport route --from … --to …`.
func newRouteCommand() *cobra.Command {
	var (
		from         string
		to           string
		maxTransfers int
		asJSON       bool
		timeout      time.Duration
	)
	cmd := &cobra.Command{
		Use:           "route",
		Aliases:       []string{"plan"},
		Short:         "Plan an A→B journey, with transfers (GTFS)",
		Long:          routeLong,
		Example:       routeExample,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			from, to = strings.TrimSpace(from), strings.TrimSpace(to)
			if from == "" || to == "" {
				return &clierr.UsageError{Msg: "route requires --from and --to stop names"}
			}
			if maxTransfers < 0 {
				maxTransfers = 0
			}
			if maxTransfers > maxTransfersCap {
				maxTransfers = maxTransfersCap
			}
			client, ctx, cancel := buildClient(cmd, timeout)
			defer cancel()

			plan, err := client.PlanRoute(ctx, from, to, maxTransfers)
			if err != nil {
				return err
			}
			return RenderRoutePlan(cmd.OutOrStdout(), plan, asJSON)
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "origin stop name (case-insensitive substring)")
	cmd.Flags().StringVar(&to, "to", "", "destination stop name (case-insensitive substring)")
	cmd.Flags().IntVar(&maxTransfers, "max-transfers", 2, "maximum transfers to consider (0 = direct only, max 5)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit JSON instead of text")
	cmd.Flags().DurationVar(&timeout, "timeout", 60*time.Second, "request timeout, e.g. 90s (first run downloads the GTFS feed)")
	return cmd
}

// newDeparturesCommand builds `tallinn_transport stop_departures --stop …`.
func newDeparturesCommand() *cobra.Command {
	var (
		stop     string
		timeFlag string
		next     int
		asJSON   bool
		timeout  time.Duration
	)
	cmd := &cobra.Command{
		Use:           "stop_departures",
		Aliases:       []string{"stop-departures", "departures"},
		Short:         "Show upcoming departures from a stop (live SIRI feed)",
		Long:          departuresLong,
		Example:       departuresExample,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			stop = strings.TrimSpace(stop)
			if stop == "" {
				return &clierr.UsageError{Msg: "stop_departures requires --stop <name>"}
			}
			if timeFlag = strings.TrimSpace(timeFlag); timeFlag != "" {
				if _, ok := parseClock(timeFlag); !ok {
					return &clierr.UsageError{Msg: fmt.Sprintf("invalid --time %q (want HH:MM)", timeFlag)}
				}
			}
			if next < 0 {
				next = 0
			}
			client, ctx, cancel := buildClient(cmd, timeout)
			defer cancel()

			view, err := client.StopDepartures(ctx, stop, timeFlag, next)
			if err != nil {
				return err
			}
			return RenderDepartures(cmd.OutOrStdout(), view, asJSON)
		},
	}
	cmd.Flags().StringVar(&stop, "stop", "", "stop name to show departures for")
	cmd.Flags().StringVar(&timeFlag, "time", "", "reference time HH:MM (default: feed's current time)")
	cmd.Flags().IntVar(&next, "next", 10, "show at most N upcoming departures (0 = all)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit JSON instead of text")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "request timeout, e.g. 15s (0 = default)")
	return cmd
}

// newLineInfoCommand builds `tallinn_transport line_info --line … [--transport …]`.
func newLineInfoCommand() *cobra.Command {
	var (
		line      string
		transport string
		asJSON    bool
		timeout   time.Duration
	)
	cmd := &cobra.Command{
		Use:           "line_info",
		Aliases:       []string{"line-info", "line"},
		Short:         "Describe a line: directions, operating days, and stops in order",
		Long:          lineInfoLong,
		Example:       lineInfoExample,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			line = strings.TrimSpace(line)
			if line == "" {
				return &clierr.UsageError{Msg: "line_info requires --line <number>"}
			}
			transport = strings.TrimSpace(transport)
			if transport != "" && !routeTransports[strings.ToLower(transport)] {
				return &clierr.UsageError{Msg: fmt.Sprintf(
					"invalid --transport %q (want bus, trol, tram, regionalbus, commercialbus, or nightbus)", transport)}
			}
			client, ctx, cancel := buildClient(cmd, timeout)
			defer cancel()

			info, err := client.LineInfo(ctx, line, transport)
			if err != nil {
				return err
			}
			return RenderLineInfo(cmd.OutOrStdout(), info, asJSON)
		},
	}
	cmd.Flags().StringVar(&line, "line", "", "line/route number, e.g. 3")
	cmd.Flags().StringVar(&transport, "transport", "", "filter by transport type (bus, trol, tram, …); default all")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit JSON instead of text")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "request timeout, e.g. 15s (0 = default)")
	return cmd
}

// buildClient constructs a Client from config and derives a context bounded by the
// effective timeout (--timeout flag, else the CLI default). Callers must cancel.
func buildClient(cmd *cobra.Command, timeout time.Duration) (*Client, context.Context, context.CancelFunc) {
	cfg := config.Load()
	effTimeout := cfg.Timeout
	if timeout > 0 {
		effTimeout = timeout
	}
	client := NewClient(Options{
		BaseURL: cfg.Get(envBaseURL),
		Client:  httpx.New(),
		Notice:  log.NoticeForCommand(cmd, "tallinn_transport", "note"),
	})
	ctx, cancel := context.WithTimeout(cmd.Context(), effTimeout)
	return client, ctx, cancel
}

const moduleLong = `Query Tallinn's open public-transport data (transport.tallinn.ee) — no API key needed.

SUBCOMMANDS
  route            plan an A→B journey, with transfers (GTFS)
  stop_departures  show upcoming departures from a stop (live SIRI feed)
  line_info        describe a line: directions, operating days, and stops in order

The static stops and routes databases are fetched once and cached for the process;
live departures are fetched fresh on every call. Route planning additionally uses
the Estonia unified GTFS feed, cached on disk for a day. Override the base URL with
TALLINN_TRANSPORT_BASE_URL.

OUTPUT
  Results go to stdout; notices and errors go to stderr. Add --json to any
  subcommand for structured output.

EXIT CODES
  0   success (including no matches)
  1   runtime failure (network, timeout)
  2   usage error (missing or invalid flag)
  130 canceled (SIGINT)`

const routeLong = `Plan a journey from a --from stop to a --to stop, including transfers.

Planning uses the Estonia unified GTFS feed, which carries every TLT line and trip,
so it can chain rides across transfers. Use --max-transfers to bound the search
(0 = direct only, default 2, max 5). The result is a single journey: one leg for a
direct trip, plus one leg per transfer. Stop names are matched case-insensitively as
substrings.

The GTFS feed (~48MB) is downloaded on first use and cached on disk for a day, so
the first route call is slower — raise --timeout if it is not enough. If the feed
can't be fetched, planning falls back to the direct-only routes.txt data; the JSON
"source" field reports "gtfs" or "legacy".`

const routeExample = `  agent-helper tallinn_transport route --from "Haabersti" --to "Sikupilli"
  agent-helper tallinn_transport route --from Balti --to Kadriorg --max-transfers 1 --json`

const departuresLong = `Show the next departures from a stop using the live SIRI feed.

The stop is matched by name (case-insensitive substring). Its SiriID is used to
query real-time departures; if the matched stop has no SiriID, the nearest stop
that does is used instead (noted on stderr). Departure times are shown as HH:MM
plus a relative "in N min", filtered to departures at or after the reference time
(the feed's current time, or --time HH:MM).`

const departuresExample = `  agent-helper tallinn_transport stop_departures --stop "Viru"
  agent-helper tallinn_transport stop_departures --stop Hobujaama --next 5 --time 08:30 --json`

const lineInfoLong = `Describe a line: each direction's headsign, operating weekdays, and stops in order.

Matches every route whose number equals --line. --transport (bus, trol, tram,
regionalbus, commercialbus, nightbus) narrows the match; omit it to list every
transport type that runs the number. Weekday-only variants of the same direction
are merged so a direction lists its full set of operating days once.`

const lineInfoExample = `  agent-helper tallinn_transport line_info --line 3 --transport tram
  agent-helper tallinn_transport line_info --line 8 --json`
