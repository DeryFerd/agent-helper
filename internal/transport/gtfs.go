package transport

// gtfs.go builds a transfer-capable route graph for Tallinn public transport from
// the Estonia unified GTFS feed. The feed defines all 81 TLT lines and ~20K trips —
// far more than the three route definitions in transport.tallinn.ee/data/routes.txt
// — which is what makes multi-leg (transfer) planning possible.
//
// The ~48MB zip is cached on disk (re-downloaded once a day) and parsed lazily,
// once per process. Parsing streams each needed CSV member and keeps only the rows
// that belong to TLT, so the 247MB stop_times member never lands in memory whole.

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// GTFS caching and download bounds.
const (
	gtfsCacheDir    = "agent-helper"           // subdirectory under os.UserCacheDir()
	gtfsCacheName   = "gtfs_estonia.zip"        // cached archive filename
	gtfsCacheMaxAge = 24 * time.Hour            // re-download when the cache is older
	gtfsMaxBytes    = 200 << 20                 // hard cap on a download (safety guard)
	gtfsUserAgent   = "agent-helper/1.0"        // Cloudflare in front of the feed wants this
)

// GTFS member filenames read from the archive.
const (
	fRoutes    = "routes.txt"
	fStops     = "stops.txt"
	fTrips     = "trips.txt"
	fStopTimes = "stop_times.txt"
	fCalendar  = "calendar.txt"
)

// nowFunc yields the current time; overridable in tests so calendar "runs today"
// checks are deterministic.
var nowFunc = time.Now

// gtfsRoute is one TLT line from routes.txt.
type gtfsRoute struct {
	id        string
	shortName string // e.g. "42" — used as the human route number
	longName  string
	transport string // normalized "bus" | "tram" | "trol"
	routeType int
}

// gtfsStop is one stop from stops.txt. code is stops.txt's stop_code, which equals
// the ID used in transport.tallinn.ee's stops.txt — the join between the two feeds.
type gtfsStop struct {
	id   string // stop_id (the integer-like key referenced by stop_times)
	code string // stop_code (== TLT stops.txt ID, e.g. "09005-1")
	name string
	lat  float64
	lng  float64
}

// pattern is one directional stop sequence of a route (a route's two directions,
// and any short-turn variants, are distinct patterns). It is the unit the planner
// treats as a "route": boarding must precede alighting within the ordered stops.
type pattern struct {
	routeID      string
	shortName    string
	transport    string
	headsign     string
	stops        []string       // ordered GTFS stop_ids
	stationIndex map[string]int // station key -> earliest index in stops
}

// gtfsData is the parsed, in-memory route graph, cached on the Client.
type gtfsData struct {
	routes    map[string]*gtfsRoute // route_id -> route
	stops     map[string]*gtfsStop  // stop_id -> stop
	codeIndex map[string][]string   // stop_code -> stop_ids (platforms share a code group)

	patterns          []pattern
	stationOf         map[string]string   // stop_id -> station key (normalized name)
	stationStops      map[string][]string // station key -> stop_ids
	stationToPatterns map[string][]int    // station key -> pattern indices serving it
}

// gtfsData returns the parsed feed, downloading, caching, and parsing it once.
func (c *Client) gtfsData(ctx context.Context) (*gtfsData, error) {
	c.gtfsOnce.Do(func() {
		c.gtfs, c.gtfsErr = c.loadGTFS(ctx)
	})
	return c.gtfs, c.gtfsErr
}

// loadGTFS ensures the archive is cached, then parses it.
func (c *Client) loadGTFS(ctx context.Context) (*gtfsData, error) {
	path, err := c.ensureGTFS(ctx)
	if err != nil {
		return nil, err
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("gtfs: opening %s: %w", path, err)
	}
	defer zr.Close()
	return parseGTFS(ctx, &zr.Reader)
}

// ensureGTFS returns the path to a fresh-enough cached archive, downloading it when
// the cache is missing or stale. A failed refresh falls back to an existing (stale)
// copy rather than erroring, so transient network trouble doesn't break planning.
func (c *Client) ensureGTFS(ctx context.Context) (string, error) {
	path, err := gtfsCachePath()
	if err != nil {
		return "", err
	}
	if fi, statErr := os.Stat(path); statErr == nil && fi.Size() > 0 {
		if nowFunc().Sub(fi.ModTime()) < gtfsCacheMaxAge {
			return path, nil
		}
	}
	if err := c.downloadGTFS(ctx, path); err != nil {
		if fi, statErr := os.Stat(path); statErr == nil && fi.Size() > 0 {
			c.notice("note: GTFS refresh failed (%v); using cached copy\n", err)
			return path, nil
		}
		return "", err
	}
	return path, nil
}

