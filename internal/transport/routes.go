package transport

import (
	"context"
	"strings"
)

// GTFS feed used for transfer-aware route planning. The transport.tallinn.ee
// routes.txt defines only three lines, so multi-leg planning relies on the Estonia
// unified GTFS feed, which carries every TLT line and trip.
const (
	gtfsURL     = "https://eu-gtfs.remix.com/estonia_unified_gtfs.zip"
	tltAgencyID = "10312960" // "Aktsiaselts Tallinna Linnatransport"
)

// Column indices in a routes.txt route-definition line. All fields we surface sit
// at or before RouteStops, so they are unaffected by the RouteStops delimiter.
const (
	rIdxNum       = 0
	rIdxTransport = 3
	rIdxName      = 10
	rIdxWeekdays  = 11
	rIdxStops     = 13
)

// routeTransports are the Transport values that mark a line as a route definition.
// Lines whose field[3] is not one of these are metadata (#…) or departure-time
// rows and are skipped.
var routeTransports = map[string]bool{
	"bus": true, "trol": true, "tram": true,
	"regionalbus": true, "commercialbus": true, "nightbus": true,
}

// weekdayNames maps a weekday digit (1=Mon … 7=Sun) to its short name.
var weekdayNames = [8]string{"", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

// Route is one directional route variant from routes.txt.
type Route struct {
	Num       string      `json:"route_num"`
	Transport string      `json:"transport"`
	Name      string      `json:"route_name"`         // direction/headsign
	Weekdays  string      `json:"weekdays,omitempty"` // digits 1-7
	Stops     []RouteStop `json:"stops"`
}

// RouteStop is one stop reference within a route, in travel order.
type RouteStop struct {
	ID      string `json:"id"`
	Express bool   `json:"express,omitempty"` // "e"-prefixed express stop
}

// Routes returns the parsed routes database, fetching and caching it on first call.
func (c *Client) Routes(ctx context.Context) ([]Route, error) {
	c.routesOnce.Do(func() {
		data, err := c.getStatic(ctx, pathRoutes, cacheNameRoutes)
		if err != nil {
			c.routesErr = err
			return
		}
		c.routes = parseRoutes(data)
	})
	return c.routes, c.routesErr
}

// parseRoutes parses routes.txt. It strips the BOM, skips "#" metadata and the
// departure-time rows that follow each route, and keeps only route definitions.
func parseRoutes(data []byte) []Route {
	var routes []Route
	for _, ln := range splitLines(data) {
		if strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Split(ln, ";")
		if len(f) <= rIdxStops {
			continue // too short to be a route definition
		}
		transport := strings.ToLower(field(f, rIdxTransport))
		if !routeTransports[transport] {
			continue // a departure-time row (field 3 is numeric), not a route
		}
		routes = append(routes, Route{
			Num:       field(f, rIdxNum),
			Transport: transport,
			Name:      field(f, rIdxName),
			Weekdays:  field(f, rIdxWeekdays),
			Stops:     parseRouteStops(f),
		})
	}
	return routes
}

// parseRouteStops extracts the ordered stop list from a route line's RouteStops
// field. Canonically that is a single comma-separated field (index 13); if the
// line has more than the 16 documented columns the list was ";"-delimited instead,
// spanning the middle fields (the last two columns are platforms + metadata). The
// splitter accepts either delimiter, and an "e" prefix marks an express stop.
func parseRouteStops(f []string) []RouteStop {
	if len(f) <= rIdxStops {
		return nil
	}
	raw := f[rIdxStops]
	if len(f) > 16 {
		raw = strings.Join(f[rIdxStops:len(f)-2], ";")
	}

	var out []RouteStop
	for _, tok := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' }) {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		express := false
		if len(tok) > 1 && (tok[0] == 'e' || tok[0] == 'E') {
			express, tok = true, tok[1:]
		}
		out = append(out, RouteStop{ID: tok, Express: express})
	}
	return out
}

// --- route planning (subcommand: route) ---

// StopRef pairs a stop ID with its resolved name (when known).
type StopRef struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Leg is one ride within a journey: board a route at one stop and alight later on
// the same route. A direct journey has one leg; each transfer adds a leg.
type Leg struct {
	RouteNum     string    `json:"route_num"`
	Transport    string    `json:"transport"`
	Direction    string    `json:"direction"`
	Board        StopRef   `json:"board"`
	Alight       StopRef   `json:"alight"`
	Intermediate []StopRef `json:"intermediate_stops"`
	Hops         int       `json:"hops"` // stops travelled from board to alight
}

