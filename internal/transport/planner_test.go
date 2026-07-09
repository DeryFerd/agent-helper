package transport

import "testing"

// sampleGraph builds a tiny TLT-like network and derives its station graph via the
// real buildStations, so the planner runs against production-shaped data:
//
//	bus 42:  Haabersti → Kesk → Other
//	tram 4:  Kesk → Sikupilli
//
// Kesk is the transfer hub linking the two lines.
func sampleGraph() *gtfsData {
	gd := &gtfsData{
		routes: map[string]*gtfsRoute{
			"bus42": {id: "bus42", shortName: "42", transport: "bus"},
			"tram4": {id: "tram4", shortName: "4", transport: "tram"},
		},
		stops: map[string]*gtfsStop{
			"100": {id: "100", code: "A1", name: "Haabersti"},
			"200": {id: "200", code: "B1", name: "Kesk"},
			"300": {id: "300", code: "C1", name: "Sikupilli"},
			"400": {id: "400", code: "D1", name: "Other"},
		},
		codeIndex: map[string][]string{"A1": {"100"}, "B1": {"200"}, "C1": {"300"}, "D1": {"400"}},
		patterns: []pattern{
			{routeID: "bus42", shortName: "42", transport: "bus", headsign: "Kesk", stops: []string{"100", "200", "400"}},
			{routeID: "tram4", shortName: "4", transport: "tram", headsign: "Sikupilli", stops: []string{"200", "300"}},
		},
	}
	gd.buildStations()
	return gd
}

func TestPlanDirect(t *testing.T) {
	gd := sampleGraph()
	// Haabersti → Other is a single ride on bus 42, even with 0 transfers allowed.
	legs := gd.plan(map[string]bool{"haabersti": true}, map[string]bool{"other": true}, 0)
	if len(legs) != 1 {
		t.Fatalf("direct plan: got %d legs, want 1", len(legs))
	}
	if got := gd.patterns[legs[0].pattern].shortName; got != "42" {
		t.Errorf("direct leg route = %q, want 42", got)
	}
	if legs[0].board != 0 || legs[0].alight != 2 {
		t.Errorf("direct leg board/alight = %d/%d, want 0/2", legs[0].board, legs[0].alight)
	}
}

func TestPlanWithTransfer(t *testing.T) {
	gd := sampleGraph()
	legs := gd.plan(map[string]bool{"haabersti": true}, map[string]bool{"sikupilli": true}, 2)
	if len(legs) != 2 {
		t.Fatalf("transfer plan: got %d legs, want 2", len(legs))
	}
	if r0, r1 := gd.patterns[legs[0].pattern].shortName, gd.patterns[legs[1].pattern].shortName; r0 != "42" || r1 != "4" {
		t.Fatalf("transfer legs = %s then %s, want 42 then 4", r0, r1)
	}

	out := gd.toLegs(legs, nil)
	if len(out) != 2 {
		t.Fatalf("toLegs: got %d, want 2", len(out))
	}
	if out[0].Board.Name != "Haabersti" || out[0].Alight.Name != "Kesk" || out[0].Hops != 1 {
		t.Errorf("leg 1 = %+v, want board Haabersti alight Kesk hops 1", out[0])
	}
	if out[1].Board.Name != "Kesk" || out[1].Alight.Name != "Sikupilli" || out[1].Hops != 1 {
		t.Errorf("leg 2 = %+v, want board Kesk alight Sikupilli hops 1", out[1])
	}
	// The transfer stop is shared: leg 1 alights where leg 2 boards.
	if out[0].Alight.ID != out[1].Board.ID {
		t.Errorf("transfer mismatch: alight %q vs board %q", out[0].Alight.ID, out[1].Board.ID)
	}
}

func TestPlanMaxTransfersBound(t *testing.T) {
	gd := sampleGraph()
	// With 0 transfers, no single ride connects Haabersti to Sikupilli.
	if legs := gd.plan(map[string]bool{"haabersti": true}, map[string]bool{"sikupilli": true}, 0); legs != nil {
		t.Errorf("plan with max-transfers 0 = %v, want nil", legs)
	}
}

func TestPlanNoPath(t *testing.T) {
	gd := sampleGraph()
	if legs := gd.plan(map[string]bool{"haabersti": true}, map[string]bool{"nowhere": true}, 3); legs != nil {
		t.Errorf("plan to unknown station = %v, want nil", legs)
	}
	if legs := gd.plan(nil, map[string]bool{"sikupilli": true}, 3); legs != nil {
		t.Errorf("plan with no origin = %v, want nil", legs)
	}
}

func TestStationsFor(t *testing.T) {
	gd := sampleGraph()
	// Link by stop_code (TLT ID) → GTFS stop_id → station.
	got := gd.stationsFor([]Stop{{ID: "A1", Name: "Haabersti keskus"}})
	if !got["haabersti"] {
		t.Errorf("stationsFor by code = %v, want haabersti", got)
	}
	// Link by name when the code is unknown.
	got = gd.stationsFor([]Stop{{ID: "unknown", Name: "Sikupilli"}})
	if !got["sikupilli"] {
		t.Errorf("stationsFor by name = %v, want sikupilli", got)
	}
}