// gtfsCachePath is the on-disk archive location, creating the cache directory.
func gtfsCachePath() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, gtfsCacheDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("gtfs: creating cache dir: %w", err)
	}
	return filepath.Join(dir, gtfsCacheName), nil
}

// downloadGTFS streams the archive to a temp file and atomically renames it into
// place, so a partial download never replaces a good cache.
func (c *Client) downloadGTFS(ctx context.Context, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.gtfsURL, nil)
	if err != nil {
		return fmt.Errorf("gtfs: building request: %w", err)
	}
	req.Header.Set("User-Agent", gtfsUserAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("gtfs: download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("gtfs: GET %s: unexpected HTTP %d", c.gtfsURL, resp.StatusCode)
	}

	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("gtfs: creating cache file: %w", err)
	}
	_, copyErr := io.Copy(f, io.LimitReader(resp.Body, gtfsMaxBytes))
	closeErr := f.Close()
	if copyErr != nil {
		os.Remove(tmp)
		return fmt.Errorf("gtfs: writing cache: %w", copyErr)
	}
	if closeErr != nil {
		os.Remove(tmp)
		return fmt.Errorf("gtfs: writing cache: %w", closeErr)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("gtfs: finalizing cache: %w", err)
	}
	return nil
}

// parseGTFS reads the needed members and builds the route graph. Only routes.txt,
// stops.txt, trips.txt, and stop_times.txt are required; calendar.txt is optional
// (some feeds express service only via calendar_dates).
func parseGTFS(ctx context.Context, zr *zip.Reader) (*gtfsData, error) {
	routes, err := parseGTFSRoutes(zr)
	if err != nil {
		return nil, err
	}
	if len(routes) == 0 {
		return nil, fmt.Errorf("gtfs: no TLT routes found (agency %s)", tltAgencyID)
	}

	activeSvc, err := parseGTFSCalendar(zr)
	if err != nil {
		return nil, err
	}

	trips, err := parseGTFSTrips(zr, routes, activeSvc)
	if err != nil {
		return nil, err
	}

	stops, codeIndex, err := parseGTFSStops(zr)
	if err != nil {
		return nil, err
	}

	tripStops, err := parseGTFSStopTimes(ctx, zr, trips)
	if err != nil {
		return nil, err
	}

	gd := &gtfsData{routes: routes, stops: stops, codeIndex: codeIndex}
	gd.buildPatterns(trips, tripStops)
	gd.buildStations()
	return gd, nil
}

