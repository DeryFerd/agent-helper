package transport

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCappedReader(t *testing.T) {
	// Past the cap: an error, not a silent EOF.
	r := &cappedReader{r: strings.NewReader(strings.Repeat("x", 100)), remaining: 10, name: "member"}
	if _, err := io.ReadAll(r); err == nil || !strings.Contains(err.Error(), "size cap") {
		t.Fatalf("oversize member: err = %v, want size-cap error", err)
	}

	// Exactly at the cap: complete data, clean EOF.
	r = &cappedReader{r: strings.NewReader("12345"), remaining: 5, name: "member"}
	data, err := io.ReadAll(r)
	if err != nil || string(data) != "12345" {
		t.Fatalf("at-cap member: data=%q err=%v", data, err)
	}
}

func TestGraphCacheRoundTrip(t *testing.T) {
	gd := parseSampleGTFS(t)
	path := filepath.Join(t.TempDir(), graphCacheName)
	key := graphKey{Version: graphCacheVersion, ZipSize: 42, ZipModTime: 99, ServiceDay: "20260709"}

	if err := saveGraphCache(path, key, gd); err != nil {
		t.Fatalf("saveGraphCache: %v", err)
	}

	got := loadGraphCache(path, key)
	if got == nil {
		t.Fatal("loadGraphCache missed with a matching key")
	}

	// Any key component mismatch must miss.
	for _, stale := range []graphKey{
		{Version: graphCacheVersion + 1, ZipSize: 42, ZipModTime: 99, ServiceDay: "20260709"},
		{Version: graphCacheVersion, ZipSize: 43, ZipModTime: 99, ServiceDay: "20260709"},
		{Version: graphCacheVersion, ZipSize: 42, ZipModTime: 98, ServiceDay: "20260709"},
		{Version: graphCacheVersion, ZipSize: 42, ZipModTime: 99, ServiceDay: "20260710"},
	} {
		if loadGraphCache(path, stale) != nil {
			t.Errorf("loadGraphCache hit with stale key %+v", stale)
		}
	}

	// The restored graph must plan identically to the parsed one.
	origin := got.stationsFor([]Stop{{ID: "A1", Name: "Haabersti"}})
	dest := got.stationsFor([]Stop{{ID: "C1", Name: "Sikupilli"}})
	legs := got.toLegs(got.plan(origin, dest, 2), nil)
	if len(legs) != 2 || legs[0].RouteNum != "42" || legs[1].RouteNum != "4" {
		t.Fatalf("restored graph plans %+v, want bus 42 then tram 4", legs)
	}
}

func TestGraphCacheCorruptFileMisses(t *testing.T) {
	path := filepath.Join(t.TempDir(), graphCacheName)
	if err := os.WriteFile(path, []byte("not a gob"), 0o600); err != nil {
		t.Fatal(err)
	}
	key := graphKey{Version: graphCacheVersion, ZipSize: 1, ZipModTime: 1, ServiceDay: "20260709"}
	if loadGraphCache(path, key) != nil {
		t.Error("corrupt cache file should miss, not crash or hit")
	}
}

// TestPlanRouteWritesGraphCache checks the wiring: a route plan persists the
// derived graph, and a second (fresh) client plans identically from it.
func TestPlanRouteWritesGraphCache(t *testing.T) {
	fixedNow(t)
	cacheHome := t.TempDir()
	
	// On Windows, os.UserCacheDir() uses %LocalAppData%, not XDG_CACHE_HOME.
	// On Unix, it uses XDG_CACHE_HOME or ~/.cache. Set both to ensure the
	// test cache dir is used across platforms.
	t.Setenv("XDG_CACHE_HOME", cacheHome)
	t.Setenv("LocalAppData", cacheHome)

	zipBytes := makeGTFSZip(t, gtfsFiles)
	mux := http.NewServeMux()
	mux.HandleFunc("/data/stops.txt", func(w http.ResponseWriter, _ *http.Request) {
		w.Write(sampleTLTStops())
	})
	mux.HandleFunc("/gtfs.zip", func(w http.ResponseWriter, _ *http.Request) {
		w.Write(zipBytes)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	first := NewClient(Options{BaseURL: srv.URL, GTFSURL: srv.URL + "/gtfs.zip"})
	if _, err := first.PlanRoute(ctx, "Haabersti", "Sikupilli", 2); err != nil {
		t.Fatalf("first PlanRoute: %v", err)
	}

	// Verify graph cache was written. Use os.UserCacheDir() to get the
	// actual cache location (which respects LocalAppData on Windows).
	actualCacheBase, err := os.UserCacheDir()
	if err != nil {
		t.Fatalf("os.UserCacheDir(): %v", err)
	}
	graphPath := filepath.Join(actualCacheBase, gtfsCacheDir, graphCacheName)
	if fi, err := os.Stat(graphPath); err != nil || fi.Size() == 0 {
		t.Fatalf("graph cache not written at %s: %v", graphPath, err)
	}

	second := NewClient(Options{BaseURL: srv.URL, GTFSURL: srv.URL + "/gtfs.zip"})
	plan, err := second.PlanRoute(ctx, "Haabersti", "Sikupilli", 2)
	if err != nil {
		t.Fatalf("second PlanRoute: %v", err)
	}
	if len(plan.Legs) != 2 || plan.Legs[0].RouteNum != "42" || plan.Legs[1].RouteNum != "4" {
		t.Fatalf("cached-graph plan = %+v, want bus 42 then tram 4", plan.Legs)
	}
}
