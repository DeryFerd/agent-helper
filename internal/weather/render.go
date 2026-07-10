package weather

import (
	"fmt"
	"io"
	"strings"

	"github.com/bepitulaz/agent-helper/internal/output"
)

// RenderNotFound reports that a place name did not geocode. It is a success (exit
// 0), not an error: the query was valid, there was just no match.
func RenderNotFound(w io.Writer, query string, asJSON bool) error {
	if asJSON {
		return output.JSON(w, map[string]any{"query": query, "found": false})
	}
	return writeString(w, fmt.Sprintf("No location found for %q.\n", query))
}

// RenderCurrent writes current conditions as text or JSON.
func RenderCurrent(w io.Writer, view *CurrentView, asJSON bool) error {
	if asJSON {
		return output.JSON(w, view)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Current weather — %s\n", locationLabel(view.Location))
	fmt.Fprintf(&b, "Coordinates: %s\n", coordLabel(view.Location))
	fmt.Fprintf(&b, "As of: %s (%s)\n\n", output.Line(view.Time), dayNight(view.IsDay))

	temp := view.Units.Temperature
	fmt.Fprintf(&b, "  Condition:     %s\n", view.Condition)
	fmt.Fprintf(&b, "  Temperature:   %s (feels like %s)\n",
		valueUnit(view.Temperature, temp), valueUnit(view.Apparent, temp))
	fmt.Fprintf(&b, "  Humidity:      %.0f %%\n", view.Humidity)
	fmt.Fprintf(&b, "  Precipitation: %s\n", valueUnit(view.Precipitation, view.Units.Precipitation))
	fmt.Fprintf(&b, "  Wind:          %s from %s (%.0f°)\n",
		valueUnit(view.WindSpeed, view.Units.WindSpeed), compass(view.WindDirection), view.WindDirection)
	return writeString(w, b.String())
}

// RenderForecast writes a daily forecast as text or JSON.
func RenderForecast(w io.Writer, view *ForecastView, asJSON bool) error {
	if asJSON {
		return output.JSON(w, view)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d-day forecast — %s\n", len(view.Days), locationLabel(view.Location))
	fmt.Fprintf(&b, "Coordinates: %s\n\n", coordLabel(view.Location))

	temp := view.Units.Temperature
	for _, d := range view.Days {
		fmt.Fprintf(&b, "  %s  %-22s %-15s precip %s   wind ≤ %s\n",
			output.Line(d.Date), d.Condition, tempRange(d.TempMin, d.TempMax, temp),
			valueUnit(d.Precipitation, view.Units.Precipitation),
			valueUnit(d.WindMax, view.Units.WindSpeed))
	}
	return writeString(w, b.String())
}

// locationLabel joins the non-empty name parts, e.g. "Tallinn, Harju, Estonia".
// With only coordinates (no geocoded name) it falls back to the coordinate pair.
// The parts are geocoder-supplied, so they are sanitized for text output.
func locationLabel(loc Location) string {
	parts := make([]string, 0, 3)
	for _, p := range []string{loc.Name, loc.Admin1, loc.Country} {
		if p = output.Line(p); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return coordLabel(loc)
	}
	return strings.Join(parts, ", ")
}

// coordLabel renders the coordinates plus timezone when known.
func coordLabel(loc Location) string {
	s := fmt.Sprintf("%.4f, %.4f", loc.Lat, loc.Lon)
	if tz := output.Line(loc.Timezone); tz != "" {
		s += " · " + tz
	}
	return s
}

// valueUnit formats a number with its unit label, e.g. "18.2 °C". A missing unit
// prints just the number.
func valueUnit(v float64, unit string) string {
	if unit = output.Line(unit); unit == "" {
		return fmt.Sprintf("%.1f", v)
	}
	return fmt.Sprintf("%.1f %s", v, unit)
}

// tempRange formats a min–max temperature pair with its unit, e.g. "12.6–23.8 °C".
// A missing unit (Open-Meteo always populates it) prints just the numbers.
func tempRange(min, max float64, unit string) string {
	if unit = output.Line(unit); unit == "" {
		return fmt.Sprintf("%.1f–%.1f", min, max)
	}
	return fmt.Sprintf("%.1f–%.1f %s", min, max, unit)
}

func dayNight(isDay bool) string {
	if isDay {
		return "day"
	}
	return "night"
}

// compass converts a wind bearing in degrees to a 16-point compass abbreviation.
func compass(deg float64) string {
	dirs := []string{"N", "NNE", "NE", "ENE", "E", "ESE", "SE", "SSE",
		"S", "SSW", "SW", "WSW", "W", "WNW", "NW", "NNW"}
	i := int((deg+11.25)/22.5) % 16
	if i < 0 {
		i += 16
	}
	return dirs[i]
}

func writeString(w io.Writer, s string) error {
	_, err := io.WriteString(w, s)
	return err
}
