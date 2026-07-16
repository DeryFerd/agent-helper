package transport

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fixedNow pins nowFunc to a Thursday inside the sample calendar's date range, so
// calendar "runs today" checks are deterministic across machines.
func fixedNow(t *testing.T) {
	t.Helper()
	prev := nowFunc
	nowFunc = func() time.Time { return time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { nowFunc = prev })
}

// GTFS members for a minimal TLT network. "some-other_*" rows are non-TLT and must
// be filtered out; trip t9 rides a non-TLT route and must not become a pattern.
var gtfsFiles = map[string]string{
	fRoutes: "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
		"tallinna-lin_bus_42,10312960,42,Haabersti - Other,3\n" +
		"tallinna-lin_tram_4,10312960,4,Kesk - Sikupilli,0\n" +
		"some-other_bus_9,99999999,9,Not TLT,3\n",
	fCalendar: "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"WD,1,1,1,1,1,1,1,20260101,20261231\n",
	fTrips: "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
		"tallinna-lin_bus_42,WD,t1,Kesk,0\n" +
		"tallinna-lin_tram_4,WD,t2,Sikupilli,0\n" +
		"some-other_bus_9,WD,t9,Nope,0\n",
	fStops: "stop_id,stop_code,stop_name,stop_lat,stop_lon,parent_station\n" +
		"100,A1,Haabersti,59.4,24.6,\n" +
		"200,B1,Kesk,59.43,24.74,\n" +
		"300,C1,Sikupilli,59.42,24.80,\n" +
		"400,D1,Other,59.41,24.90,\n" +
		"999,Z9,Elsewhere,59.0,24.0,\n",
	fStopTimes: "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
		"t1,08:00:00,08:00:00,100,1\n" +
		"t1,08:05:00,08:05:00,200,2\n" +
		"t1,08:10:00,08:10:00,400,3\n" +
		"t2,09:00:00,09:00:00,200,1\n" +
		"t2,09:07:00,09:07:00,300,2\n" +
		"t9,10:00:00,10:00:00,999,1\n",
}

// makeGTFSZip builds an in-memory GTFS archive from the given members.
func makeGTFSZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func parseSampleGTFS(t *testing.T) *gtfsData {
	t.Helper()
	fixedNow(t)
	raw := makeGTFSZip(t, gtfsFiles)
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("zip reader: %v", err)
	}
	gd, err := parseGTFS(context.Background(), zr)
	if err != nil {
		t.Fatalf("parseGTFS: %v", err)
	}
	return gd
}

func TestParseGTFSFiltersTLT(t *testing.T) {
	gd := parseSampleGTFS(t)

	if len(gd.routes) != 2 {
		t.Errorf("routes = %d, want 2 (TLT only)", len(gd.routes))
	}
	if _, ok := gd.routes["some-other_bus_9"]; ok {
		t.Error("non-TLT route leaked into routes")
	}
	if r := gd.routes["tallinna-lin_tram_4"]; r == nil || r.transport != "tram" {
		t.Errorf("tram route = %+v, want transport tram", r)
	}
	// t9 rides a non-TLT route, so it must not produce a pattern.
	if len(gd.patterns) != 2 {
		t.Fatalf("patterns = %d, want 2", len(gd.patterns))
	}
}

func TestParseGTFSPlansTransfer(t *testing.T) {
	gd := parseSampleGTFS(t)

	origin := gd.stationsFor([]Stop{{ID: "A1", Name: "Haabersti"}})
	dest := gd.stationsFor([]Stop{{ID: "C1", Name: "Sikupilli"}})
	legs := gd.toLegs(gd.plan(origin, dest, 2), nil)
	if len(legs) != 2 {
		t.Fatalf("plan legs = %d, want 2", len(legs))
	}
	if legs[0].RouteNum != "42" || legs[0].Transport != "bus" {
		t.Errorf("leg 1 = %+v, want bus 42", legs[0])
	}
	if legs[1].RouteNum != "4" || legs[1].Transport != "tram" {
		t.Errorf("leg 2 = %+v, want tram 4", legs[1])
	}
	if legs[0].Alight.Name != "Kesk" || legs[1].Board.Name != "Kesk" {
		t.Errorf("transfer not at Kesk: %q → %q", legs[0].Alight.Name, legs[1].Board.Name)
	}
}

