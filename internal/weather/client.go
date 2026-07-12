// Package weather is the weather module: it looks up current conditions and daily
// forecasts from Open-Meteo (open-meteo.com) for a place name or coordinates —
// no API key required. Place names are resolved via Open-Meteo's free geocoding
// endpoint; forecasts come from the forecast endpoint.
package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bepitulaz/agent-helper/internal/httpx"
)

// Open-Meteo hosts and endpoint configuration owned by this module. Both hosts
// are open (no key). WEATHER_BASE_URL / WEATHER_GEOCODE_URL override the forecast
// and geocoding hosts respectively (testing only).
const (
	defaultForecastURL = "https://api.open-meteo.com"
	defaultGeocodeURL  = "https://geocoding-api.open-meteo.com"
	envForecastBaseURL = "WEATHER_BASE_URL"    // optional: override the forecast host
	envGeocodeBaseURL  = "WEATHER_GEOCODE_URL" // optional: override the geocoding host

	pathForecast = "/v1/forecast"
	pathGeocode  = "/v1/search"

	// currentVars/dailyVars are the Open-Meteo variable lists this module requests.
	currentVars = "temperature_2m,relative_humidity_2m,apparent_temperature,is_day,precipitation,weather_code,wind_speed_10m,wind_direction_10m"
	dailyVars   = "weather_code,temperature_2m_max,temperature_2m_min,precipitation_sum,wind_speed_10m_max"

	// Retry configuration for transient failures (429, 5xx, network errors).
	maxRetries      = 3
	initialBackoff  = 2 * time.Second
	maxBackoff      = 8 * time.Second
	backoffMultiple = 2
)

// Location identifies a place to fetch weather for. It doubles as the geocoding
// result and as the "location" object echoed in JSON output.
type Location struct {
	Name     string  `json:"name,omitempty"`
	Admin1   string  `json:"admin1,omitempty"`
	Country  string  `json:"country,omitempty"`
	Timezone string  `json:"timezone,omitempty"`
	Lat      float64 `json:"latitude"`
	Lon      float64 `json:"longitude"`
}

// UnitLabels carries the human unit strings Open-Meteo reports for the values in a
// view (e.g. "°C", "km/h", "mm"), so callers know how to read the numbers.
type UnitLabels struct {
	Temperature   string `json:"temperature,omitempty"`
	WindSpeed     string `json:"wind_speed,omitempty"`
	Precipitation string `json:"precipitation,omitempty"`
}

// CurrentView is the current-conditions result for one location.
type CurrentView struct {
	Location      Location   `json:"location"`
	Time          string     `json:"time"`
	IsDay         bool       `json:"is_day"`
	Code          int        `json:"weather_code"`
	Condition     string     `json:"condition"`
	Temperature   float64    `json:"temperature"`
	Apparent      float64    `json:"apparent_temperature"`
	Humidity      float64    `json:"relative_humidity"`
	Precipitation float64    `json:"precipitation"`
	WindSpeed     float64    `json:"wind_speed"`
	WindDirection float64    `json:"wind_direction"`
	Units         UnitLabels `json:"units"`
}

// ForecastView is the multi-day daily forecast for one location.
type ForecastView struct {
	Location Location     `json:"location"`
	Days     []DailyEntry `json:"days"`
	Units    UnitLabels   `json:"units"`
}

// DailyEntry is one day of the forecast.
type DailyEntry struct {
	Date          string  `json:"date"`
	Code          int     `json:"weather_code"`
	Condition     string  `json:"condition"`
	TempMax       float64 `json:"temperature_max"`
	TempMin       float64 `json:"temperature_min"`
	Precipitation float64 `json:"precipitation_sum"`
	WindMax       float64 `json:"wind_speed_max"`
}

// Client fetches Open-Meteo geocoding and forecast data. It holds no state beyond
// its HTTP client and the two hosts; every call is a fresh request.
type Client struct {
	http        *http.Client
	forecastURL string
	geocodeURL  string
}

// Options configures a Client. Zero values fall back to sensible defaults; the URL
// overrides exist so tests can point the client at an httptest server.
type Options struct {
	ForecastURL string
	GeocodeURL  string
	Client      *http.Client
}

// NewClient builds a Client, defaulting the two hosts and the HTTP client.
func NewClient(opts Options) *Client {
	fc := strings.TrimRight(strings.TrimSpace(opts.ForecastURL), "/")
	if fc == "" {
		fc = defaultForecastURL
	}
	gc := strings.TrimRight(strings.TrimSpace(opts.GeocodeURL), "/")
	if gc == "" {
		gc = defaultGeocodeURL
	}
	hc := opts.Client
	if hc == nil {
		hc = httpx.New()
	}
	return &Client{http: hc, forecastURL: fc, geocodeURL: gc}
}

