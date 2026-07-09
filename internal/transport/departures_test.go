package transport

import "testing"

func TestSecondsToClock(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{0, "00:00"},
		{3661, "01:01"},
		{8*3600 + 30*60, "08:30"},
		{25*3600 + 10*60, "01:10"}, // past-midnight service wraps onto a 24h clock
		{-5, "00:00"},
	}
	for _, c := range cases {
		if got := secondsToClock(c.in); got != c.want {
			t.Errorf("secondsToClock(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRelativeTime(t *testing.T) {
	const now = 30000
	cases := []struct {
		expected int
		want     string
	}{
		{now, "due"},
		{now + 20, "due"},
		{now + 45, "<1 min"},
		{now + 180, "3 min"},
		{now + 200, "3 min"},
	}
	for _, c := range cases {
		if got := relativeTime(c.expected, now); got != c.want {
			t.Errorf("relativeTime(%d, %d) = %q, want %q", c.expected, now, got, c.want)
		}
	}
}

func TestParseClock(t *testing.T) {
	valid := []struct {
		in   string
		want int
	}{
		{"08:30", 8*3600 + 30*60},
		{"00:00", 0},
		{"25:10", 25*3600 + 10*60}, // post-midnight hours allowed
		{" 7:05", 7*3600 + 5*60},   // surrounding space tolerated
	}
	for _, c := range valid {
		if got, ok := parseClock(c.in); !ok || got != c.want {
			t.Errorf("parseClock(%q) = %d, %v; want %d, true", c.in, got, ok, c.want)
		}
	}

	for _, bad := range []string{"", "0830", "8:99", "48:00", "aa:bb", "-1:00"} {
		if _, ok := parseClock(bad); ok {
			t.Errorf("parseClock(%q) = valid; want invalid", bad)
		}
	}
}

func TestParseDepartures(t *testing.T) {
	// First line is the header; the "junk" row is too short and its transport is
	// unknown, so it must be skipped.
	feed := []byte("stop,7001,30600\r\n" +
		"bus,3,30720,30700,Mustamäe,123,50,20\r\n" +
		"tram,4,30900,30880,Kadriorg,0,60,10\r\n" +
		"junk,line,without,enough\r\n" +
		"trol,1,31000,,Kadaka,7,,\r\n")

	d := parseDepartures(feed)
	if d.SiriID != "7001" || d.ServerTime != 30600 {
		t.Fatalf("header parsed as SiriID=%q ServerTime=%d, want 7001/30600", d.SiriID, d.ServerTime)
	}
	if len(d.Departures) != 3 {
		t.Fatalf("got %d departures, want 3: %+v", len(d.Departures), d.Departures)
	}

	first := d.Departures[0]
	if first.Transport != "bus" || first.RouteNum != "3" || first.Expected != 30720 || first.Destination != "Mustamäe" {
		t.Errorf("first departure = %+v", first)
	}
	if !first.LowFloor {
		t.Errorf("bus with low-floor id 123 should be LowFloor")
	}
	if d.Departures[1].LowFloor {
		t.Errorf("tram with low-floor id 0 should not be LowFloor")
	}
}
