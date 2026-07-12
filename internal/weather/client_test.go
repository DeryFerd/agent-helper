package weather

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Fixtures mirror real Open-Meteo responses (captured from the live API).
const (
	geocodeTallinn = `{"results":[{"id":588409,"name":"Tallinn","latitude":59.43696,` +
		`"longitude":24.75353,"country_code":"EE","timezone":"Europe/Tallinn",` +
		`"country":"Estonia","admin1":"Harju"}]}`

	// A no-match response: Open-Meteo omits the "results" key entirely.
	geocodeEmpty = `{"generationtime_ms":0.42}`

	forecastJSON = `{"timezone":"Europe/Tallinn",
		"current_units":{"temperature_2m":"°C","relative_humidity_2m":"%","apparent_temperature":"°C","precipitation":"mm","wind_speed_10m":"km/h","wind_direction_10m":"°"},
		"current":{"time":"2026-07-09T22:00","temperature_2m":18.2,"relative_humidity_2m":81,"apparent_temperature":18.5,"is_day":1,"precipitation":0.0,"weather_code":0,"wind_speed_10m":8.6,"wind_direction_10m":69},
		"daily_units":{"temperature_2m_max":"°C","temperature_2m_min":"°C","precipitation_sum":"mm","wind_speed_10m_max":"km/h"},
		"daily":{"time":["2026-07-09","2026-07-10","2026-07-11"],"weather_code":[63,3,3],"temperature_2m_max":[19.1,22.5,24.0],"temperature_2m_min":[14.6,14.7,17.9],"precipitation_sum":[10.0,0.0,0.0],"wind_speed_10m_max":[31.7,20.5,25.2]}}`
)

// testServer stands in for Open-Meteo, recording how it was called.
type testServer struct {
	*httptest.Server
	geocodeHits       int
	lastForecastQuery url.Values
}

func newServer(t *testing.T) *testServer {
	t.Helper()
	ts := &testServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/search", func(w http.ResponseWriter, r *http.Request) {
		ts.geocodeHits++
		w.Header().Set("Content-Type", "application/json")
		if strings.EqualFold(r.URL.Query().Get("name"), "Tallinn") {
			io.WriteString(w, geocodeTallinn)
			return
		}
		io.WriteString(w, geocodeEmpty)
	})
	mux.HandleFunc("/v1/forecast", func(w http.ResponseWriter, r *http.Request) {
		ts.lastForecastQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, forecastJSON)
	})
	ts.Server = httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func (ts *testServer) client() *Client {
	return NewClient(Options{ForecastURL: ts.URL, GeocodeURL: ts.URL})
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestGeocode(t *testing.T) {
	ts := newServer(t)
	c := ts.client()

	loc, err := c.Geocode(testCtx(t), "Tallinn")
	if err != nil {
		t.Fatalf("Geocode(Tallinn): %v", err)
	}
	if loc == nil {
		t.Fatal("Geocode(Tallinn) = nil, want a location")
	}
	if loc.Name != "Tallinn" || loc.Country != "Estonia" || loc.Admin1 != "Harju" {
		t.Errorf("location = %+v, want Tallinn/Harju/Estonia", loc)
	}
	if loc.Lat != 59.43696 || loc.Lon != 24.75353 {
		t.Errorf("coords = (%v, %v), want (59.43696, 24.75353)", loc.Lat, loc.Lon)
	}

	// A name that matches nothing is (nil, nil), not an error.
	miss, err := c.Geocode(testCtx(t), "nowhere-zzz")
	if err != nil {
		t.Fatalf("Geocode(miss): unexpected error %v", err)
	}
	if miss != nil {
		t.Errorf("Geocode(miss) = %+v, want nil", miss)
	}
}

func TestCurrent(t *testing.T) {
	ts := newServer(t)
	loc := Location{Name: "Tallinn", Lat: 59.437, Lon: 24.7535}

	view, err := ts.client().Current(testCtx(t), loc, Metric)
	if err != nil {
		t.Fatalf("Current: %v", err)
	}
	if view.Temperature != 18.2 || view.Apparent != 18.5 || view.Humidity != 81 {
		t.Errorf("current values = %+v", view)
	}
	if view.Code != 0 || view.Condition != "Clear sky" {
		t.Errorf("condition = %d/%q, want 0/Clear sky", view.Code, view.Condition)
	}
	if !view.IsDay {
		t.Error("IsDay = false, want true (is_day=1)")
	}
	if view.Units.Temperature != "°C" || view.Units.WindSpeed != "km/h" {
		t.Errorf("units = %+v, want °C / km/h", view.Units)
	}
	// Timezone from the forecast response fills an unset location timezone.
	if view.Location.Timezone != "Europe/Tallinn" {
		t.Errorf("timezone = %q, want Europe/Tallinn", view.Location.Timezone)
	}
}

func TestForecast(t *testing.T) {
	ts := newServer(t)
	loc := Location{Name: "Tallinn", Lat: 59.437, Lon: 24.7535}

	view, err := ts.client().Forecast(testCtx(t), loc, 3, Metric)
	if err != nil {
		t.Fatalf("Forecast: %v", err)
	}
	if len(view.Days) != 3 {
		t.Fatalf("got %d days, want 3", len(view.Days))
	}
	d0 := view.Days[0]
	if d0.Date != "2026-07-09" || d0.TempMin != 14.6 || d0.TempMax != 19.1 {
		t.Errorf("day 0 = %+v", d0)
	}
	if d0.Code != 63 || d0.Condition != "Moderate rain" {
		t.Errorf("day 0 condition = %d/%q, want 63/Moderate rain", d0.Code, d0.Condition)
	}
	if got := ts.lastForecastQuery.Get("forecast_days"); got != "3" {
		t.Errorf("forecast_days = %q, want 3", got)
	}
	// Metric must not send any unit override params.
	if u := ts.lastForecastQuery.Get("temperature_unit"); u != "" {
		t.Errorf("metric request sent temperature_unit=%q, want none", u)
	}
}

func TestForecastImperialParams(t *testing.T) {
	ts := newServer(t)
	loc := Location{Lat: 25.77, Lon: -80.19}

	if _, err := ts.client().Forecast(testCtx(t), loc, 2, Imperial); err != nil {
		t.Fatalf("Forecast: %v", err)
	}
	q := ts.lastForecastQuery
	for k, want := range map[string]string{
		"temperature_unit":   "fahrenheit",
		"wind_speed_unit":    "mph",
		"precipitation_unit": "inch",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("imperial %s = %q, want %q", k, got, want)
		}
	}
}