// get performs a GET and returns the (size-capped) body. Non-2xx is a runtime error.
// Transient errors (429, 5xx, network failures) are retried with exponential backoff.
func (c *Client) get(ctx context.Context, rawURL string) ([]byte, error) {
	var lastErr error
	backoff := initialBackoff

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			// Honor context cancellation between retries
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
			backoff *= backoffMultiple
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, fmt.Errorf("weather: building request: %w", err)
		}
		req.Header.Set("User-Agent", "agent-helper/1.0")
		req.Header.Set("Accept", "application/json")

		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("weather: request failed: %w", err)
			if isTransient(err) && attempt < maxRetries {
				continue
			}
			return nil, lastErr
		}

		// Check status before reading body
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			httpx.DrainClose(resp.Body)
			lastErr = fmt.Errorf("weather: GET %s: unexpected HTTP %d", rawURL, resp.StatusCode)
			if attempt < maxRetries {
				continue
			}
			// Exhausted retries - return with attempt count
			return nil, fmt.Errorf("weather: request failed after %d attempts: %w", maxRetries+1, lastErr)
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			httpx.DrainClose(resp.Body)
			return nil, fmt.Errorf("weather: GET %s: unexpected HTTP %d", rawURL, resp.StatusCode)
		}

		data, err := httpx.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("weather: reading response: %w", err)
		}
		// A 2xx with a body that isn't valid JSON is treated as transient:
		// the connection likely dropped mid-stream (or the upstream served a
		// half-baked response), and the next attempt will usually see the full
		// document. This mirrors internal/agentrun's contract for Exa Agent
		// poll bodies and protects against transient edge failures that would
		// otherwise be fatal.
		if !json.Valid(data) {
			lastErr = fmt.Errorf("weather: GET %s: truncated or invalid JSON body", rawURL)
			if attempt < maxRetries {
				continue
			}
			return nil, fmt.Errorf("weather: request failed after %d attempts: %w", maxRetries+1, lastErr)
		}
		return data, nil
	}

	// Should not reach here, but return last error with attempt count
	return nil, fmt.Errorf("weather: request failed after %d attempts: %w", maxRetries+1, lastErr)
}

// isTransient reports whether an error is likely transient (network blip, timeout).
func isTransient(err error) bool {
	if err == nil {
		return false
	}
	// Context errors are not transient — they're caller-driven cancellation.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	// Network-level failures are transient.
	return true
}

// Geocode resolves a place name to its first matching location. A no-match response
// (Open-Meteo omits the "results" key) returns (nil, nil) — not an error.
func (c *Client) Geocode(ctx context.Context, name string) (*Location, error) {
	params := url.Values{}
	params.Set("name", name)
	params.Set("count", "1")
	params.Set("language", "en")
	params.Set("format", "json")

	data, err := c.get(ctx, c.geocodeURL+pathGeocode+"?"+params.Encode())
	if err != nil {
		return nil, err
	}
	var resp geocodeResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("weather: decoding geocoding response: %w", err)
	}
	if len(resp.Results) == 0 {
		return nil, nil
	}
	r := resp.Results[0]
	return &Location{
		Name:     r.Name,
		Admin1:   r.Admin1,
		Country:  r.Country,
		Timezone: r.Timezone,
		Lat:      r.Latitude,
		Lon:      r.Longitude,
	}, nil
}

// Current fetches current conditions for a resolved location.
func (c *Client) Current(ctx context.Context, loc Location, units Units) (*CurrentView, error) {
	params := url.Values{}
	params.Set("current", currentVars)
	units.apply(params)

	var resp forecastResponse
	if err := c.forecast(ctx, loc, params, &resp); err != nil {
		return nil, err
	}
	if loc.Timezone == "" {
		loc.Timezone = resp.Timezone
	}
	return &CurrentView{
		Location:      loc,
		Time:          resp.Current.Time,
		IsDay:         resp.Current.IsDay == 1,
		Code:          resp.Current.Code,
		Condition:     conditionText(resp.Current.Code),
		Temperature:   resp.Current.Temperature,
		Apparent:      resp.Current.Apparent,
		Humidity:      resp.Current.Humidity,
		Precipitation: resp.Current.Precipitation,
		WindSpeed:     resp.Current.WindSpeed,
		WindDirection: resp.Current.WindDirection,
		Units: UnitLabels{
			Temperature:   resp.CurrentUnits.Temperature,
			WindSpeed:     resp.CurrentUnits.WindSpeed,
			Precipitation: resp.CurrentUnits.Precipitation,
		},
	}, nil
}

