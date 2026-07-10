package transport

// gtfscache.go persists the parsed GTFS route graph next to the zip cache.
// The zip itself is cached for a day, but a CLI process lives for a single
// command, so without this every `route` invocation re-inflates and re-scans
// ~250MB of stop_times.txt (~1.5s of CPU) to rebuild a graph that changes
// once a day. The cached graph is a few MB and loads in tens of ms.
//
// The cache is keyed by the archive's size+mtime, the service day (patterns
// depend on which services run "today"), and a schema version. Any mismatch
// or decode error falls back to a full parse, which then rewrites the cache.

import (
	"encoding/gob"
	"os"
	"path/filepath"
)

const (
	graphCacheName = "gtfs_graph.gob"
	// graphCacheVersion invalidates cached graphs when the encoded shape or
	// the parse semantics change. Bump it whenever gobGraph or the GTFS
	// filtering logic changes.
	graphCacheVersion = 1
)

// graphKey identifies the inputs a cached graph was derived from.
type graphKey struct {
	Version    int
	ZipSize    int64
	ZipModTime int64  // mtime in UnixNano
	ServiceDay string // yyyymmdd per nowFunc
}

// gobGraph mirrors the parsed feed with exported fields for encoding/gob.
// The station derivations (stationOf, stationStops, stationToPatterns and the
// per-pattern index/keys) are rebuilt by buildStations on load: they are
// cheap relative to the CSV scan, and leaving them out keeps the file small.
type gobGraph struct {
	Key       graphKey
	Routes    map[string]gobRoute
	Stops     map[string]gobStop
	CodeIndex map[string][]string
	Patterns  []gobPattern
}

type gobRoute struct {
	ID        string
	ShortName string
	LongName  string
	Transport string
	RouteType int
}

type gobStop struct {
	ID   string
	Code string
	Name string
	Lat  float64
	Lng  float64
}

type gobPattern struct {
	RouteID   string
	ShortName string
	Transport string
	Headsign  string
	Stops     []string
}

// graphKeyFor derives the cache key for the archive at zipPath.
func graphKeyFor(zipPath string) (graphKey, error) {
	fi, err := os.Stat(zipPath)
	if err != nil {
		return graphKey{}, err
	}
	return graphKey{
		Version:    graphCacheVersion,
		ZipSize:    fi.Size(),
		ZipModTime: fi.ModTime().UnixNano(),
		ServiceDay: nowFunc().Format("20060102"),
	}, nil
}

// loadGraphCache returns the cached graph when it matches key, else nil.
// All failure modes (missing file, stale key, decode error) mean "parse the
// zip instead", so none of them is worth surfacing.
func loadGraphCache(path string, key graphKey) *gtfsData {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var g gobGraph
	if err := gob.NewDecoder(f).Decode(&g); err != nil {
		return nil
	}
	if g.Key != key {
		return nil
	}
	return g.toGTFSData()
}

func (g *gobGraph) toGTFSData() *gtfsData {
	gd := &gtfsData{
		routes:    make(map[string]*gtfsRoute, len(g.Routes)),
		stops:     make(map[string]*gtfsStop, len(g.Stops)),
		codeIndex: g.CodeIndex,
	}
	for id, r := range g.Routes {
		gd.routes[id] = &gtfsRoute{
			id:        r.ID,
			shortName: r.ShortName,
			longName:  r.LongName,
			transport: r.Transport,
			routeType: r.RouteType,
		}
	}
	for id, s := range g.Stops {
		gd.stops[id] = &gtfsStop{id: s.ID, code: s.Code, name: s.Name, lat: s.Lat, lng: s.Lng}
	}
	gd.patterns = make([]pattern, len(g.Patterns))
	for i, p := range g.Patterns {
		gd.patterns[i] = pattern{
			routeID:   p.RouteID,
			shortName: p.ShortName,
			transport: p.Transport,
			headsign:  p.Headsign,
			stops:     p.Stops,
		}
	}
	gd.buildStations()
	return gd
}

// saveGraphCache atomically writes the graph for key. Failures leave the old
// cache (if any) intact; the caller treats them as non-fatal.
func saveGraphCache(path string, key graphKey, gd *gtfsData) error {
	g := gobGraph{
		Key:       key,
		Routes:    make(map[string]gobRoute, len(gd.routes)),
		Stops:     make(map[string]gobStop, len(gd.stops)),
		CodeIndex: gd.codeIndex,
		Patterns:  make([]gobPattern, len(gd.patterns)),
	}
	for id, r := range gd.routes {
		g.Routes[id] = gobRoute{
			ID:        r.id,
			ShortName: r.shortName,
			LongName:  r.longName,
			Transport: r.transport,
			RouteType: r.routeType,
		}
	}
	for id, s := range gd.stops {
		g.Stops[id] = gobStop{ID: s.id, Code: s.code, Name: s.name, Lat: s.lat, Lng: s.lng}
	}
	for i := range gd.patterns {
		p := &gd.patterns[i]
		g.Patterns[i] = gobPattern{
			RouteID:   p.routeID,
			ShortName: p.shortName,
			Transport: p.transport,
			Headsign:  p.headsign,
			Stops:     p.stops,
		}
	}

	f, err := os.CreateTemp(filepath.Dir(path), graphCacheName+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	encErr := gob.NewEncoder(f).Encode(&g)
	closeErr := f.Close()
	if encErr == nil {
		encErr = closeErr
	}
	if encErr != nil {
		os.Remove(tmp)
		return encErr
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
