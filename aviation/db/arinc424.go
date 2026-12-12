// aviation/db/arinc424.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package db

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

const ARINC424LineLength = 134 // 132 chars + \r + \n

func empty(s []byte) bool {
	return util.SeqContainsAllFunc(slices.Values(s), func(b byte) bool { return b == ' ' })
}

func parseInt(s []byte) int {
	if v, err := strconv.Atoi(string(s)); err != nil {
		panic(err)
	} else {
		return v
	}
}

func parseAltitude(s []byte) int {
	if len(s) > 2 && string(s[:2]) == "FL" {
		return 100 * parseInt(s[2:])
	}
	return parseInt(s)
}

// parseStationDeclination parses a VHF navaid's station declination (5.66):
// the angle between true north and its zero degree radial when it was last
// site checked. The result is in the sim's magnetic variation convention,
// positive west. A station oriented to grid north ('G') has no usable
// declination.
func parseStationDeclination(s []byte) (float32, bool) {
	switch s[0] {
	case 'E':
		return -float32(parseInt(s[1:])) / 10, true
	case 'W':
		return float32(parseInt(s[1:])) / 10, true
	case 'T': // oriented to true north
		return 0, true
	default:
		return 0, false
	}
}

// parseMagneticCourse converts a course given in tenths of a degree to whole
// degrees. Waypoint.Heading uses 0 to mean "unset", so a course that rounds
// down to zero is recorded as 360.
func parseMagneticCourse(s []byte) int16 {
	if hdg := int16((parseInt(s) + 5) / 10); hdg != 0 {
		return hdg
	}
	return 360
}

func parseLLDigits(d, m, s []byte) float32 {
	return float32(parseInt(d)) + float32(parseInt(m))/60 + float32(parseInt(s))/100/3600
}

// isCNF reports whether a waypoint record is of a computer navigation fix:
// the FAA CIFP marks one with "(CNF)" in the waypoint name (columns 99-123).
func isCNF(line []byte) bool {
	return len(line) >= 123 && bytes.Contains(line[98:123], []byte("(CNF)"))
}

func parseLatLong(lat, long []byte) math.Point2LL {
	var p math.Point2LL

	p[1] = parseLLDigits(lat[1:3], lat[3:5], lat[5:])
	p[0] = parseLLDigits(long[1:4], long[4:6], long[6:])

	if lat[0] == 'S' {
		p[1] = -p[1]
	}
	if long[0] == 'W' {
		p[0] = -p[0]
	}
	return p
}

func printColumnHeader() {
	for range ARINC424LineLength / 10 {
		fmt.Printf("         |")
	}
	fmt.Printf("\n")
}

type ARINC424Result struct {
	Airports      map[av.ICAOAirportCode]Airport
	Navaids       map[string]Navaid
	Fixes         map[string]Fix
	Airways       map[string][]av.Airway
	EnrouteHolds  map[string][]av.Hold
	TerminalHolds map[av.ICAOAirportCode]map[string][]av.Hold

	// Class B and C airspace, keyed by the airspace's name, and Class D
	// airspace, keyed by its airport: several airports share a city name.
	BravoAirspace   map[string][]av.AirspaceVolume
	CharlieAirspace map[string][]av.AirspaceVolume
	DeltaAirspace   map[av.ICAOAirportCode][]av.AirspaceVolume

	SpecialUseAirspace []SpecialUseAirspace
}

