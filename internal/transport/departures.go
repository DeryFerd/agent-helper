package transport

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// departTransports are the transport values used in the SIRI departures feed.
var departTransports = map[string]bool{"bus": true, "trol": true, "tram": true}

// Departure is one row from the SIRI stop-departures feed. Times are seconds from
// midnight (local), matching the feed's server time.
type Departure struct {
	Transport   string
	RouteNum    string
	Expected    int
	Scheduled   int
	Destination string
	LowFloor    bool
}

// StopDepartures is the parsed SIRI feed for one stop.
type StopDepartures struct {
	SiriID     string
	ServerTime int // seconds from midnight
	Departures []Departure
}

// DepartureView is the rendered, filtered result for the stop_departures command.
type DepartureView struct {
	Query         string          `json:"query"`
	Stop          Stop            `json:"stop"`
	ServerTime    string          `json:"server_time,omitempty"`    // feed "now", HH:MM
	ReferenceTime string          `json:"reference_time,omitempty"` // now or --time, HH:MM
	Departures    []DepartureItem `json:"departures"`
}

// DepartureItem is one upcoming departure, formatted for display.
type DepartureItem struct {
	RouteNum    string `json:"route_num"`
	Transport   string `json:"transport"`
	Expected    string `json:"expected"` // HH:MM
	In          string `json:"in"`       // relative, e.g. "3 min"
	Destination string `json:"destination"`
	LowFloor    bool   `json:"low_floor"`
}

// StopDepartures resolves a stop by name, queries its SIRI feed, and returns the
// next `next` upcoming departures relative to the feed's time (or timeOverride).
func (c *Client) StopDepartures(ctx context.Context, query, timeOverride string, next int) (*DepartureView, error) {
	stops, err := c.Stops(ctx)
	if err != nil {
		return nil, err
	}

	matches := matchStops(stops, query)
	view := &DepartureView{Query: query}
	chosen, fellBack, ok := chooseDepartureStop(matches, stops)
	if !ok {
		return view, nil // no matching stop with a usable SIRI id
	}
	if len(matches) > 1 {
		c.notice("note: %d stops match %q; showing departures for %q\n", len(matches), query, chosen.Name)
	}
	if fellBack {
		c.notice("note: no SIRI id for %q; using nearby stop %q\n", query, chosen.Name)
	}
	view.Stop = chosen

	raw, err := c.fetchDepartures(ctx, chosen.SiriID)
	if err != nil {
		return nil, err
	}

	now := raw.ServerTime
	if timeOverride != "" {
		if secs, ok := parseClock(timeOverride); ok {
			now = secs
		}
	}
	view.ServerTime = secondsToClock(raw.ServerTime)
	view.ReferenceTime = secondsToClock(now)

	upcoming := make([]Departure, 0, len(raw.Departures))
	for _, d := range raw.Departures {
		if d.Expected >= now {
			upcoming = append(upcoming, d)
		}
	}
	sort.SliceStable(upcoming, func(i, j int) bool { return upcoming[i].Expected < upcoming[j].Expected })
	if next > 0 && len(upcoming) > next {
		upcoming = upcoming[:next]
	}

	for _, d := range upcoming {
		view.Departures = append(view.Departures, DepartureItem{
			RouteNum:    d.RouteNum,
			Transport:   d.Transport,
			Expected:    secondsToClock(d.Expected),
			In:          relativeTime(d.Expected, now),
			Destination: d.Destination,
			LowFloor:    d.LowFloor,
		})
	}
	return view, nil
}

// fetchDepartures queries the (uncached, real-time) SIRI departures endpoint.
func (c *Client) fetchDepartures(ctx context.Context, siriID string) (*StopDepartures, error) {
	data, err := c.get(ctx, pathDepartures+url.QueryEscape(siriID))
	if err != nil {
		return nil, err
	}
	d := parseDepartures(data)
	return &d, nil
}

// parseDepartures parses the comma-separated SIRI feed. The first line is
// "stop,<siriId>,<serverTime>"; the rest are departure rows keyed by transport.
func parseDepartures(data []byte) StopDepartures {
	var d StopDepartures
	for _, ln := range splitLines(data) {
		f := strings.Split(ln, ",")
		if strings.EqualFold(field(f, 0), "stop") {
			d.SiriID = field(f, 1)
			d.ServerTime = atoi(field(f, 2))
			continue
		}
		if len(f) < 5 || !departTransports[strings.ToLower(field(f, 0))] {
			continue
		}
		d.Departures = append(d.Departures, Departure{
			Transport:   strings.ToLower(field(f, 0)),
			RouteNum:    field(f, 1),
			Expected:    atoi(field(f, 2)),
			Scheduled:   atoi(field(f, 3)),
			Destination: field(f, 4),
			LowFloor:    truthyID(field(f, 5)),
		})
	}
	return d
}

// truthyID reports whether a low-floor vehicle id indicates a low-floor vehicle.
func truthyID(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && s != "0"
}

// secondsToClock formats seconds-from-midnight as HH:MM, wrapping past-midnight
// values (e.g. 25:10 → 01:10) onto a 24-hour clock.
func secondsToClock(s int) string {
	if s < 0 {
		s = 0
	}
	h := (s / 3600) % 24
	m := (s % 3600) / 60
	return fmt.Sprintf("%02d:%02d", h, m)
}

// relativeTime renders how far expected is from now: "due" within 30s, "<1 min"
// under a minute, otherwise whole minutes.
func relativeTime(expected, now int) string {
	diff := expected - now
	if diff <= 30 {
		return "due"
	}
	if m := diff / 60; m > 0 {
		return fmt.Sprintf("%d min", m)
	}
	return "<1 min"
}

// parseClock parses "HH:MM" into seconds-from-midnight. Hours may exceed 24 to
// express post-midnight service. Reports ok=false on malformed input.
func parseClock(s string) (int, bool) {
	s = strings.TrimSpace(s)
	h, m, ok := strings.Cut(s, ":")
	if !ok {
		return 0, false
	}
	hh, err1 := strconv.Atoi(strings.TrimSpace(h))
	mm, err2 := strconv.Atoi(strings.TrimSpace(m))
	if err1 != nil || err2 != nil || hh < 0 || hh > 47 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*3600 + mm*60, true
}