// RoutePlan is the result of an A→B search: a single journey made of one or more
// legs. Source records which data produced it — "gtfs" (transfer-aware) or "legacy"
// (the direct-only routes.txt fallback).
type RoutePlan struct {
	Source    string `json:"source"`
	FromQuery string `json:"from_query"`
	ToQuery   string `json:"to_query"`
	FromStops []Stop `json:"from_stops"`
	ToStops   []Stop `json:"to_stops"`
	Legs      []Leg  `json:"legs"`
	Transfers int    `json:"transfers"` // 0 = direct, 1 = one transfer, …
}

// PlanRoute finds an A→B journey. It plans over the GTFS feed first (supporting up
// to maxTransfers transfers) and falls back to the direct-only routes.txt data if
// the GTFS feed can't be loaded.
func (c *Client) PlanRoute(ctx context.Context, from, to string, maxTransfers int) (*RoutePlan, error) {
	stops, err := c.Stops(ctx)
	if err != nil {
		return nil, err
	}
	fromStops := matchStops(stops, from)
	toStops := matchStops(stops, to)
	plan := &RoutePlan{FromQuery: from, ToQuery: to, FromStops: fromStops, ToStops: toStops}
	if len(fromStops) == 0 || len(toStops) == 0 {
		return plan, nil
	}

	if legs, err := c.planRoutesGTFS(ctx, fromStops, toStops, maxTransfers); err == nil {
		plan.Source = "gtfs"
		plan.Legs = legs
		if len(legs) > 0 {
			plan.Transfers = len(legs) - 1
		}
		return plan, nil
	} else {
		c.notice("GTFS route planning unavailable (%v); using legacy routes.txt", err)
	}

	routes, err := c.Routes(ctx)
	if err != nil {
		return nil, err
	}
	plan.Source = "legacy"
	if best := bestDirectLeg(planRoutes(routes, idSet(fromStops), idSet(toStops), c.stopsByID)); best != nil {
		plan.Legs = []Leg{*best}
	}
	return plan, nil
}

// planRoutesGTFS plans a transfer-aware journey using the GTFS route graph.
func (c *Client) planRoutesGTFS(ctx context.Context, fromStops, toStops []Stop, maxTransfers int) ([]Leg, error) {
	gd, err := c.gtfsData(ctx)
	if err != nil {
		return nil, err
	}
	origin := gd.stationsFor(fromStops)
	dest := gd.stationsFor(toStops)
	return gd.toLegs(gd.plan(origin, dest, maxTransfers), c.stopsByID), nil
}

// planRoutes returns one leg per route that visits a from-stop and then, later in
// the same direction, a to-stop. Legs are deduped by route/direction/endpoints. It
// remains the direct-only fallback when the GTFS feed is unavailable.
func planRoutes(routes []Route, fromIDs, toIDs map[string]bool, byID map[string]Stop) []Leg {
	var legs []Leg
	seen := make(map[string]bool)
	for _, r := range routes {
		fi, board := indexOfAny(r.Stops, fromIDs, 0)
		if fi < 0 {
			continue
		}
		ti, alight := indexOfAny(r.Stops, toIDs, fi+1)
		if ti < 0 {
			continue
		}
		key := r.Num + "|" + r.Transport + "|" + r.Name + "|" + board + "|" + alight
		if seen[key] {
			continue
		}
		seen[key] = true

		var between []StopRef
		for _, rs := range r.Stops[fi+1 : ti] {
			between = append(between, refFor(byID, rs.ID))
		}
		legs = append(legs, Leg{
			RouteNum:     r.Num,
			Transport:    r.Transport,
			Direction:    r.Name,
			Board:        refFor(byID, board),
			Alight:       refFor(byID, alight),
			Intermediate: between,
			Hops:         ti - fi,
		})
	}
	return legs
}

// bestDirectLeg picks the shortest (fewest-stop) direct leg from the fallback
// planner's candidates, so the legacy path yields one journey like the GTFS path.
func bestDirectLeg(legs []Leg) *Leg {
	var best *Leg
	for i := range legs {
		if best == nil || legs[i].Hops < best.Hops {
			best = &legs[i]
		}
	}
	return best
}