func ParseARINC424(r io.Reader) ARINC424Result {
	displacedThresholds := make(map[av.ICAOAirportCode]map[av.RunwayID]float32) // airport -> runway -> nm
	// An airport's localizers follow its approaches in the file, so approaches
	// are matched with their localizers once it has all been read.
	approachLocalizers := make(map[av.ICAOAirportCode]map[string]string) // airport -> approach -> localizer id
	localizers := make(map[av.ICAOAirportCode]map[string]math.Point2LL)  // airport -> localizer id -> antenna
	start := time.Now()

	result := ARINC424Result{
		Airports:        make(map[av.ICAOAirportCode]Airport),
		Navaids:         make(map[string]Navaid),
		Fixes:           make(map[string]Fix),
		Airways:         make(map[string][]av.Airway),
		EnrouteHolds:    make(map[string][]av.Hold),
		TerminalHolds:   make(map[av.ICAOAirportCode]map[string][]av.Hold),
		BravoAirspace:   make(map[string][]av.AirspaceVolume),
		CharlieAirspace: make(map[string][]av.AirspaceVolume),
		DeltaAirspace:   make(map[av.ICAOAirportCode][]av.AirspaceVolume),
	}
	airwayWIP := make(map[string]av.AirwayFix)
	var airspaceRecs [][]byte

	// The terminal NDB records follow all of the airports' procedures, so
	// the compass locators are read first.
	data, err := io.ReadAll(r)
	if err != nil {
		panic(err)
	}
	locators := readCompassLocators(data)

	br := bufio.NewReader(bytes.NewReader(data))
	var lines [][]byte

	getline := func() []byte {
		if n := len(lines); n > 0 {
			l := lines[n-1]
			lines = lines[:n-1]
			return l
		}

		b, err := br.ReadBytes('\n')
		if err == io.EOF {
			return nil
		}

		if len(b) != ARINC424LineLength {
			panic(fmt.Sprintf("unexpected line length: %d", len(b)))
		}
		return b
	}
	ungetline := func(line []byte) {
		lines = append(lines, line)
	}

	// returns array of ssaRecords for all lines starting at the given one
	// that are airport records with the same subsection.
	matchingSSARecs := func(line []byte, recs []ssaRecord) []ssaRecord {
		// icao := string(line[6:10])
		id := strings.TrimSpace(string(line[13:19]))
		subsec := line[12]

		log := false // icao == "KJAX" && id == "TEBOW1"

		if log {
			printColumnHeader()
		}

		recs = recs[:0]
		for {
			if log {
				fmt.Printf("%s", string(line))
			}
			recs = append(recs, result.resolveCompassLocators(parseSSA(line), locators))
			line = getline()
			if line == nil {
				break
			}
			lineid := strings.TrimSpace(string(line[13:19]))
			if lineid != id || line[0] != 'S' || line[4] != 'P' /* section: airport */ || line[12] != subsec {
				ungetline(line)
				break
			}
		}
		return recs
	}

	// Keep this allocation live so that we can reuse it rather than
	// putting a bunch of pressure on the garbage collector by doing lots
	// of ssaRecord allocations during parsing.
	var recs []ssaRecord

	// An airport's SIDs are held until its runways have been read, since a
	// runway transition's first waypoint is named for the runway's departure
	// end and the CIFP lists an airport's SIDs before its runways.
	var sidRecs [][]ssaRecord
	var unheaded []int
	var airportVariation float32
	sidAirport := av.ICAOAirportCode("")
	finishAirport := func() {
		ap, ok := result.Airports[sidAirport]
		if ok && len(unheaded) > 0 {
			// Some compass-named water runways publish both thresholds but
			// omit the bearing. Take the alignment from the surveyed ends.
			for _, i := range unheaded {
				r := &ap.Runways[i]
				opp := r.Id.Opposite()
				j := slices.IndexFunc(ap.Runways, func(end av.Runway) bool { return end.Id == opp })
				if j >= 0 && r.Threshold != ap.Runways[j].Threshold {
					r.Heading = math.TrueToMagnetic(math.Heading2LL(r.Threshold, ap.Runways[j].Threshold), airportVariation)
				}
			}
			ap.Runways = slices.DeleteFunc(ap.Runways, func(r av.Runway) bool { return r.Heading < 0 })
			result.Airports[sidAirport] = ap
		}
		if ok && len(sidRecs) > 0 {
			ap.SIDs = make(map[string]av.SID)
			for _, recs := range sidRecs {
				id := recs[0].id
				if _, ok := ap.SIDs[id]; ok {
					panic("already seen SID id " + id)
				}
				ap.SIDs[id] = *parseSID(recs, sidAirport, ap.Runways, result.Navaids)
			}
			result.Airports[sidAirport] = ap
		}
		sidRecs = nil
		unheaded = nil
		airportVariation = 0
	}

	for {
		line := getline()
		if line == nil {
			break
		}

		recordType := line[0]
		if recordType != 'S' { // not a standard field
			continue
		}

		sectionCode := line[4]
		switch sectionCode {
		case 'D':
			subsectionCode := line[5]
			if subsectionCode == ' ' /* VOR */ || subsectionCode == 'B' /* NDB */ {
				continuation := line[21]
				if continuation != '0' && continuation != '1' {
					break
				}
				id := strings.TrimSpace(string(line[13:17]))
				// Two-letter NDB identifiers are not unique nationally--"AA"
				// is both KENIE in North Dakota and CEDAR in Georgia--so they
				// can't go in a map keyed by identifier alone. Procedures
				// refer to them by name instead; see readCompassLocators.
				if len(id) < 3 {
					break
				}
				// A few NDBs share their identifier with a VOR, DME, or TACAN
				// (MAZ in Puerto Rico, ADK in Alaska); the VHF navaid is kept.
				if _, ok := result.Navaids[id]; ok && subsectionCode == 'B' {
					break
				}

				name := strings.TrimSpace(string(line[93:123]))
				dmeIdent := strings.TrimSpace(string(line[51:55]))
				// The presence of the DME lat/long field indicates a co-located DME.
				hasDME := !empty(line[55:74])
				var dmeLocation math.Point2LL
				if hasDME {
					dmeLocation = parseLatLong(line[55:64], line[64:74])
				}
				hasDMEElevation := hasDME && !empty(line[79:84])
				dmeElevation := 0
				if hasDMEElevation {
					dmeElevation = parseInt(line[79:84])
				}

				if !empty(line[32:51]) {
					n := Navaid{
						Id:              id,
						Type:            util.Select(subsectionCode == ' ', "VOR", "NDB"),
						Name:            name,
						Location:        parseLatLong(line[32:41], line[41:51]),
						HasDME:          hasDME,
						DMELocation:     dmeLocation,
						DMEElevation:    dmeElevation,
						HasDMEElevation: hasDMEElevation,
					}
					if subsectionCode == ' ' {
						// An NDB's record has its local variation here instead.
						n.Declination, n.HasDeclination = parseStationDeclination(line[74:79])
					}
					result.Navaids[id] = n
				} else if hasDME {
					result.Navaids[id] = Navaid{
						Id:              id,
						Type:            "DME",
						Name:            name,
						Location:        dmeLocation,
						HasDME:          true,
						DMELocation:     dmeLocation,
						DMEElevation:    dmeElevation,
						HasDMEElevation: hasDMEElevation,
					}
				}
				if hasDME && dmeIdent != "" && dmeIdent != id {
					result.Navaids[dmeIdent] = Navaid{
						Id:              dmeIdent,
						Type:            "DME",
						Name:            name,
						Location:        dmeLocation,
						HasDME:          true,
						DMELocation:     dmeLocation,
						DMEElevation:    dmeElevation,
						HasDMEElevation: hasDMEElevation,
					}
				}
			}

		case 'E':
			subsection := line[5]
			switch subsection {
			case 'A': // enroute waypoint
				id := strings.TrimSpace(string(line[13:18]))
				result.Fixes[id] = Fix{
					Id:       id,
					Location: parseLatLong(line[32:41], line[41:51]),
					CNF:      isCNF(line),
				}

			case 'P': // holding patterns
				hold, ok := parseHoldingPattern(line)
				if ok {
					regionCode := av.ICAOAirportCode(strings.TrimSpace(string(line[6:10])))
					if regionCode == av.ICAOAirportCode("ENRT") {
						// Enroute hold
						result.EnrouteHolds[hold.Fix] = append(result.EnrouteHolds[hold.Fix], hold)
					} else {
						// Terminal hold - regionCode is airport ICAO
						if result.TerminalHolds[regionCode] == nil {
							result.TerminalHolds[regionCode] = make(map[string][]av.Hold)
						}
						result.TerminalHolds[regionCode][hold.Fix] = append(result.TerminalHolds[regionCode][hold.Fix], hold)
					}
				}

			case 'R': // enroute airway
				route := strings.TrimSpace(string(line[13:18]))
				seq := string(line[25:29])

				level := func() av.AirwayLevel {
					switch line[45] {
					case 'B', ' ':
						return av.AirwayLevelAll
					case 'H':
						return av.AirwayLevelHigh
					case 'L':
						return av.AirwayLevelLow
					default:
						panic("unexpected airway level: " + string(line[45]))
					}
				}()
				direction := func() av.AirwayDirection {
					switch line[46] {
					case 'F':
						return av.AirwayDirectionForward
					case 'B':
						return av.AirwayDirectionBackward
					case ' ':
						return av.AirwayDirectionAny
					default:
						panic("unexpected airway direction")
					}
				}()

				fix := av.AirwayFix{
					Fix:       strings.TrimSpace(string(line[29:34])),
					Level:     level,
					Direction: direction,
				}
				airwayWIP[seq] = fix

				if line[40] == 'E' { // description code "end of airway"
					a := av.Airway{Name: route}
					for _, airway := range util.SortedMap(airwayWIP) { // order by sequence number, just in case
						a.Fixes = append(a.Fixes, airway)
					}
					result.Airways[route] = append(result.Airways[route], a)
					clear(airwayWIP)
				}
			}

		case 'H': // Heliports
			subsection := line[12]
			switch subsection {
			case 'C': // waypoint record
				id := string(line[13:18])
				location := parseLatLong(line[32:41], line[41:51])
				if _, ok := result.Fixes[id]; ok {
					fmt.Printf("%s: repeats\n", id)
				}
				result.Fixes[id] = Fix{Id: id, Location: location}
			}

		case 'P': // Airports
			icao := av.ICAOAirportCode(strings.TrimSpace(string(line[6:10])))
			if icao != sidAirport {
				finishAirport()
				sidAirport = icao
			}
			subsection := line[12]
			switch subsection {
			case 'A': // primary airport records 4.1.7
				location := parseLatLong(line[32:41], line[41:51])
				elevation := parseInt(line[56:61])
				airportVariation, _ = parseStationDeclination(line[51:56])

				result.Airports[icao] = Airport{
					Id:        icao,
					Elevation: elevation,
					Location:  location,
					// The ATA/IATA designator, which matches the FAA local
					// code for every airport where both are known.
					LocalCode: av.FAAAirportCode(strings.TrimSpace(string(line[13:16]))),
				}

			case 'C': // waypoint record 4.1.4
				id := string(line[13:18])
				location := parseLatLong(line[32:41], line[41:51])
				/*
					  if _, ok := fixes[id]; ok {
						 fmt.Printf("%s: repeats\n", id)
					  }
				*/
				result.Fixes[id] = Fix{Id: id, Location: location, CNF: isCNF(line)}

			case 'I': // localizer/glide slope record 4.1.11
				continuation := line[21]
				if continuation != '0' && continuation != '1' {
					continue
				}
				id := strings.TrimSpace(string(line[13:17]))
				if id != "" && !empty(line[32:51]) {
					location := parseLatLong(line[32:41], line[41:51])
					if _, ok := result.Navaids[id]; !ok {
						result.Navaids[id] = Navaid{
							Id:       id,
							Type:     "LOC",
							Location: location,
						}
					}
					// The navaid may well be the localizer's DME, which can
					// be sited far from the antenna.
					if localizers[icao] == nil {
						localizers[icao] = make(map[string]math.Point2LL)
					}
					localizers[icao][id] = location
				}

			case 'D': // SID 4.1.9
				recs = matchingSSARecs(line, recs)
				id := recs[0].id

				// Extract holds from SID procedure records (HF/HA/HM)
				for _, rec := range recs {
					if hold, ok := extractHoldsFromSSA(rec, id, "SID"); ok {
						if result.TerminalHolds[icao] == nil {
							result.TerminalHolds[icao] = make(map[string][]av.Hold)
						}
						result.TerminalHolds[icao][hold.Fix] = append(result.TerminalHolds[icao][hold.Fix], hold)
					}
				}

				sidRecs = append(sidRecs, slices.Clone(recs))

			case 'E': // STAR 4.1.9
				recs = matchingSSARecs(line, recs)
				id := recs[0].id

				// Extract holds from STAR procedure records (HF/HA/HM)
				for _, rec := range recs {
					if hold, ok := extractHoldsFromSSA(rec, id, "STAR"); ok {
						if result.TerminalHolds[icao] == nil {
							result.TerminalHolds[icao] = make(map[string][]av.Hold)
						}
						result.TerminalHolds[icao][hold.Fix] = append(result.TerminalHolds[icao][hold.Fix], hold)
					}
				}

				if star := parseSTAR(recs, result.Navaids); star != nil {
					if result.Airports[icao].STARs == nil {
						ap := result.Airports[icao]
						ap.STARs = make(map[string]av.STAR)
						result.Airports[icao] = ap
					}
					if _, ok := result.Airports[icao].STARs[id]; ok {
						panic("already seen STAR id " + id)
					}

					result.Airports[icao].STARs[id] = *star
				}

			case 'F': // Approach 4.1.9
				recs = matchingSSARecs(line, recs)
				id := recs[0].id

				// Extract holds from approach procedure records (HF/HA/HM)
				for _, rec := range recs {
					if hold, ok := extractHoldsFromSSA(rec, id, "IAP"); ok {
						if result.TerminalHolds[icao] == nil {
							result.TerminalHolds[icao] = make(map[string][]av.Hold)
						}
						result.TerminalHolds[icao][hold.Fix] = append(result.TerminalHolds[icao][hold.Fix], hold)
					}
				}

				if appr := parseApproach(recs, result.Fixes, result.Navaids); appr != nil {
					// Note: database.Airports isn't initialized yet but
					// the CIFP file is sorted so we get the airports
					// before the approaches..
					if result.Airports[icao].Approaches == nil {
						ap := result.Airports[icao]
						ap.Approaches = make(map[string]av.Approach)
						result.Airports[icao] = ap
					}

					if _, ok := result.Airports[icao].Approaches[appr.Id]; ok {
						panic("already seen approach id " + appr.Id)
					}

					result.Airports[icao].Approaches[appr.Id] = *appr

					if loc := fafNavaid(recs); appr.Type.HasLocalizer() && loc != "" {
						if approachLocalizers[icao] == nil {
							approachLocalizers[icao] = make(map[string]string)
						}
						approachLocalizers[icao][appr.Id] = loc
					}
				}

			case 'G': // runway records 4.1.10
				continuation := line[21]
				if continuation != '0' && continuation != '1' {
					continue
				}
				rwy := cifpRunwayID(string(line[13:18]))
				ap := result.Airports[icao]
				var heading math.MagneticHeading
				if empty(line[27:31]) {
					if _, err := math.ParseCardinalOrdinalDirection(string(rwy)); err != nil || empty(line[32:51]) {
						continue
					}
					heading = -1
					unheaded = append(unheaded, len(ap.Runways))
				} else if line[30] == 'T' { // ARINC 424 section 5.58: whole degrees true
					heading = math.TrueToMagnetic(math.TrueHeading(parseInt(line[27:30])), airportVariation)
				} else {
					heading = math.MagneticHeading(float32(parseInt(line[27:31])) / 10)
				}
				ap.Runways = append(ap.Runways, av.Runway{
					Id:                      rwy,
					Heading:                 heading,
					Threshold:               parseLatLong(line[32:41], line[41:51]),
					ThresholdCrossingHeight: parseInt(line[75:77]),
					Elevation:               parseInt(line[66:71]),
				})
				result.Airports[icao] = ap
				if d := parseInt(line[71:75]); d > 0 {
					if displacedThresholds[icao] == nil {
						displacedThresholds[icao] = make(map[av.RunwayID]float32)
					}
					displacedThresholds[icao][rwy] = float32(d) * math.FeetToNauticalMiles
				}
			}

		case 'U': // Airspace
			subsection := line[5]
			if subsection != 'C' && subsection != 'R' {
				break
			}
			if continuation := line[24]; continuation != '0' && continuation != '1' {
				break
			}
			// A sector's records run through the one whose boundary via
			// ends the description (5.118).
			airspaceRecs = append(airspaceRecs, line)
			if line[31] == 'E' {
				if subsection == 'C' {
					result.addClassAirspaceSector(airspaceRecs)
				} else {
					result.addSpecialUseAirspaceSector(airspaceRecs)
				}
				airspaceRecs = nil
			}
		}

	}
	finishAirport()
	setRunwayStarts(result.Airports, displacedThresholds)
	setApproachLocalizers(result.Airports, approachLocalizers, localizers)

	if false {
		fmt.Printf("parsed ARINC242 in %s\n", time.Since(start))
	}

	return result
}