// parseGTFSRoutes reads routes.txt, keeping only TLT lines.
func parseGTFSRoutes(zr *zip.Reader) (map[string]*gtfsRoute, error) {
	routes := make(map[string]*gtfsRoute)
	err := forEachCSVRow(zr, fRoutes, false, func(r csvRow) error {
		id := r.get("route_id")
		if !isTLTRoute(id, r.get("agency_id")) {
			return nil
		}
		rt := atoi(r.get("route_type"))
		routes[id] = &gtfsRoute{
			id:        id,
			shortName: r.get("route_short_name"),
			longName:  r.get("route_long_name"),
			routeType: rt,
			transport: transportFor(id, rt),
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("gtfs: parsing routes: %w", err)
	}
	return routes, nil
}

// parseGTFSCalendar reads calendar.txt (optional) and returns the set of service_ids
// that run on the current day per nowFunc.
func parseGTFSCalendar(zr *zip.Reader) (map[string]bool, error) {
	now := nowFunc()
	today := now.Format("20060102")
	isoWeekday := int(now.Weekday()) // Sun=0..Sat=6
	if isoWeekday == 0 {
		isoWeekday = 7 // remap to Mon=1..Sun=7
	}
	days := [8]string{"", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

	active := make(map[string]bool)
	err := forEachCSVRow(zr, fCalendar, true, func(r csvRow) error {
		if r.get(days[isoWeekday]) != "1" {
			return nil
		}
		if start := r.get("start_date"); start != "" && today < start {
			return nil
		}
		if end := r.get("end_date"); end != "" && today > end {
			return nil
		}
		if sid := r.get("service_id"); sid != "" {
			active[sid] = true
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("gtfs: parsing calendar: %w", err)
	}
	return active, nil
}

// tripInfo is the per-trip metadata the planner needs.
type tripInfo struct {
	routeID  string
	headsign string
	active   bool // service runs today
}

// parseGTFSTrips reads trips.txt, keeping trips of TLT routes and flagging those
// whose service runs today.
func parseGTFSTrips(zr *zip.Reader, routes map[string]*gtfsRoute, activeSvc map[string]bool) (map[string]tripInfo, error) {
	trips := make(map[string]tripInfo)
	err := forEachCSVRow(zr, fTrips, false, func(r csvRow) error {
		rid := r.get("route_id")
		if _, ok := routes[rid]; !ok {
			return nil // not a TLT route
		}
		tid := r.get("trip_id")
		if tid == "" {
			return nil
		}
		trips[tid] = tripInfo{
			routeID:  rid,
			headsign: r.get("trip_headsign"),
			active:   activeSvc[r.get("service_id")],
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("gtfs: parsing trips: %w", err)
	}
	return trips, nil
}

// parseGTFSStops reads all of stops.txt (small relative to the feed) so every
// stop_id referenced by stop_times resolves, and indexes stops by stop_code.
func parseGTFSStops(zr *zip.Reader) (map[string]*gtfsStop, map[string][]string, error) {
	stops := make(map[string]*gtfsStop)
	codeIndex := make(map[string][]string)
	err := forEachCSVRow(zr, fStops, false, func(r csvRow) error {
		id := r.get("stop_id")
		if id == "" {
			return nil
		}
		code := r.get("stop_code")
		stops[id] = &gtfsStop{
			id:   id,
			code: code,
			name: r.get("stop_name"),
			lat:  parseFloat(r.get("stop_lat")),
			lng:  parseFloat(r.get("stop_lon")),
		}
		if code != "" {
			codeIndex[code] = append(codeIndex[code], id)
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("gtfs: parsing stops: %w", err)
	}
	return stops, codeIndex, nil
}

// stopTime is one stop visited by a trip, before ordering.
type stopTime struct {
	seq int
	id  string
}

// parseGTFSStopTimes scans the large stop_times.txt once, keeping only rows for TLT
// trips. The context is checked periodically so a slow scan can be canceled.
func parseGTFSStopTimes(ctx context.Context, zr *zip.Reader, trips map[string]tripInfo) (map[string][]stopTime, error) {
	tripStops := make(map[string][]stopTime, len(trips))
	var n int
	err := forEachCSVRow(zr, fStopTimes, false, func(r csvRow) error {
		if n++; n&0xFFFF == 0 { // ~ every 65k rows
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		tid := r.get("trip_id")
		if _, ok := trips[tid]; !ok {
			return nil // not a TLT trip
		}
		tripStops[tid] = append(tripStops[tid], stopTime{seq: atoi(r.get("stop_sequence")), id: r.get("stop_id")})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("gtfs: parsing stop_times: %w", err)
	}
	return tripStops, nil
}

// buildPatterns collapses trips into distinct directional stop sequences. Trips
// whose service runs today are preferred; if none are active (e.g. a stale
// calendar) it falls back to every trip so planning still works.
func (gd *gtfsData) buildPatterns(trips map[string]tripInfo, tripStops map[string][]stopTime) {
	anyActive := false
	for _, t := range trips {
		if t.active {
			anyActive = true
			break
		}
	}

	seen := make(map[string]bool)
	for tid, sts := range tripStops {
		t := trips[tid]
		if anyActive && !t.active {
			continue
		}
		if len(sts) < 2 {
			continue
		}
		sort.Slice(sts, func(i, j int) bool { return sts[i].seq < sts[j].seq })
		ids := make([]string, len(sts))
		for i := range sts {
			ids[i] = sts[i].id
		}
		sig := t.routeID + "|" + strings.Join(ids, ",")
		if seen[sig] {
			continue
		}
		seen[sig] = true
		rt := gd.routes[t.routeID]
		gd.patterns = append(gd.patterns, pattern{
			routeID:   t.routeID,
			shortName: rt.shortName,
			transport: rt.transport,
			headsign:  t.headsign,
			stops:     ids,
		})
	}

	// Deterministic order so equal-cost plans resolve identically across runs.
	sort.Slice(gd.patterns, func(i, j int) bool {
		a, b := gd.patterns[i], gd.patterns[j]
		if a.routeID != b.routeID {
			return a.routeID < b.routeID
		}
		if len(a.stops) != len(b.stops) {
			return len(a.stops) > len(b.stops)
		}
		return strings.Join(a.stops, ",") < strings.Join(b.stops, ",")
	})
}

// buildStations groups the stops that patterns visit into stations (by normalized
// name, so transfers between a station's platforms are allowed) and derives the
// per-pattern station index plus the station→patterns adjacency the planner walks.
func (gd *gtfsData) buildStations() {
	gd.stationOf = make(map[string]string)
	gd.stationStops = make(map[string][]string)
	gd.stationToPatterns = make(map[string][]int)

	stationFor := func(id string) string {
		if key, ok := gd.stationOf[id]; ok {
			return key
		}
		key := ""
		if s := gd.stops[id]; s != nil {
			key = stationKey(s.name)
		}
		if key == "" {
			key = id // isolate unnamed stops rather than merging them
		}
		gd.stationOf[id] = key
		gd.stationStops[key] = append(gd.stationStops[key], id)
		return key
	}

	seenStationPattern := make(map[string]bool)
	for pi := range gd.patterns {
		p := &gd.patterns[pi]
		p.stationIndex = make(map[string]int, len(p.stops))
		for i, id := range p.stops {
			key := stationFor(id)
			if _, ok := p.stationIndex[key]; !ok {
				p.stationIndex[key] = i
			}
			sk := key + "\x00" + strconv.Itoa(pi)
			if !seenStationPattern[sk] {
				seenStationPattern[sk] = true
				gd.stationToPatterns[key] = append(gd.stationToPatterns[key], pi)
			}
		}
	}
}

// --- filtering / classification helpers ---

// isTLTRoute reports whether a route belongs to Tallinna Linnatransport, by agency
// id or by the feed's route_id prefix.
func isTLTRoute(routeID, agencyID string) bool {
	return agencyID == tltAgencyID || strings.HasPrefix(routeID, "tallinna-lin_")
}

// transportFor normalizes a route to "bus" | "tram" | "trol", preferring the
// route_id prefix and falling back to GTFS route_type.
func transportFor(routeID string, routeType int) string {
	switch {
	case strings.Contains(routeID, "_tram_"):
		return "tram"
	case strings.Contains(routeID, "_trol_"):
		return "trol"
	case strings.Contains(routeID, "_bus_"):
		return "bus"
	}
	switch routeType {
	case 0, 900, 901, 902, 903, 904, 905, 906: // tram / light rail
		return "tram"
	case 11, 800: // trolleybus
		return "trol"
	default:
		return "bus"
	}
}

// stationKey normalizes a stop name into a station grouping key.
func stationKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// --- CSV helpers ---

// csvRow is a header-indexed view of one CSV record, so fields are read by column
// name regardless of column order.
type csvRow struct {
	idx map[string]int
	rec []string
}

// get returns the trimmed value of a named column, or "" when absent.
func (r csvRow) get(col string) string {
	if i, ok := r.idx[col]; ok && i < len(r.rec) {
		return strings.TrimSpace(r.rec[i])
	}
	return ""
}

// forEachCSVRow opens a member and invokes fn per data row. A missing member is an
// error unless optional is set (in which case it is skipped).
func forEachCSVRow(zr *zip.Reader, name string, optional bool, fn func(csvRow) error) error {
	rc, err := openZipMember(zr, name)
	if err != nil {
		if optional {
			return nil
		}
		return err
	}
	defer rc.Close()
	return readCSV(rc, fn)
}

// readCSV streams a CSV, mapping the header to column indices and calling fn for
// each subsequent record. It tolerates ragged rows and reuses the record buffer.
func readCSV(r io.Reader, fn func(csvRow) error) error {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true

	header, err := cr.Read()
	if err != nil {
		if err == io.EOF {
			return nil // empty file
		}
		return err
	}
	idx := make(map[string]int, len(header))
	for i, h := range header {
		idx[trimBOM(strings.TrimSpace(h))] = i
	}

	row := csvRow{idx: idx}
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		row.rec = rec
		if err := fn(row); err != nil {
			return err
		}
	}
}

// openZipMember returns a reader for the named archive member.
func openZipMember(zr *zip.Reader, name string) (io.ReadCloser, error) {
	for _, f := range zr.File {
		if f.Name == name {
			return f.Open()
		}
	}
	return nil, fmt.Errorf("gtfs: %s not found in archive", name)
}

// trimBOM strips a leading UTF-8 byte-order mark, which prefixes the first header
// cell of some GTFS members.
func trimBOM(s string) string {
	return strings.TrimPrefix(s, "\ufeff")
}

// parseFloat parses a float, returning 0 on failure.
func parseFloat(s string) float64 {
	if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
		return f
	}
	return 0
}