// indexOfAny returns the first index >= start whose stop ID is in ids, and that ID.
func indexOfAny(stops []RouteStop, ids map[string]bool, start int) (int, string) {
	for i := start; i < len(stops); i++ {
		if ids[stops[i].ID] {
			return i, stops[i].ID
		}
	}
	return -1, ""
}

// refFor resolves a stop ID to a StopRef, attaching the name when the stop is known.
func refFor(byID map[string]Stop, id string) StopRef {
	ref := StopRef{ID: id}
	if s, ok := byID[id]; ok {
		ref.Name = s.Name
	}
	return ref
}

// --- line info (subcommand: line_info) ---

// LineDirection is one direction of a line: its stops in order and the union of
// weekdays it operates (weekday-specific variants are merged).
type LineDirection struct {
	Transport    string    `json:"transport"`
	Direction    string    `json:"direction"`
	Weekdays     string    `json:"weekdays,omitempty"`
	WeekdayNames string    `json:"weekday_names,omitempty"`
	Stops        []StopRef `json:"stops"`
}

// LineInfo describes a line: every matching direction with its stops and schedule.
type LineInfo struct {
	Line       string          `json:"line"`
	Transport  string          `json:"transport,omitempty"`
	Directions []LineDirection `json:"directions"`
}

// LineInfo returns the directions of the given line, optionally filtered by
// transport type (empty matches all types). The two static files are
// independent, so they are fetched concurrently — both are sync.Once-cached
// on the Client, making the second accessors below free.
func (c *Client) LineInfo(ctx context.Context, line, transport string) (*LineInfo, error) {
	stopsErr := make(chan error, 1)
	go func() {
		_, err := c.Stops(ctx)
		stopsErr <- err
	}()
	routes, err := c.Routes(ctx)
	if serr := <-stopsErr; err == nil {
		err = serr
	}
	if err != nil {
		return nil, err
	}
	return &LineInfo{
		Line:       line,
		Transport:  transport,
		Directions: lineDirections(routes, line, transport, c.stopsByID),
	}, nil
}

// lineDirections groups matching route variants by transport+direction+stop
// sequence, merging the weekdays each variant runs so one direction lists all of
// its operating days once.
func lineDirections(routes []Route, line, transport string, byID map[string]Stop) []LineDirection {
	line = strings.TrimSpace(line)
	transport = strings.TrimSpace(transport)

	type gkey struct{ transport, direction, sig string }
	var order []gkey
	groups := make(map[gkey]*LineDirection)
	wsets := make(map[gkey]map[rune]bool)

	for _, r := range routes {
		if !strings.EqualFold(r.Num, line) {
			continue
		}
		if transport != "" && !strings.EqualFold(r.Transport, transport) {
			continue
		}
		k := gkey{transport: r.Transport, direction: r.Name, sig: stopSignature(r.Stops)}
		if _, ok := groups[k]; !ok {
			stops := make([]StopRef, 0, len(r.Stops))
			for _, rs := range r.Stops {
				stops = append(stops, refFor(byID, rs.ID))
			}
			groups[k] = &LineDirection{Transport: r.Transport, Direction: r.Name, Stops: stops}
			wsets[k] = make(map[rune]bool)
			order = append(order, k)
		}
		for _, d := range r.Weekdays {
			if d >= '1' && d <= '7' {
				wsets[k][d] = true
			}
		}
	}

	out := make([]LineDirection, 0, len(order))
	for _, k := range order {
		g := groups[k]
		g.Weekdays = weekdayDigits(wsets[k])
		g.WeekdayNames = formatWeekdays(g.Weekdays)
		out = append(out, *g)
	}
	return out
}

// stopSignature is a stable key for a stop sequence, used to merge identical
// weekday variants of the same direction.
func stopSignature(stops []RouteStop) string {
	ids := make([]string, len(stops))
	for i, s := range stops {
		ids[i] = s.ID
	}
	return strings.Join(ids, ",")
}

// weekdayDigits renders a set of weekday runes as ordered digits, e.g. "12345".
func weekdayDigits(set map[rune]bool) string {
	var b strings.Builder
	for d := '1'; d <= '7'; d++ {
		if set[d] {
			b.WriteRune(d)
		}
	}
	return b.String()
}

// formatWeekdays renders weekday digits as short names, e.g. "Mon Tue Wed Thu Fri".
func formatWeekdays(digits string) string {
	var names []string
	for _, d := range digits {
		if d >= '1' && d <= '7' {
			names = append(names, weekdayNames[d-'0'])
		}
	}
	return strings.Join(names, " ")
}
