package weather

import "testing"

func TestConditionText(t *testing.T) {
	cases := []struct {
		code int
		want string
	}{
		{0, "Clear sky"},
		{3, "Overcast"},
		{45, "Fog"},
		{63, "Moderate rain"},
		{75, "Heavy snowfall"},
		{95, "Thunderstorm"},
		{99, "Thunderstorm with heavy hail"},
		{4242, "Unknown"}, // codes outside the table fall back
	}
	for _, c := range cases {
		if got := conditionText(c.code); got != c.want {
			t.Errorf("conditionText(%d) = %q, want %q", c.code, got, c.want)
		}
	}
}
