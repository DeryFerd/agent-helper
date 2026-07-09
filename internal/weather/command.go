package weather

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bepitulaz/agent-helper/internal/clierr"
	"github.com/bepitulaz/agent-helper/internal/config"
	"github.com/bepitulaz/agent-helper/internal/httpx"
)

// maxForecastDays bounds --days to what Open-Meteo's forecast endpoint supports.
const maxForecastDays = 16

// clampDays constrains a requested forecast horizon to the supported 1..16 range.
func clampDays(days int) int {
	if days < 1 {
		return 1
	}
	if days > maxForecastDays {
		return maxForecastDays
	}
	return days
}

// NewCommand returns the `weather` module command: a parent that groups the
// current and forecast subcommands.
func NewCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "weather",
		Aliases:       []string{"wx"},
		Short:         "Look up current conditions and daily forecasts (Open-Meteo, no key)",
		Long:          moduleLong,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	cmd.AddCommand(newCurrentCommand(), newForecastCommand())
	return cmd
}

// newCurrentCommand builds `weather current <location> | --lat --lon`.
func newCurrentCommand() *cobra.Command {
	var (
		lat, lon  float64
		unitsFlag string
		asJSON    bool
		timeout   time.Duration
	)
	cmd := &cobra.Command{
		Use:           "current [location]",
		Aliases:       []string{"now"},
		Short:         "Show current conditions for a place or coordinates",
		Long:          currentLong,
		Example:       currentExample,
		Args:          cobra.ArbitraryArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			name, hasCoords, err := locationArgs(cmd, args)
			if err != nil {
				return err
			}
			units, err := parseUnits(unitsFlag)
			if err != nil {
				return err
			}
			client, ctx, cancel := buildClient(cmd, timeout)
			defer cancel()

			loc, found, err := resolveLocation(ctx, client, name, lat, lon, hasCoords)
			if err != nil {
				return err
			}
			if !found {
				return RenderNotFound(cmd.OutOrStdout(), name, asJSON)
			}
			noticeResolved(cmd, name, loc, hasCoords)

			view, err := client.Current(ctx, loc, units)
			if err != nil {
				return err
			}
			return RenderCurrent(cmd.OutOrStdout(), view, asJSON)
		},
	}
	addLocationFlags(cmd, &lat, &lon, &unitsFlag, &asJSON, &timeout)
	return cmd
}

// newForecastCommand builds `weather forecast <location> [--days N]`.
func newForecastCommand() *cobra.Command {
	var (
		lat, lon  float64
		unitsFlag string
		days      int
		asJSON    bool
		timeout   time.Duration
	)
	cmd := &cobra.Command{
		Use:           "forecast [location]",
		Aliases:       []string{"daily"},
		Short:         "Show a multi-day daily forecast for a place or coordinates",
		Long:          forecastLong,
		Example:       forecastExample,
		Args:          cobra.ArbitraryArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			name, hasCoords, err := locationArgs(cmd, args)
			if err != nil {
				return err
			}
			units, err := parseUnits(unitsFlag)
			if err != nil {
				return err
			}
			if clamped := clampDays(days); clamped != days {
				fmt.Fprintf(cmd.ErrOrStderr(),
					"note: --days %d out of range; using %d (valid 1–%d)\n", days, clamped, maxForecastDays)
				days = clamped
			}
			client, ctx, cancel := buildClient(cmd, timeout)
			defer cancel()

			loc, found, err := resolveLocation(ctx, client, name, lat, lon, hasCoords)
			if err != nil {
				return err
			}
			if !found {
				return RenderNotFound(cmd.OutOrStdout(), name, asJSON)
			}
			noticeResolved(cmd, name, loc, hasCoords)

			view, err := client.Forecast(ctx, loc, days, units)
			if err != nil {
				return err
			}
			return RenderForecast(cmd.OutOrStdout(), view, asJSON)
		},
	}
	addLocationFlags(cmd, &lat, &lon, &unitsFlag, &asJSON, &timeout)
	cmd.Flags().IntVar(&days, "days", 7, "number of forecast days (1–16)")
	return cmd
}

// addLocationFlags registers the flags shared by every subcommand.
func addLocationFlags(cmd *cobra.Command, lat, lon *float64, units *string, asJSON *bool, timeout *time.Duration) {
	cmd.Flags().Float64Var(lat, "lat", 0, "latitude; with --lon, skips geocoding")
	cmd.Flags().Float64Var(lon, "lon", 0, "longitude; with --lat, skips geocoding")
	cmd.Flags().StringVar(units, "units", "metric", "unit system: metric or imperial")
	cmd.Flags().BoolVar(asJSON, "json", false, "emit JSON instead of text")
	cmd.Flags().DurationVar(timeout, "timeout", 0, "request timeout, e.g. 15s (0 = default)")
}