// resolveCompassLocators replaces the record's references to compass
// locators with the locators' names. A locator is charted at the fix it is
// named for; a locator whose name is not yet a fix or a navaid is added as a
// navaid under its name.
func (r *ARINC424Result) resolveCompassLocators(rec ssaRecord, locators map[compassLocatorKey]compassLocator) ssaRecord {
	resolve := func(id, region, section string) string {
		l, ok := lookupCompassLocator(locators, rec.icao, id, region, section)
		if !ok {
			return id
		}
		_, isFix := r.Fixes[l.name]
		if _, isNavaid := r.Navaids[l.name]; !isFix && !isNavaid {
			r.Navaids[l.name] = Navaid{Id: l.name, Type: "NDB", Name: l.name, Location: l.location}
		}
		return l.name
	}
	rec.fix = resolve(rec.fix, rec.fixRegion, rec.fixSection)
	rec.recommendedNavaid = resolve(rec.recommendedNavaid, rec.navaidRegion, rec.navaidSection)
	return rec
}

// setRunwayStarts places each runway's Start, where a full-length takeoff
// roll begins: the displaced threshold distance short of the threshold along
// the runway's surveyed alignment, or the threshold itself where there is no
// displacement or no opposite runway to take the alignment from.
func setRunwayStarts(airports map[av.ICAOAirportCode]Airport, displaced map[av.ICAOAirportCode]map[av.RunwayID]float32) {
	for icao, ap := range airports {
		for i, rwy := range ap.Runways {
			ap.Runways[i].Start = rwy.Threshold
			d := displaced[icao][rwy.Id]
			if d == 0 {
				continue
			}
			opp := slices.IndexFunc(ap.Runways, func(r av.Runway) bool { return r.Id == rwy.Id.Opposite() })
			if opp == -1 {
				continue
			}
			back := math.Heading2LL(ap.Runways[opp].Threshold, rwy.Threshold)
			ap.Runways[i].Start = math.Offset2LL(rwy.Threshold, back, d)
		}
	}
}

