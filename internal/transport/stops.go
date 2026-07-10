// Package transport is the tallinn_transport module: it queries Tallinn's open
// public-transport data (transport.tallinn.ee) to plan A→B routes, list live stop
// departures, and describe a line — no API key required.
package transport

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bepitulaz/agent-helper/internal/httpx"
)

// Environment and endpoint configuration owned by this module.
const (
	defaultBaseURL = "https://transport.tallinn.ee"
	envBaseURL     = "TALLINN_TRANSPORT_BASE_URL" // optional: override the base URL

	pathStops      = "/data/stops.txt"
	pathRoutes     = "/data/routes.txt"
	pathDepartures = "/siri-stop-departures.php?stopid="
)

// Disk cache for the small static files (stops.txt ~200KB, routes.txt ~350KB).
// They change rarely, but without a disk cache every invocation pays one or
// two extra HTTP round-trips (~0.1–0.3s each) to re-fetch them; live
// departures are never cached.
const (
	staticCacheMaxAge = 6 * time.Hour
	cacheNameStops    = "tallinn_stops.txt"
	cacheNameRoutes   = "tallinn_routes.txt"
)

// bom is the UTF-8 byte-order mark that prefixes the stops and routes files.
var bom = []byte{0xEF, 0xBB, 0xBF}

// Stop is one physical stop from stops.txt. Lat/Lng are decimal degrees (the file
// stores them as integers scaled by 100000).
type Stop struct {
	ID      string   `json:"id"`
	SiriID  string   `json:"siri_id,omitempty"`
	Lat     float64  `json:"lat"`
	Lng     float64  `json:"lng"`
	Name    string   `json:"name"`
	Info    string   `json:"info,omitempty"`
	Street  string   `json:"street,omitempty"`
	Area    string   `json:"area,omitempty"`
	City    string   `json:"city,omitempty"`
	Related []string `json:"related,omitempty"` // related stop IDs (the "Stops" column)
}

// Client fetches and caches the open Tallinn transport data for one process. The
// large static files (stops, routes) are fetched at most once via sync.Once; live
// data (departures) is never cached.
type Client struct {
	http    *http.Client
	baseURL string
	gtfsURL string
	notice  func(string, ...any)

	stopsOnce sync.Once
	stops     []Stop
	stopsByID map[string]Stop
	stopsErr  error

	routesOnce sync.Once
	routes     []Route
	routesErr  error

	gtfsOnce sync.Once
	gtfs     *gtfsData
	gtfsErr  error
}

// Options configures a Client. Zero values fall back to sensible defaults.
type Options struct {
	BaseURL string
	GTFSURL string // override the GTFS feed URL (defaults to gtfsURL; mainly for tests)
	Client  *http.Client
	Notice  func(string, ...any) // stderr sink for non-fatal notices
}

// NewClient builds a Client, defaulting the base URL, HTTP client, and notice sink.
func NewClient(opts Options) *Client {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = defaultBaseURL
	}
	hc := opts.Client
	if hc == nil {
		hc = httpx.New()
	}
	notice := opts.Notice
	if notice == nil {
		notice = func(string, ...any) {}
	}
	gtfs := strings.TrimSpace(opts.GTFSURL)
	if gtfs == "" {
		gtfs = gtfsURL
	}
	return &Client{http: hc, baseURL: base, gtfsURL: gtfs, notice: notice}
}

// get performs a GET and returns the (size-capped) body. Non-2xx is a runtime error.
func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("tallinn transport: building request: %w", err)
	}
	req.Header.Set("User-Agent", "agent-helper/1.0")
	req.Header.Set("Accept", "text/plain")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tallinn transport: request failed: %w", err)
	}
	defer httpx.DrainClose(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("tallinn transport: GET %s: unexpected HTTP %d", path, resp.StatusCode)
	}
	data, err := httpx.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("tallinn transport: reading response: %w", err)
	}
	return data, nil
}

// getStatic returns the body of baseURL+path, serving it from the on-disk
// cache when fresh and falling back to a stale copy when the fetch fails.
// The cache engages only for the default base URL: an override (tests,
// proxies) must never read bytes cached from a different server, and the
// canonical data stays keyed by one name.
func (c *Client) getStatic(ctx context.Context, path, cacheName string) ([]byte, error) {
	if c.baseURL != defaultBaseURL {
		return c.get(ctx, path)
	}
	cachePath, err := cacheFilePath(cacheName)
	if err != nil {
		return c.get(ctx, path) // no usable per-user cache dir
	}
	if fi, statErr := os.Stat(cachePath); statErr == nil && fi.Size() > 0 &&
		nowFunc().Sub(fi.ModTime()) < staticCacheMaxAge {
		if data, readErr := os.ReadFile(cachePath); readErr == nil {
			return data, nil
		}
	}
	data, err := c.get(ctx, path)
	if err != nil {
		if stale, readErr := os.ReadFile(cachePath); readErr == nil && len(stale) > 0 {
			c.notice("fetch of %s failed (%v); using cached copy", path, err)
			return stale, nil
		}
		return nil, err
	}
	if err := writeFileAtomic(cachePath, data); err != nil {
		c.notice("could not cache %s (%v)", path, err)
	}
	return data, nil
}