// locationArgs validates and returns the location input: a positional place name
// (all args joined) or the --lat/--lon pair. Exactly one form must be usable.
func locationArgs(cmd *cobra.Command, args []string) (name string, hasCoords bool, err error) {
	name = strings.TrimSpace(strings.Join(args, " "))
	latSet := cmd.Flags().Changed("lat")
	lonSet := cmd.Flags().Changed("lon")
	if latSet != lonSet {
		return "", false, &clierr.UsageError{Msg: "provide both --lat and --lon, or neither"}
	}
	hasCoords = latSet && lonSet
	if hasCoords {
		if name != "" {
			return "", false, &clierr.UsageError{Msg: "give a location name or --lat/--lon, not both"}
		}
		lat, _ := cmd.Flags().GetFloat64("lat")
		lon, _ := cmd.Flags().GetFloat64("lon")
		if lat < -90 || lat > 90 {
			return "", false, &clierr.UsageError{Msg: fmt.Sprintf("--lat %g out of range (-90..90)", lat)}
		}
		if lon < -180 || lon > 180 {
			return "", false, &clierr.UsageError{Msg: fmt.Sprintf("--lon %g out of range (-180..180)", lon)}
		}
		return name, true, nil
	}
	if name == "" {
		return "", false, &clierr.UsageError{Msg: "give a location name (e.g. \"Tallinn\") or --lat and --lon"}
	}
	return name, false, nil
}

// resolveLocation turns the validated input into a concrete Location: either the
// given coordinates, or the first geocoding match. found is false when a name did
// not match any place (a valid, non-error "no result").
func resolveLocation(ctx context.Context, client *Client, name string, lat, lon float64, hasCoords bool) (Location, bool, error) {
	if hasCoords {
		return Location{Name: name, Lat: lat, Lon: lon}, true, nil
	}
	loc, err := client.Geocode(ctx, name)
	if err != nil {
		return Location{}, false, err
	}
	if loc == nil {
		return Location{}, false, nil
	}
	return *loc, true, nil
}

// noticeResolved echoes the geocoded location to stderr so an agent can catch a
// mis-resolved name while stdout (results / --json) stays clean. Skipped when the
// caller passed explicit coordinates.
func noticeResolved(cmd *cobra.Command, name string, loc Location, hasCoords bool) {
	if hasCoords {
		return
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "note: resolved %q → %s (%.4f, %.4f)\n",
		name, locationLabel(loc), loc.Lat, loc.Lon)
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
		ForecastURL: cfg.Get(envForecastBaseURL),
		GeocodeURL:  cfg.Get(envGeocodeBaseURL),
		Client:      httpx.New(),
	})
	ctx, cancel := context.WithTimeout(cmd.Context(), effTimeout)
	return client, ctx, cancel
}

const moduleLong = `Look up weather from Open-Meteo (open-meteo.com) — no API key needed.

SUBCOMMANDS
  current   show current conditions for a place or coordinates
  forecast  show a multi-day daily forecast

A location is a place name (resolved via Open-Meteo's free geocoding endpoint) or
an explicit --lat/--lon pair, which skips geocoding. Data is metric by default;
pass --units imperial for °F, mph, and inches.

OUTPUT
  Results go to stdout; notices (such as the resolved location) and errors go to
  stderr. Add --json to any subcommand for structured output.

EXIT CODES
  0   success (including "no location found")
  1   runtime failure (network, timeout, bad response)
  2   usage error (missing or invalid flag/location)
  130 canceled (SIGINT)`

const currentLong = `Show current conditions for a location.

Give a place name as positional arguments (e.g. "current Tallinn" or
"current New York") to geocode it, or pass --lat and --lon to use coordinates
directly. Output includes condition, temperature and apparent temperature,
humidity, precipitation, and wind. Use --units imperial for °F/mph/inch.

A name that matches no place is reported as "No location found" and is still a
success (exit 0), not an error.`

const currentExample = `  agent-helper weather current "Tallinn"
  agent-helper weather current New York --units imperial
  agent-helper weather current --lat 59.44 --lon 24.75 --json`

const forecastLong = `Show a multi-day daily forecast for a location.

Same location input as "current": a place name to geocode, or --lat/--lon. Each day
lists the weather condition, min/max temperature, total precipitation, and maximum
wind speed. --days sets the horizon (1–16, default 7); --units imperial switches to
°F/mph/inch.`

const forecastExample = `  agent-helper weather forecast "Berlin" --days 5
  agent-helper weather forecast --lat 52.52 --lon 13.41 --days 3 --json`