// fafNavaid returns the navaid that the CIFP record for an approach's final
// approach fix names as the one the fix is defined from (the "Recommended
// NAVAID" field, ARINC 424 5.23). For the final approach segment that is the
// facility the procedure is built on: the localizer, for an approach flown on
// one.
func fafNavaid(recs []ssaRecord) string {
	i := slices.IndexFunc(recs, func(r ssaRecord) bool {
		return (r.continuation == '0' || r.continuation == '1') && r.waypointDescription[3] == 'F'
	})
	if i == -1 {
		return ""
	}
	return recs[i].recommendedNavaid
}

// setApproachLocalizers gives each approach flown on a localizer the
// location of the localizer's antenna. approachLocalizers gives the
// localizer each one names at its final approach fix.
func setApproachLocalizers(airports map[av.ICAOAirportCode]Airport, approachLocalizers map[av.ICAOAirportCode]map[string]string,
	localizers map[av.ICAOAirportCode]map[string]math.Point2LL) {
	for icao, approaches := range approachLocalizers {
		for id, loc := range approaches {
			p, ok := localizers[icao][loc]
			if !ok {
				continue
			}
			appr := airports[icao].Approaches[id]
			appr.LocalizerLocation = p
			airports[icao].Approaches[id] = appr
		}
	}
}

// cifpRunwayID removes the field prefix and padding. Numeric assault-strip
// suffixes need all three digits to distinguish the heading from the suffix.
func cifpRunwayID(field string) av.RunwayID {
	s := strings.TrimPrefix(strings.TrimSpace(field), "RW")
	if len(s) == 3 && util.IsAllNumbers(s) {
		return av.RunwayID(s)
	}
	return av.RunwayID(strings.TrimPrefix(s, "0"))
}

func tidyFAAApproachId(id string) string {
	// Remove any hyphens
	id = strings.ReplaceAll(id, "-", "")

	// Pull out alphabetical identifier of the approach
	alpha := ""
	if end := id[len(id)-1]; end >= 'A' && end <= 'Z' && end != 'R' && end != 'L' {
		alpha = string(id[len(id)-1])
		id = id[:len(id)-1]
	}

	atype := id[0]
	if atype == 'H' {
		// Make all RNAVs start with "R"
		atype = 'R'
	}
	rwy := id[1:]

	// Trim leading 0 from runway numbers
	rwy = strings.TrimPrefix(rwy, "0")

	return string(atype) + alpha + rwy
}
