package transport

// planner.go finds a transfer-aware A→B journey over the GTFS route graph built in
// gtfs.go. It runs a route-based (pattern-based) breadth-first search: each "hop" of
// the search boards one pattern and rides it forward, so the number of search levels
// equals the number of legs, and the first level that reaches the destination yields
// a journey with the fewest transfers.

import "sort"

// planLeg is one ride found by the search: ride pattern[pattern] from stop index
// board to stop index alight (board < alight).
type planLeg struct {
	pattern int
	board   int
	alight  int
}

// plan searches for the fewest-transfer journey from any origin station to any
// destination station within maxTransfers. It returns the ride legs, or nil when no
// journey is found. Among journeys with the fewest legs it prefers the fewest total
// stops travelled.
func (gd *gtfsData) plan(origin, dest map[string]bool, maxTransfers int) []planLeg {
	if len(origin) == 0 || len(dest) == 0 {
		return nil
	}
	if maxTransfers < 0 {
		maxTransfers = 0
	}
	maxLegs := maxTransfers + 1

	// A frontier item is a station reached, with the legs taken to get there.
	type item struct {
		station string
		legs    []planLeg
	}
	visited := make(map[string]bool)
	var frontier []item
	for _, st := range sortedKeys(origin) {
		if !visited[st] {
			visited[st] = true
			frontier = append(frontier, item{station: st})
		}
	}

	for level := 1; level <= maxLegs && len(frontier) > 0; level++ {
		var best []planLeg
		var next []item
		for _, it := range frontier {
			for _, pi := range gd.stationToPatterns[it.station] {
				if usesPattern(it.legs, pi) {
					continue // don't ride the same pattern twice
				}
				p := &gd.patterns[pi]
				board, ok := p.stationIndex[it.station]
				if !ok {
					continue
				}
				for j := board + 1; j < len(p.stops); j++ {
					u := gd.stationOf[p.stops[j]]
					leg := planLeg{pattern: pi, board: board, alight: j}
					if dest[u] {
						cand := appendLeg(it.legs, leg)
						if best == nil || totalHops(cand) < totalHops(best) {
							best = cand
						}
						continue
					}
					if !visited[u] {
						visited[u] = true
						next = append(next, item{station: u, legs: appendLeg(it.legs, leg)})
					}
				}
			}
		}
		if best != nil {
			return best // BFS: this is a fewest-legs (fewest-transfers) journey
		}
		frontier = next
	}
	return nil
}

// stationsFor maps matched TLT stops to origin/destination station keys, linking via
// stop name and via stop_code (TLT ID) → GTFS stop_id, so either feed's naming works.
func (gd *gtfsData) stationsFor(stops []Stop) map[string]bool {
	out := make(map[string]bool)
	for _, s := range stops {
		if key := stationKey(s.Name); key != "" {
			if _, ok := gd.stationStops[key]; ok {
				out[key] = true
			}
		}
		ids := append([]string{s.ID}, s.Related...)
		for _, code := range ids {
			for _, gid := range gd.codeIndex[code] {
				if key, ok := gd.stationOf[gid]; ok {
					out[key] = true
				}
			}
		}
	}
	return out
}

// toLegs turns internal ride legs into public Legs, resolving stop names (preferring
// the richer TLT stops.txt name when the stop_code links to it).
func (gd *gtfsData) toLegs(pls []planLeg, tlt map[string]Stop) []Leg {
	var legs []Leg
	for _, pl := range pls {
		p := &gd.patterns[pl.pattern]
		var between []StopRef
		for _, id := range p.stops[pl.board+1 : pl.alight] {
			between = append(between, gd.stopRef(id, tlt))
		}
		legs = append(legs, Leg{
			RouteNum:     p.shortName,
			Transport:    p.transport,
			Direction:    p.headsign,
			Board:        gd.stopRef(p.stops[pl.board], tlt),
			Alight:       gd.stopRef(p.stops[pl.alight], tlt),
			Intermediate: between,
			Hops:         pl.alight - pl.board,
		})
	}
	return legs
}

// stopRef resolves a GTFS stop_id to a StopRef. It reports the TLT stop_code as the
// id (matching the rest of the module's IDs) and prefers the TLT stop name.
func (gd *gtfsData) stopRef(gid string, tlt map[string]Stop) StopRef {
	ref := StopRef{ID: gid}
	s := gd.stops[gid]
	if s == nil {
		return ref
	}
	ref.Name = s.name
	if s.code != "" {
		ref.ID = s.code
		if t, ok := tlt[s.code]; ok && t.Name != "" {
			ref.Name = t.Name
		}
	}
	return ref
}

// --- small helpers ---

// appendLeg returns a fresh slice of ls with leg appended, so sibling branches in
// the search never share (and mutate) the same backing array.
func appendLeg(ls []planLeg, leg planLeg) []planLeg {
	out := make([]planLeg, len(ls)+1)
	copy(out, ls)
	out[len(ls)] = leg
	return out
}

// usesPattern reports whether any leg already rides pattern p.
func usesPattern(ls []planLeg, p int) bool {
	for _, l := range ls {
		if l.pattern == p {
			return true
		}
	}
	return false
}

// totalHops sums the stops travelled across all legs, the tie-breaker between
// journeys with the same number of legs.
func totalHops(ls []planLeg) int {
	sum := 0
	for _, l := range ls {
		sum += l.alight - l.board
	}
	return sum
}

// sortedKeys returns a set's keys in stable order, so the search is deterministic.
func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