// writeFileAtomic writes data via a random temp file plus rename, so a
// concurrent invocation never observes (or contributes to) a partial file.
func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(tmp)
		return werr
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Stops returns the parsed stops database, fetching and caching it on first call.
func (c *Client) Stops(ctx context.Context) ([]Stop, error) {
	c.stopsOnce.Do(func() {
		data, err := c.getStatic(ctx, pathStops, cacheNameStops)
		if err != nil {
			c.stopsErr = err
			return
		}
		c.stops = parseStops(data)
		c.stopsByID = make(map[string]Stop, len(c.stops))
		for _, s := range c.stops {
			if _, ok := c.stopsByID[s.ID]; !ok {
				c.stopsByID[s.ID] = s
			}
		}
	})
	return c.stops, c.stopsErr
}

// parseStops parses the semicolon-separated stops.txt. It strips the UTF-8 BOM,
// skips the header, and tolerates short/blank lines.
func parseStops(data []byte) []Stop {
	var stops []Stop
	for _, ln := range splitLines(data) {
		f := strings.Split(ln, ";")
		if strings.EqualFold(strings.TrimSpace(field(f, 0)), "ID") {
			continue // header row
		}
		if len(f) < 6 || field(f, 0) == "" {
			continue
		}
		stops = append(stops, Stop{
			ID:      field(f, 0),
			SiriID:  field(f, 1),
			Lat:     coord(field(f, 2)),
			Lng:     coord(field(f, 3)),
			Related: splitList(field(f, 4)),
			Name:    field(f, 5),
			Info:    field(f, 6),
			Street:  field(f, 7),
			Area:    field(f, 8),
			City:    field(f, 9),
		})
	}
	return stops
}

// matchStops returns stops whose Name contains query (case-insensitive). An empty
// query matches nothing so callers don't accidentally select every stop.
func matchStops(stops []Stop, query string) []Stop {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	var out []Stop
	for _, s := range stops {
		if strings.Contains(strings.ToLower(s.Name), q) {
			out = append(out, s)
		}
	}
	return out
}

// chooseDepartureStop picks the stop to query the SIRI feed for. It prefers a
// matched stop that has a SiriID; if none of the matches has one, it falls back to
// the nearest stop (by coordinates) that does. Reports (stop, fellBack, ok).
func chooseDepartureStop(matches, all []Stop) (Stop, bool, bool) {
	for _, s := range matches {
		if s.SiriID != "" {
			return s, false, true
		}
	}
	if len(matches) == 0 {
		return Stop{}, false, false
	}
	best, ok := nearestWithSiri(all, matches[0])
	return best, true, ok
}

// nearestWithSiri returns the stop closest to origin that has a SiriID and real
// coordinates, using squared planar distance (fine for ranking within a county).
func nearestWithSiri(all []Stop, origin Stop) (Stop, bool) {
	var best Stop
	var bestDist float64
	found := false
	for _, s := range all {
		if s.SiriID == "" || (s.Lat == 0 && s.Lng == 0) {
			continue
		}
		dLat, dLng := s.Lat-origin.Lat, s.Lng-origin.Lng
		d := dLat*dLat + dLng*dLng
		if !found || d < bestDist {
			best, bestDist, found = s, d, true
		}
	}
	return best, found
}

// idSet collects the IDs of the given stops plus their related IDs, so route
// matching finds routes regardless of which platform ID a route references.
func idSet(stops []Stop) map[string]bool {
	set := make(map[string]bool)
	for _, s := range stops {
		set[s.ID] = true
		for _, r := range s.Related {
			set[r] = true
		}
	}
	return set
}

// --- shared parsing helpers ---

// splitLines strips the BOM and splits data into trimmed, non-empty lines. It
// slices line-by-line rather than converting the whole body to one string, so
// the full file is never duplicated in memory.
func splitLines(data []byte) []string {
	data = bytes.TrimPrefix(data, bom)
	out := make([]string, 0, 256)
	for len(data) > 0 {
		var ln []byte
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			ln, data = data[:i], data[i+1:]
		} else {
			ln, data = data, nil
		}
		ln = bytes.TrimRight(ln, "\r")
		if len(ln) > 0 {
			out = append(out, string(ln))
		}
	}
	return out
}

// field returns fields[i] trimmed, or "" when i is out of range.
func field(fields []string, i int) string {
	if i < 0 || i >= len(fields) {
		return ""
	}
	return strings.TrimSpace(fields[i])
}

// splitList splits a comma-separated sub-field into trimmed, non-empty tokens.
func splitList(s string) []string {
	var out []string
	for _, tok := range strings.Split(s, ",") {
		if tok = strings.TrimSpace(tok); tok != "" {
			out = append(out, tok)
		}
	}
	return out
}

// coord converts a scaled integer coordinate (degrees × 100000) to decimal degrees.
func coord(s string) float64 {
	if s == "" {
		return 0
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return n / 100000.0
	}
	return 0
}

// atoi parses an int, returning 0 on failure.
func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}