func TestResolveLocationCoordsSkipsGeocoding(t *testing.T) {
	ts := newServer(t)
	c := ts.client()

	loc, found, err := resolveLocation(testCtx(t), c, "", 59.44, 24.75, true)
	if err != nil {
		t.Fatalf("resolveLocation(coords): %v", err)
	}
	if !found {
		t.Fatal("found = false, want true for explicit coordinates")
	}
	if loc.Lat != 59.44 || loc.Lon != 24.75 {
		t.Errorf("loc = %+v, want lat/lon 59.44/24.75", loc)
	}
	if ts.geocodeHits != 0 {
		t.Errorf("geocode was called %d times; --lat/--lon must skip geocoding", ts.geocodeHits)
	}
}

func TestGetNon2xxIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream boom", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Options{ForecastURL: srv.URL, GeocodeURL: srv.URL})

	if _, err := c.Geocode(testCtx(t), "anywhere"); err == nil {
		t.Error("Geocode against HTTP 500: expected error, got nil")
	}
	if _, err := c.Current(testCtx(t), Location{Lat: 1, Lon: 2}, Metric); err == nil {
		t.Error("Current against HTTP 500: expected error, got nil")
	}
	if _, err := c.Forecast(testCtx(t), Location{Lat: 1, Lon: 2}, 3, Metric); err == nil {
		t.Error("Forecast against HTTP 500: expected error, got nil")
	}
}

func TestResolveLocationByName(t *testing.T) {
	ts := newServer(t)
	c := ts.client()

	loc, found, err := resolveLocation(testCtx(t), c, "Tallinn", 0, 0, false)
	if err != nil {
		t.Fatalf("resolveLocation(name): %v", err)
	}
	if !found || loc.Name != "Tallinn" {
		t.Errorf("resolve(Tallinn) = %+v found=%v, want Tallinn/true", loc, found)
	}

	// A miss resolves to found=false with no error.
	_, found, err = resolveLocation(testCtx(t), c, "nowhere-zzz", 0, 0, false)
	if err != nil {
		t.Fatalf("resolveLocation(miss): %v", err)
	}
	if found {
		t.Error("found = true for a non-matching name, want false")
	}
}

