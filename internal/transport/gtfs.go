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
	gtfsCacheDir    = "agent-helper"     // subdirectory under os.UserCacheDir()
	gtfsCacheName   = "gtfs_estonia.zip" // cached archive filename
	gtfsCacheMaxAge = 24 * time.Hour     // re-download when the cache is older
	gtfsMaxBytes    = 200 << 20          // hard cap on a download (safety guard)
	gtfsUserAgent   = "agent-helper/1.0" // Cloudflare in front of the feed wants this
)

// GTFS member filenames read from the archive.
const (
	fRoutes    = "routes.txt"
	fStops     = "stops.txt"
	fTrips     = "trips.txt"
	fStopTimes = "stop_times.txt"
	fCalendar  = "calendar.txt"
)

// Decompressed-size caps per archive member. gtfsMaxBytes limits only the
// compressed download; deflate can expand ~1000:1, so without these a hostile
// feed could balloon a 200 MB zip into hundreds of GB of CSV (either as one
// giant record — encoding/csv buffers a full record in memory — or as endless
// rows). Caps are ~2× the real feed's decompressed sizes (stop_times.txt is
// ~250 MB, trips.txt ~22 MB, stops.txt ~2 MB).
var gtfsMemberMaxBytes = map[string]int64{
	fRoutes:    16 << 20,
	fStops:     64 << 20,
	fTrips:     128 << 20,
	fStopTimes: 512 << 20,
	fCalendar:  16 << 20,
}

// Retained-row caps. The member byte caps bound what is read; these bound what
// is kept, since a hostile feed can make every row match the TLT filters (the
// route_id prefix is attacker-chosen). Real numbers: ~35k stops, ~20k TLT
// trips, ~600k retained stop_time rows.
const (
	gtfsMaxStops        = 500_000
	gtfsMaxTrips        = 500_000
	gtfsMaxStopTimeRows = 5_000_000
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
	stationKeys  []string       // station key per stop, parallel to stops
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

// loadGTFS ensures the archive is cached, then loads the parsed graph — from
// the derived-graph cache when it matches the archive and service day, else
// by parsing the zip (and refreshing the graph cache). An archive that fails
// to parse is deleted: leaving it would poison planning until the cache
// expired, since freshness is judged by mtime alone. Context cancellation
// mid-parse is not the archive's fault and keeps the cache.
func (c *Client) loadGTFS(ctx context.Context) (*gtfsData, error) {
	path, err := c.ensureGTFS(ctx)
	if err != nil {
		return nil, err
	}

	graphPath, graphPathErr := cacheFilePath(graphCacheName)
	key, keyErr := graphKeyFor(path)
	cacheUsable := graphPathErr == nil && keyErr == nil
	if cacheUsable {
		if gd := loadGraphCache(graphPath, key); gd != nil {
			return gd, nil
		}
	}

	gd, err := parseGTFSFile(ctx, path)
	if err != nil {
		if ctx.Err() == nil {
			os.Remove(path)
			c.notice("discarded unusable GTFS cache (%v)", err)
		}
		return nil, err
	}
	if cacheUsable {
		if err := saveGraphCache(graphPath, key, gd); err != nil {
			c.notice("could not persist parsed GTFS graph (%v)", err)
		}
	}
	return gd, nil
}

// parseGTFSFile opens the cached archive and parses it.
func parseGTFSFile(ctx context.Context, path string) (*gtfsData, error) {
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
			c.notice("GTFS refresh failed (%v); using cached copy", err)
			return path, nil
		}
		return "", err
	}
	return path, nil
}

// cacheFilePath is the on-disk location for a named cache file, creating the
// cache directory (0700 — it may hold data derived per user). There is
// deliberately no fallback to os.TempDir(): a world-shared, predictable path
// would let another local user pre-plant files or symlinks. When no user cache
// dir exists (e.g. cron without $HOME) callers proceed uncached instead.
func cacheFilePath(name string) (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		return "", fmt.Errorf("transport cache: no user cache directory (set $HOME or $XDG_CACHE_HOME)")
	}
	dir := filepath.Join(base, gtfsCacheDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("transport cache: creating cache dir: %w", err)
	}
	return filepath.Join(dir, name), nil
}

