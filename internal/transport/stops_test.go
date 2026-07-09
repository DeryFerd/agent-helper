package transport

import "testing"

// sampleStopsData mirrors stops.txt: a UTF-8 BOM, a header row, then semicolon-
// separated records whose Lat/Lng are degrees × 100000. The blank line must be
// skipped by the parser.
func sampleStopsData() []byte {
	const body = "ID;SiriID;Lat;Lng;Stops;Name;Info;Street;Area;City;Pikas2026.2.5;1700000000\r\n" +
		"1;7001;5943789;2475400;1,2;Viru;info;Narva mnt;Kesklinn;Tallinn;;\r\n" +
		"2;;5943800;2475500;;Hobujaama;;Ahtri;Kesklinn;Tallinn;;\r\n" +
		"\r\n" +
		"3;7003;5942000;2470000;;Balti jaam;;Toompuiestee;Kesklinn;Tallinn;;\r\n"
	return append([]byte{0xEF, 0xBB, 0xBF}, body...)
}

func TestParseStops(t *testing.T) {
	stops := parseStops(sampleStopsData())
	if len(stops) != 3 {
		t.Fatalf("parseStops: got %d stops, want 3", len(stops))
	}

	first := stops[0]
	if first.ID != "1" || first.SiriID != "7001" || first.Name != "Viru" {
		t.Errorf("first stop = %+v, want ID=1 SiriID=7001 Name=Viru", first)
	}
	if first.Street != "Narva mnt" || first.Area != "Kesklinn" || first.City != "Tallinn" {
		t.Errorf("first stop address fields = %+v", first)
	}
	if len(first.Related) != 2 || first.Related[0] != "1" || first.Related[1] != "2" {
		t.Errorf("related IDs = %v, want [1 2]", first.Related)
	}

	// Lat/Lng are scaled integers: 5943789 → 59.43789.
	if got, want := first.Lat, 59.43789; got != want {
		t.Errorf("lat = %v, want %v", got, want)
	}
	if got, want := first.Lng, 24.754; got != want {
		t.Errorf("lng = %v, want %v", got, want)
	}

	// A missing SiriID must parse as empty, not drop the row.
	if stops[1].SiriID != "" || stops[1].Name != "Hobujaama" {
		t.Errorf("second stop = %+v, want empty SiriID and Name=Hobujaama", stops[1])
	}
}

func TestMatchStops(t *testing.T) {
	stops := parseStops(sampleStopsData())

	if got := matchStops(stops, "viru"); len(got) != 1 || got[0].Name != "Viru" {
		t.Errorf("matchStops(viru) = %+v, want single Viru", got)
	}
	// Substring, case-insensitive. "JAAM" matches both "Hobujaama" and "Balti jaam".
	if got := matchStops(stops, "JAAM"); len(got) != 2 {
		t.Errorf("matchStops(JAAM) = %+v, want 2 matches", got)
	}
	// Empty query must match nothing (never every stop).
	if got := matchStops(stops, "   "); got != nil {
		t.Errorf("matchStops(blank) = %+v, want nil", got)
	}
	if got := matchStops(stops, "nowhere"); got != nil {
		t.Errorf("matchStops(nowhere) = %+v, want nil", got)
	}
}

func TestCoord(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{"5943789", 59.43789},
		{"2475400", 24.754},
		{"", 0},
		{"notanum", 0},
	}
	for _, c := range cases {
		if got := coord(c.in); got != c.want {
			t.Errorf("coord(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}