// Forecast fetches a daily forecast of the given length for a resolved location.
func (c *Client) Forecast(ctx context.Context, loc Location, days int, units Units) (*ForecastView, error) {
	params := url.Values{}
	params.Set("daily", dailyVars)
	params.Set("forecast_days", strconv.Itoa(days))
	units.apply(params)

	var resp forecastResponse
	if err := c.forecast(ctx, loc, params, &resp); err != nil {
		return nil, err
	}
	if loc.Timezone == "" {
		loc.Timezone = resp.Timezone
	}
	n := len(resp.Daily.Time)
	entries := make([]DailyEntry, 0, n)
	for i := 0; i < n; i++ {
		code := at(resp.Daily.Code, i)
		entries = append(entries, DailyEntry{
			Date:          resp.Daily.Time[i],
			Code:          code,
			Condition:     conditionText(code),
			TempMax:       atFloat(resp.Daily.TempMax, i),
			TempMin:       atFloat(resp.Daily.TempMin, i),
			Precipitation: atFloat(resp.Daily.PrecipitationSum, i),
			WindMax:       atFloat(resp.Daily.WindMax, i),
		})
	}
	return &ForecastView{
		Location: loc,
		Days:     entries,
		Units: UnitLabels{
			Temperature:   resp.DailyUnits.Temperature,
			WindSpeed:     resp.DailyUnits.WindSpeed,
			Precipitation: resp.DailyUnits.Precipitation,
		},
	}, nil
}

// forecast issues one forecast request for loc with the given extra params (which
// already include "current" or "daily" plus any unit overrides) and decodes it.
func (c *Client) forecast(ctx context.Context, loc Location, params url.Values, out *forecastResponse) error {
	params.Set("latitude", strconv.FormatFloat(loc.Lat, 'f', -1, 64))
	params.Set("longitude", strconv.FormatFloat(loc.Lon, 'f', -1, 64))
	params.Set("timezone", "auto")

	data, err := c.get(ctx, c.forecastURL+pathForecast+"?"+params.Encode())
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("weather: decoding forecast response: %w", err)
	}
	return nil
}

// --- Open-Meteo wire types (decoded, then mapped into the view structs above) ---

type geocodeResponse struct {
	Results []geocodeResult `json:"results"`
}

type geocodeResult struct {
	Name      string  `json:"name"`
	Admin1    string  `json:"admin1"`
	Country   string  `json:"country"`
	Timezone  string  `json:"timezone"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type forecastResponse struct {
	Timezone     string       `json:"timezone"`
	CurrentUnits unitBlock    `json:"current_units"`
	Current      currentBlock `json:"current"`
	DailyUnits   dailyUnits   `json:"daily_units"`
	Daily        dailyBlock   `json:"daily"`
}

type unitBlock struct {
	Temperature   string `json:"temperature_2m"`
	WindSpeed     string `json:"wind_speed_10m"`
	Precipitation string `json:"precipitation"`
}

type currentBlock struct {
	Time          string  `json:"time"`
	Temperature   float64 `json:"temperature_2m"`
	Apparent      float64 `json:"apparent_temperature"`
	Humidity      float64 `json:"relative_humidity_2m"`
	IsDay         int     `json:"is_day"`
	Precipitation float64 `json:"precipitation"`
	Code          int     `json:"weather_code"`
	WindSpeed     float64 `json:"wind_speed_10m"`
	WindDirection float64 `json:"wind_direction_10m"`
}

type dailyUnits struct {
	Temperature   string `json:"temperature_2m_max"`
	Precipitation string `json:"precipitation_sum"`
	WindSpeed     string `json:"wind_speed_10m_max"`
}

type dailyBlock struct {
	Time             []string  `json:"time"`
	Code             []int     `json:"weather_code"`
	TempMax          []float64 `json:"temperature_2m_max"`
	TempMin          []float64 `json:"temperature_2m_min"`
	PrecipitationSum []float64 `json:"precipitation_sum"`
	WindMax          []float64 `json:"wind_speed_10m_max"`
}

// at / atFloat index parallel daily arrays defensively: Open-Meteo returns them the
// same length, but a short/absent array must not panic.
func at(s []int, i int) int {
	if i < 0 || i >= len(s) {
		return 0
	}
	return s[i]
}

func atFloat(s []float64, i int) float64 {
	if i < 0 || i >= len(s) {
		return 0
	}
	return s[i]
}
