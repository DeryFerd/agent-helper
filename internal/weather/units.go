package weather

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/bepitulaz/agent-helper/internal/clierr"
)

// Units selects the measurement system for a request. Open-Meteo defaults to
// metric (°C, km/h, mm); imperial asks it for °F, mph, and inches natively.
type Units string

const (
	Metric   Units = "metric"
	Imperial Units = "imperial"
)

// parseUnits validates the --units flag. Empty defaults to metric; anything other
// than metric/imperial is a usage error.
func parseUnits(s string) (Units, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "metric":
		return Metric, nil
	case "imperial":
		return Imperial, nil
	default:
		return "", &clierr.UsageError{Msg: fmt.Sprintf("invalid --units %q (want metric or imperial)", s)}
	}
}

// apply sets the Open-Meteo unit query parameters for imperial requests. Metric is
// the API default, so it adds nothing.
func (u Units) apply(params url.Values) {
	if u == Imperial {
		params.Set("temperature_unit", "fahrenheit")
		params.Set("wind_speed_unit", "mph")
		params.Set("precipitation_unit", "inch")
	}
}
