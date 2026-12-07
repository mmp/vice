// aviation/trafficroutes.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
)

// TrafficRoutes says how published traffic between an airport and specific
// other airports is routed, keyed by the other airport's ICAO code.
type TrafficRoutes struct {
	Departures map[ICAOAirportCode]TrafficRouteSet `json:"departures"`
	Arrivals   map[ICAOAirportCode]TrafficRouteSet `json:"arrivals"`
}

// TrafficRoute is one route and the aircraft classes it applies to.
type TrafficRoute struct {
	Route    string        `json:"route"`
	Aircraft AircraftClass `json:"aircraft,omitempty"`
}

// TrafficRouteSet is the routes for one city pair; a bare JSON string is
// shorthand for a single route open to all aircraft.
type TrafficRouteSet []TrafficRoute

func (ts *TrafficRouteSet) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var route string
		if err := json.Unmarshal(b, &route); err != nil {
			return err
		}
		*ts = TrafficRouteSet{TrafficRoute{Route: route}}
		return nil
	}
	var routes []TrafficRoute
	if err := json.Unmarshal(b, &routes); err != nil {
		return err
	}
	*ts = routes
	return nil
}

// Routes returns the routes the given aircraft type may fly, in listed order.
func (ts TrafficRouteSet) Routes(db Database, acType string) []string {
	var routes []string
	for _, r := range ts {
		if r.Aircraft.Matches(db, acType) {
			routes = append(routes, r.Route)
		}
	}
	return routes
}

///////////////////////////////////////////////////////////////////////////

// ScrapedRoute is one way a city pair has recently been flown, taken from
// recently filed flight plans by cmd/scraperoutes. Rather than every route
// filed, a pair keeps one for each common way of leaving its origin and each
// common way of arriving at its destination, the most typical of the routes
// filed that way, and what is recorded with it was seen of all of them.
type ScrapedRoute struct {
	Route string `json:"route"`
	// Count is how many times the route's way of leaving, or of arriving,
	// was filed over the sampled period: whichever it stands for more of.
	Count int `json:"count"`
	// Aircraft is the classes observed flying the route; zero means no one
	// looked.
	Aircraft AircraftClass `json:"aircraft,omitempty"`
	// MinAltitude and MaxAltitude bound the filed cruise altitudes, in feet.
	MinAltitude int `json:"min_altitude,omitempty"`
	MaxAltitude int `json:"max_altitude,omitempty"`
	// Hours is the local hours of day the route has been observed filed at:
	// noise abatement runs some routes only at night.
	Hours HourRanges `json:"hours,omitempty"`
}

// ScrapedRouteSet is everything the scraper knows about one city pair. An
// entry with no routes still records that the pair was looked up, so that it
// isn't fetched again until it goes stale.
type ScrapedRouteSet struct {
	// Updated is the YYYY-MM-DD day the pair was last fetched, which is what
	// cmd/scraperoutes judges staleness by.
	Updated string         `json:"updated"`
	Routes  []ScrapedRoute `json:"routes,omitempty"`
}

// ScrapedRoutesPath is where the scraped route database lives in the
// resources, keyed by "KSFO-KPDX"-style directed city pairs.
const ScrapedRoutesPath = "scraped-routes.json"

// ReadScrapedRoutes parses the scraped route database, or returns an empty
// map if none has been written yet.
func ReadScrapedRoutes(resources fs.StatFS) (map[string]ScrapedRouteSet, error) {
	sets := make(map[string]ScrapedRouteSet)
	if _, err := resources.Stat(ScrapedRoutesPath); err != nil {
		return sets, nil
	}
	b, err := fs.ReadFile(resources, ScrapedRoutesPath)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &sets); err != nil {
		return nil, fmt.Errorf("%s: %w", ScrapedRoutesPath, err)
	}
	return sets, nil
}

// HourRanges is a set of hours of the day, held as a bit per hour and encoded
// in JSON as ranges like "6-9,22-23".
type HourRanges uint32

// Contains reports whether the hour is in the set.
func (h HourRanges) Contains(hour int) bool {
	return h&(1<<(((hour%24)+24)%24)) != 0
}

// Add puts the hour in the set.
func (h *HourRanges) Add(hour int) {
	*h |= 1 << (((hour % 24) + 24) % 24)
}

func (h HourRanges) String() string {
	var ranges []string
	for hour := 0; hour < 24; {
		if !h.Contains(hour) {
			hour++
			continue
		}
		end := hour
		for end+1 < 24 && h.Contains(end+1) {
			end++
		}
		if end == hour {
			ranges = append(ranges, strconv.Itoa(hour))
		} else {
			ranges = append(ranges, fmt.Sprintf("%d-%d", hour, end))
		}
		hour = end + 1
	}
	return strings.Join(ranges, ",")
}

func (h HourRanges) MarshalJSON() ([]byte, error) {
	return json.Marshal(h.String())
}

func (h *HourRanges) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}

	*h = 0
	if s == "" {
		return nil
	}
	for r := range strings.SplitSeq(s, ",") {
		first, last, isRange := strings.Cut(r, "-")
		start, err := strconv.Atoi(first)
		if err != nil {
			return fmt.Errorf("%q: %w", r, err)
		}
		end := start
		if isRange {
			if end, err = strconv.Atoi(last); err != nil {
				return fmt.Errorf("%q: %w", r, err)
			}
		}
		if start < 0 || end > 23 || start > end {
			return fmt.Errorf("%q: hours must run from 0 to 23", r)
		}
		for hour := start; hour <= end; hour++ {
			h.Add(hour)
		}
	}
	return nil
}
