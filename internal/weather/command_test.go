package weather

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/bepitulaz/agent-helper/internal/clierr"
)

// cmdWithFlags builds a bare command carrying the shared location flags and parses
// args into it, so locationArgs sees the same Changed() state it would at runtime.
func cmdWithFlags(t *testing.T, args []string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{Use: "current"}
	var (
		lat, lon float64
		units    string
		asJSON   bool
		timeout  time.Duration
	)
	addLocationFlags(cmd, &lat, &lon, &units, &asJSON, &timeout)
	if err := cmd.Flags().Parse(args); err != nil {
		t.Fatalf("parse %v: %v", args, err)
	}
	return cmd
}

func TestLocationArgs(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		wantName  string
		wantCoord bool
		wantErr   bool
	}{
		{"name only", []string{"Tallinn"}, "Tallinn", false, false},
		{"multi-word name", []string{"New", "York"}, "New York", false, false},
		{"coords only", []string{"--lat", "59.44", "--lon", "24.75"}, "", true, false},
		{"name plus coords rejected", []string{"Paris", "--lat", "25.77", "--lon", "-80.19"}, "", false, true},
		{"only lat", []string{"--lat", "10"}, "", false, true},
		{"only lon", []string{"--lon", "10"}, "", false, true},
		{"no input", nil, "", false, true},
		{"lat out of range", []string{"--lat", "200", "--lon", "10"}, "", false, true},
		{"lon out of range", []string{"--lat", "10", "--lon", "200"}, "", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cmd := cmdWithFlags(t, c.args)
			name, hasCoords, err := locationArgs(cmd, cmd.Flags().Args())
			if c.wantErr {
				if err == nil {
					t.Fatalf("expected error, got name=%q hasCoords=%v", name, hasCoords)
				}
				var ue *clierr.UsageError
				if !errors.As(err, &ue) {
					t.Errorf("error = %T, want *clierr.UsageError", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if name != c.wantName || hasCoords != c.wantCoord {
				t.Errorf("got name=%q hasCoords=%v, want name=%q hasCoords=%v",
					name, hasCoords, c.wantName, c.wantCoord)
			}
		})
	}
}

func TestBuildClientUsesEnvOverrides(t *testing.T) {
	// Both hosts are overridable and symmetric: WEATHER_BASE_URL for the forecast
	// host, WEATHER_GEOCODE_URL for the geocoding host.
	t.Setenv("WEATHER_BASE_URL", "https://forecast.example")
	t.Setenv("WEATHER_GEOCODE_URL", "https://geocode.example")

	cmd := &cobra.Command{Use: "current"}
	cmd.SetContext(context.Background())
	client, _, cancel := buildClient(cmd, 0)
	defer cancel()

	if client.forecastURL != "https://forecast.example" {
		t.Errorf("forecastURL = %q, want the WEATHER_BASE_URL override", client.forecastURL)
	}
	if client.geocodeURL != "https://geocode.example" {
		t.Errorf("geocodeURL = %q, want the WEATHER_GEOCODE_URL override", client.geocodeURL)
	}
}

func TestClampDays(t *testing.T) {
	cases := []struct{ in, want int }{
		{-5, 1},
		{0, 1},
		{1, 1},
		{7, 7},
		{16, 16},
		{17, 16},
		{30, 16},
	}
	for _, c := range cases {
		if got := clampDays(c.in); got != c.want {
			t.Errorf("clampDays(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}