func TestGetRetries429(t *testing.T) {
	attempt := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempt++
		if attempt <= 2 {
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, geocodeTallinn)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Options{GeocodeURL: srv.URL})

	loc, err := c.Geocode(testCtx(t), "Tallinn")
	if err != nil {
		t.Fatalf("Geocode with 429 retries: %v", err)
	}
	if loc == nil || loc.Name != "Tallinn" {
		t.Errorf("Geocode returned %+v, want Tallinn", loc)
	}
	if attempt != 3 {
		t.Errorf("attempt count = %d, want 3 (2 failures + 1 success)", attempt)
	}
}

func TestGetRetries5xx(t *testing.T) {
	attempt := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempt++
		if attempt == 1 {
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, geocodeTallinn)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Options{GeocodeURL: srv.URL})

	loc, err := c.Geocode(testCtx(t), "Tallinn")
	if err != nil {
		t.Fatalf("Geocode with 5xx retry: %v", err)
	}
	if loc == nil || loc.Name != "Tallinn" {
		t.Errorf("Geocode returned %+v, want Tallinn", loc)
	}
	if attempt != 2 {
		t.Errorf("attempt count = %d, want 2 (1 failure + 1 success)", attempt)
	}
}

func TestGetExhaustsRetries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "persistent failure", http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Options{GeocodeURL: srv.URL})

	// Use longer timeout for retry test (needs ~14s for 3 retries with backoff)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, err := c.Geocode(ctx, "anywhere")
	if err == nil {
		t.Fatal("Geocode with persistent 429: expected error, got nil")
	}
	if !strings.Contains(err.Error(), "failed after") || !strings.Contains(err.Error(), "attempts") {
		t.Errorf("error = %v, want 'failed after N attempts'", err)
	}
}

func TestGetNon429Non5xxNotRetried(t *testing.T) {
	attempt := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempt++
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Options{GeocodeURL: srv.URL})

	_, err := c.Geocode(testCtx(t), "test")
	if err == nil {
		t.Fatal("Geocode against HTTP 400: expected error, got nil")
	}
	if attempt != 1 {
		t.Errorf("attempt count = %d, want 1 (400 should not be retried)", attempt)
	}
}

// TestGetRetriesTruncatedBody is the regression test for the fix: a 2xx
// response with a truncated body (the connection "dropped mid-stream" from
// the agent's perspective) must be retried on the next attempt, mirroring
// the contract internal/agentrun pins for Exa Agent poll responses
// (TestRun_RetriesTruncatedPollBody). Without retry, a one-byte JSON
// truncation from Open-Meteo's edge is fatal even when the next request
// would have returned the full document.
func TestGetRetriesTruncatedBody(t *testing.T) {
	attempt := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if attempt == 0 {
			attempt++
			// Truncated valid JSON: the closing quote/brace is missing.
			io.WriteString(w, `{"results":[{"id":1,"name":"Tallinn"`)
			return
		}
		attempt++
		io.WriteString(w, geocodeTallinn)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Options{GeocodeURL: srv.URL})

	loc, err := c.Geocode(testCtx(t), "Tallinn")
	if err != nil {
		t.Fatalf("Geocode with truncated body retries: %v", err)
	}
	if loc == nil || loc.Name != "Tallinn" {
		t.Errorf("Geocode returned %+v, want Tallinn", loc)
	}
	if attempt != 2 {
		t.Errorf("attempt count = %d, want 2 (1 truncated + 1 success)", attempt)
	}
}

// TestGetDoesNotRetry4xxThenBadJSON guards the other side: a 4xx that
// is then followed by a malformed body must not be retried, because the
// 4xx is a deterministic upstream rejection — the same request would be
// rejected again. This protects the fix from accidentally retrying every
// error path.
func TestGetDoesNotRetry4xxThenBadJSON(t *testing.T) {
	attempt := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempt++
		if attempt == 1 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		// Truncated body should never be reached on a non-retryable status.
		io.WriteString(w, `{"results":[{"id":1`)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Options{GeocodeURL: srv.URL})

	_, err := c.Geocode(testCtx(t), "test")
	if err == nil {
		t.Fatal("Geocode against HTTP 400: expected error, got nil")
	}
	if attempt != 1 {
		t.Errorf("attempt count = %d, want 1 (400 should not be retried)", attempt)
	}
}

func TestIsTransient(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"context canceled", context.Canceled, false},
		{"context deadline", context.DeadlineExceeded, false},
		{"network error", io.EOF, true},
		{"generic error", io.ErrUnexpectedEOF, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isTransient(tt.err); got != tt.want {
				t.Errorf("isTransient(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