// gtfsCachePath is the on-disk archive location.
func gtfsCachePath() (string, error) {
	return cacheFilePath(gtfsCacheName)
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

	// A random temp name (vs a fixed path+".tmp") keeps concurrent CLI
	// invocations from interleaving writes into the same file, and defuses a
	// pre-planted symlink at a predictable name.
	f, err := os.CreateTemp(filepath.Dir(path), gtfsCacheName+".*.tmp")
	if err != nil {
		return fmt.Errorf("gtfs: creating cache file: %w", err)
	}
	tmp := f.Name()
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, gtfsMaxBytes+1))
	if copyErr == nil && n > gtfsMaxBytes {
		// Erroring beats silently truncating: a cut-off zip would be renamed
		// into place and poison the cache until it expires.
		copyErr = fmt.Errorf("download exceeds %d-byte cap", int64(gtfsMaxBytes))
	}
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
	cols := []string{"route_id", "agency_id", "route_type", "route_short_name", "route_long_name"}
	err := forEachCSVRow(zr, fRoutes, false, cols, func(v []string) error {
		id := v[0]
		if !isTLTRoute(id, v[1]) {
			return nil
		}
		rt := atoi(v[2])
		routes[id] = &gtfsRoute{
			id:        id,
			shortName: v[3],
			longName:  v[4],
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
	cols := []string{days[isoWeekday], "start_date", "end_date", "service_id"}
	err := forEachCSVRow(zr, fCalendar, true, cols, func(v []string) error {
		if v[0] != "1" {
			return nil
		}
		if start := v[1]; start != "" && today < start {
			return nil
		}
		if end := v[2]; end != "" && today > end {
			return nil
		}
		if sid := v[3]; sid != "" {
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

// parseGTFSTrips reads trips.txt, keeping trips of TLT routes. Trips whose
// service does not run today are dropped here — before the far more expensive
// stop_times scan — unless nothing at all is active (a stale calendar), in
// which case every trip is kept so planning still works.
func parseGTFSTrips(zr *zip.Reader, routes map[string]*gtfsRoute, activeSvc map[string]bool) (map[string]tripInfo, error) {
	trips := make(map[string]tripInfo)
	anyActive := false
	cols := []string{"route_id", "trip_id", "trip_headsign", "service_id"}
	err := forEachCSVRow(zr, fTrips, false, cols, func(v []string) error {
		rid := v[0]
		if _, ok := routes[rid]; !ok {
			return nil // not a TLT route
		}
		tid := v[1]
		if tid == "" {
			return nil
		}
		if len(trips) >= gtfsMaxTrips {
			return fmt.Errorf("more than %d TLT trips (feed hostile or broken)", gtfsMaxTrips)
		}
		active := activeSvc[v[3]]
		anyActive = anyActive || active
		trips[tid] = tripInfo{
			routeID:  rid,
			headsign: v[2],
			active:   active,
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("gtfs: parsing trips: %w", err)
	}
	if anyActive {
		for tid, t := range trips {
			if !t.active {
				delete(trips, tid)
			}
		}
	}
	return trips, nil
}

// parseGTFSStops reads all of stops.txt (small relative to the feed) so every
// stop_id referenced by stop_times resolves, and indexes stops by stop_code.
func parseGTFSStops(zr *zip.Reader) (map[string]*gtfsStop, map[string][]string, error) {
	stops := make(map[string]*gtfsStop, 1<<15) // the real feed has ~35k stops
	codeIndex := make(map[string][]string, 1<<15)
	cols := []string{"stop_id", "stop_code", "stop_name", "stop_lat", "stop_lon"}
	err := forEachCSVRow(zr, fStops, false, cols, func(v []string) error {
		id := v[0]
		if id == "" {
			return nil
		}
		if len(stops) >= gtfsMaxStops {
			return fmt.Errorf("more than %d stops (feed hostile or broken)", gtfsMaxStops)
		}
		code := v[1]
		stops[id] = &gtfsStop{
			id:   id,
			code: code,
			name: v[2],
			lat:  parseFloat(v[3]),
			lng:  parseFloat(v[4]),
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
	var n, kept int
	cols := []string{"trip_id", "stop_sequence", "stop_id"}
	err := forEachCSVRow(zr, fStopTimes, false, cols, func(v []string) error {
		if n++; n&0xFFFF == 0 { // ~ every 65k rows
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		tid := v[0]
		if _, ok := trips[tid]; !ok {
			return nil // not a TLT trip
		}
		if kept++; kept > gtfsMaxStopTimeRows {
			return fmt.Errorf("more than %d TLT stop_time rows (feed hostile or broken)", gtfsMaxStopTimeRows)
		}
		tripStops[tid] = append(tripStops[tid], stopTime{seq: atoi(v[1]), id: v[2]})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("gtfs: parsing stop_times: %w", err)
	}
	return tripStops, nil
}

// buildPatterns collapses trips into distinct directional stop sequences.
// Trips whose service does not run today were already dropped by
// parseGTFSTrips (falling back to all trips when the calendar is stale), so
// every trip here is a candidate.
func (gd *gtfsData) buildPatterns(trips map[string]tripInfo, tripStops map[string][]stopTime) {
	// Each candidate keeps the joined stop list computed for dedupe so the
	// sort below can compare it instead of re-joining O(n log n) times.
	type candidate struct {
		pat    pattern
		joined string
	}
	var cands []candidate
	seen := make(map[string]bool)
	for tid, sts := range tripStops {
		t := trips[tid]
		if len(sts) < 2 {
			continue
		}
		sort.Slice(sts, func(i, j int) bool { return sts[i].seq < sts[j].seq })
		ids := make([]string, len(sts))
		for i := range sts {
			ids[i] = sts[i].id
		}
		joined := strings.Join(ids, ",")
		sig := t.routeID + "|" + joined
		if seen[sig] {
			continue
		}
		seen[sig] = true
		rt := gd.routes[t.routeID]
		cands = append(cands, candidate{
			pat: pattern{
				routeID:   t.routeID,
				shortName: rt.shortName,
				transport: rt.transport,
				headsign:  t.headsign,
				stops:     ids,
			},
			joined: joined,
		})
	}

	// Deterministic order so equal-cost plans resolve identically across runs.
	sort.Slice(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.pat.routeID != b.pat.routeID {
			return a.pat.routeID < b.pat.routeID
		}
		if len(a.pat.stops) != len(b.pat.stops) {
			return len(a.pat.stops) > len(b.pat.stops)
		}
		return a.joined < b.joined
	})
	gd.patterns = make([]pattern, len(cands))
	for i := range cands {
		gd.patterns[i] = cands[i].pat
	}
}

// buildStations groups the stops that patterns visit into stations (by normalized
// name, so transfers between a station's platforms are allowed) and derives the
// per-pattern station index plus the station→patterns adjacency the planner walks.
func (gd *gtfsData) buildStations() {
	gd.stationOf = make(map[string]string, len(gd.stops))
	gd.stationStops = make(map[string][]string, len(gd.stops))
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

	type stationPattern struct {
		key string
		pi  int
	}
	seenStationPattern := make(map[stationPattern]bool)
	for pi := range gd.patterns {
		p := &gd.patterns[pi]
		p.stationIndex = make(map[string]int, len(p.stops))
		// stationKeys mirrors stops so the planner's innermost loop can index
		// a slice instead of hashing a map per stop visited.
		p.stationKeys = make([]string, len(p.stops))
		for i, id := range p.stops {
			key := stationFor(id)
			p.stationKeys[i] = key
			if _, ok := p.stationIndex[key]; !ok {
				p.stationIndex[key] = i
			}
			sk := stationPattern{key: key, pi: pi}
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

// forEachCSVRow opens a member and invokes fn once per data row with the
// trimmed values of the requested columns, in the requested order (absent
// columns yield ""). Column names are resolved against the header once, so
// the per-row work is plain slice indexing — stop_times.txt alone has
// millions of rows, and a map lookup per field there costs real time. The
// vals slice is reused across rows; fn must not retain it. A missing member
// is an error unless optional is set (in which case it is skipped). The
// member's decompressed bytes are capped per gtfsMemberMaxBytes; exceeding
// the cap is an error, not a truncation.
func forEachCSVRow(zr *zip.Reader, name string, optional bool, cols []string, fn func(vals []string) error) error {
	rc, err := openZipMember(zr, name)
	if err != nil {
		if optional {
			return nil
		}
		return err
	}
	defer rc.Close()
	var r io.Reader = rc
	if max, ok := gtfsMemberMaxBytes[name]; ok {
		r = &cappedReader{r: rc, remaining: max, name: name}
	}
	return readCSV(r, cols, fn)
}

// cappedReader errors once more than `remaining` bytes have been read, unlike
// io.LimitReader, whose silent EOF would let an oversize member parse as a
// complete, truncated file. It may read up to one buffer past the cap before
// erroring, which is fine — the point is detection, not a byte-exact bound.
type cappedReader struct {
	r         io.Reader
	remaining int64
	name      string
}

func (c *cappedReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.remaining -= int64(n)
	if c.remaining < 0 {
		return n, fmt.Errorf("gtfs: %s exceeds decompressed size cap", c.name)
	}
	return n, err
}

// readCSV streams a CSV, resolving the requested column names against the
// header once, then calling fn with the trimmed values per record. It
// tolerates ragged rows and reuses both the record and vals buffers.
func readCSV(r io.Reader, cols []string, fn func(vals []string) error) error {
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
	idx := make([]int, len(cols))
	for i := range idx {
		idx[i] = -1
	}
	for j, h := range header {
		h = trimBOM(strings.TrimSpace(h))
		for i, c := range cols {
			if c == h {
				idx[i] = j
			}
		}
	}

	vals := make([]string, len(cols))
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		for i, j := range idx {
			if j >= 0 && j < len(rec) {
				vals[i] = strings.TrimSpace(rec[j])
			} else {
				vals[i] = ""
			}
		}
		if err := fn(vals); err != nil {
			return err
		}
	}
}

// openZipMember returns a reader for the named archive member. It rejects
// members whose names contain path traversal sequences (../) as a defense-
// in-depth measure — archive/zip already sanitizes paths in Go 1.20+, but
// an explicit check is clearer and safer.
func openZipMember(zr *zip.Reader, name string) (io.ReadCloser, error) {
	// Reject path traversal attempts
	clean := filepath.Clean(name)
	if clean != name || strings.Contains(name, "..") {
		return nil, fmt.Errorf("gtfs: member %q contains path traversal", name)
	}
	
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