// sampleTLTStops is a transport.tallinn.ee stops.txt whose IDs equal the GTFS
// stop_codes, so the two feeds link. It carries a BOM and header like the real file.
func sampleTLTStops() []byte {
	const body = "ID;SiriID;Lat;Lng;Stops;Name;Info;Street;Area;City\r\n" +
		"A1;;5940000;2460000;;Haabersti;;;;Tallinn\r\n" +
		"B1;;5943000;2474000;;Kesk;;;;Tallinn\r\n" +
		"C1;;5942000;2480000;;Sikupilli;;;;Tallinn\r\n" +
		"D1;;5941000;2490000;;Other;;;;Tallinn\r\n"
	return append([]byte{0xEF, 0xBB, 0xBF}, body...)
}

func TestPlanRouteEndToEnd(t *testing.T) {
	fixedNow(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir()) // isolate the GTFS disk cache

	zipBytes := makeGTFSZip(t, gtfsFiles)
	mux := http.NewServeMux()
	mux.HandleFunc("/data/stops.txt", func(w http.ResponseWriter, _ *http.Request) {
		w.Write(sampleTLTStops())
	})
	mux.HandleFunc("/gtfs.zip", func(w http.ResponseWriter, r *http.Request) {
		if ua := r.Header.Get("User-Agent"); ua != gtfsUserAgent {
			t.Errorf("GTFS request User-Agent = %q, want %q", ua, gtfsUserAgent)
		}
		w.Write(zipBytes)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewClient(Options{BaseURL: srv.URL, GTFSURL: srv.URL + "/gtfs.zip"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	plan, err := client.PlanRoute(ctx, "Haabersti", "Sikupilli", 2)
	if err != nil {
		t.Fatalf("PlanRoute: %v", err)
	}
	if plan.Source != "gtfs" {
		t.Errorf("source = %q, want gtfs", plan.Source)
	}
	if len(plan.Legs) != 2 || plan.Transfers != 1 {
		t.Fatalf("plan = %d legs, %d transfers; want 2 legs, 1 transfer", len(plan.Legs), plan.Transfers)
	}
	if plan.Legs[0].RouteNum != "42" || plan.Legs[1].RouteNum != "4" {
		t.Errorf("legs = %s then %s, want 42 then 4", plan.Legs[0].RouteNum, plan.Legs[1].RouteNum)
	}
}

func TestTransportFor(t *testing.T) {
	cases := []struct {
		id   string
		typ  int
		want string
	}{
		{"tallinna-lin_tram_4", 0, "tram"},
		{"tallinna-lin_trol_1", 800, "trol"},
		{"tallinna-lin_bus_42", 3, "bus"},
		{"unknown", 0, "tram"}, // fall back to route_type
		{"unknown", 800, "trol"},
		{"unknown", 3, "bus"},
	}
	for _, c := range cases {
		if got := transportFor(c.id, c.typ); got != c.want {
			t.Errorf("transportFor(%q, %d) = %q, want %q", c.id, c.typ, got, c.want)
		}
	}
}

func TestIsTLTRoute(t *testing.T) {
	if !isTLTRoute("tallinna-lin_bus_42", "") {
		t.Error("prefix match should be TLT")
	}
	if !isTLTRoute("whatever", tltAgencyID) {
		t.Error("agency match should be TLT")
	}
	if isTLTRoute("some-other_bus_9", "99999999") {
		t.Error("non-TLT route wrongly matched")
	}
}

func TestOpenZipMember_RejectsPathTraversal(t *testing.T) {
	// Create a zip with a malicious path traversal member name
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	
	// Try various path traversal patterns
	traversalNames := []string{
		"../../../etc/passwd",
		"..\\..\\windows\\system32\\config",
		"routes.txt/../../../etc/passwd",
		"./../stops.txt",
	}
	
	for _, name := range traversalNames {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		_, _ = w.Write([]byte("malicious"))
	}
	
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip reader: %v", err)
	}
	
	// Attempt to open each traversal member should fail
	for _, name := range traversalNames {
		rc, err := openZipMember(zr, name)
		if err == nil {
			rc.Close()
			t.Errorf("openZipMember(%q) succeeded, want path traversal error", name)
		}
		if err != nil && !bytes.Contains([]byte(err.Error()), []byte("path traversal")) {
			t.Errorf("openZipMember(%q) error = %v, want path traversal error", name, err)
		}
	}
}

func TestOpenZipMember_AllowsCleanPaths(t *testing.T) {
	// Create a zip with clean member names
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	
	cleanNames := []string{"routes.txt", "stops.txt", "trips.txt"}
	for _, name := range cleanNames {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		_, _ = w.Write([]byte("valid content"))
	}
	
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip reader: %v", err)
	}
	
	// Clean paths should succeed
	for _, name := range cleanNames {
		rc, err := openZipMember(zr, name)
		if err != nil {
			t.Errorf("openZipMember(%q) failed: %v, want success", name, err)
		}
		if rc != nil {
			rc.Close()
		}
	}
}

