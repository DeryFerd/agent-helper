package weather

import (
	"net/url"
	"testing"

	"github.com/bepitulaz/agent-helper/internal/clierr"
)

func TestParseUnits(t *testing.T) {
	valid := map[string]Units{
		"":         Metric,
		"metric":   Metric,
		"METRIC":   Metric,
		" metric ": Metric,
		"imperial": Imperial,
		"Imperial": Imperial,
	}
	for in, want := range valid {
		got, err := parseUnits(in)
		if err != nil {
			t.Errorf("parseUnits(%q) unexpected error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("parseUnits(%q) = %q, want %q", in, got, want)
		}
	}

	if _, err := parseUnits("kelvin"); err == nil {
		t.Fatal("parseUnits(kelvin): expected error, got nil")
	} else if _, ok := err.(*clierr.UsageError); !ok {
		t.Errorf("parseUnits(kelvin) error = %T, want *clierr.UsageError", err)
	}
}

func TestUnitsApply(t *testing.T) {
	// Metric is Open-Meteo's default, so it must add no parameters.
	p := url.Values{}
	Metric.apply(p)
	if len(p) != 0 {
		t.Errorf("Metric.apply set %v, want no params", p)
	}

	// Imperial must request Fahrenheit / mph / inch.
	p = url.Values{}
	Imperial.apply(p)
	want := map[string]string{
		"temperature_unit":   "fahrenheit",
		"wind_speed_unit":    "mph",
		"precipitation_unit": "inch",
	}
	for k, v := range want {
		if got := p.Get(k); got != v {
			t.Errorf("Imperial.apply %s = %q, want %q", k, got, v)
		}
	}
}
