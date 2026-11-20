// aviation/db/arinc424.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package db

import (
	"bufio"
	"fmt"
	av "github.com/mmp/vice/aviation"
	"io"
	gomath "math"
	"slices"
	"strconv"
	"strings"
	"time"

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

	// Class B, C, and D airspace, keyed by the airspace's name.
	BravoAirspace   map[string][]av.AirspaceVolume
	CharlieAirspace map[string][]av.AirspaceVolume
	DeltaAirspace   map[string][]av.AirspaceVolume

	SpecialUseAirspace []SpecialUseAirspace
}

// SpecialUseAirspace is a restricted area, MOA, or other special use
// airspace from the CIFP's restrictive airspace records (4.1.18).
type SpecialUseAirspace struct {
	Type SpecialUseAirspaceType
	// Designation identifies the area among those of its type: "2508" for
	// R-2508, "ABEL BRAVO" for the Abel Bravo MOA.
	Designation string
	Volumes     []SpecialUseAirspaceVolume
}

// SpecialUseAirspaceVolume is one sector of a special use airspace; its
// Description is the sector's name. Its floor and ceiling are above ground
// level where FloorAGL and CeilingAGL say so, and an unlimited ceiling is
// UnlimitedCeiling. ActiveContinuously is set for a sector whose time code
// (5.131) says that it is always active; the CIFP gives no times for the
// others.
type SpecialUseAirspaceVolume struct {
	av.AirspaceVolume
	FloorAGL, CeilingAGL bool
	ActiveContinuously   bool
}

// UnlimitedCeiling is the ceiling of airspace with no upper limit.
const UnlimitedCeiling = gomath.MaxInt

// SpecialUseAirspaceType is the kind of a special use airspace (5.128).
type SpecialUseAirspaceType byte

const (
	AlertArea              SpecialUseAirspaceType = 'A'
	CautionArea            SpecialUseAirspaceType = 'C'
	DangerArea             SpecialUseAirspaceType = 'D'
	MilitaryOperationsArea SpecialUseAirspaceType = 'M'
	ProhibitedArea         SpecialUseAirspaceType = 'P'
	RestrictedArea         SpecialUseAirspaceType = 'R'
	TrainingArea           SpecialUseAirspaceType = 'T'
	WarningArea            SpecialUseAirspaceType = 'W'
	// The FAA uses this for areas such as SFRAs and national security areas.
	UnspecifiedArea SpecialUseAirspaceType = 'U'
)

func ParseARINC424(r io.Reader) ARINC424Result {
	displacedThresholds := make(map[av.ICAOAirportCode]map[string]float32) // airport -> runway -> nm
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
		DeltaAirspace:   make(map[string][]av.AirspaceVolume),
	}
	airwayWIP := make(map[string]av.AirwayFix)
	var airspaceRecs [][]byte

	br := bufio.NewReader(r)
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
			recs = append(recs, parseSSA(line))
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
	sidAirport := av.ICAOAirportCode("")
	flushSIDs := func() {
		ap, ok := result.Airports[sidAirport]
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
				// Two-letter NDB identifiers are not unique nationally --
				// "AA" is both KENIE in Minnesota and CEDAR in Georgia -- so
				// they can't go in a map keyed by identifier alone. The
				// procedures that use them are all outside the CONUS.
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
				flushSIDs()
				sidAirport = icao
			}
			subsection := line[12]
			switch subsection {
			case 'A': // primary airport records 4.1.7
				location := parseLatLong(line[32:41], line[41:51])
				elevation := parseInt(line[56:61])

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
				result.Fixes[id] = Fix{Id: id, Location: location}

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
				if string(line[27:31]) == "    " {
					// No heading available. This happens for e.g. seaports.
					continue
				}

				rwy := string(line[13:18])
				rwy = strings.TrimPrefix(rwy, "RW")
				rwy = strings.TrimPrefix(rwy, "0")
				rwy = strings.TrimSpace(rwy)

				ap := result.Airports[icao]
				ap.Runways = append(ap.Runways, av.Runway{
					Id:                      rwy,
					Heading:                 math.MagneticHeading(float32(parseInt(line[27:31])) / 10),
					Threshold:               parseLatLong(line[32:41], line[41:51]),
					ThresholdCrossingHeight: parseInt(line[75:77]),
					Elevation:               parseInt(line[66:71]),
				})
				result.Airports[icao] = ap
				if d := parseInt(line[71:75]); d > 0 {
					if displacedThresholds[icao] == nil {
						displacedThresholds[icao] = make(map[string]float32)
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
	flushSIDs()
	setRunwayStarts(result.Airports, displacedThresholds)
	setApproachLocalizers(result.Airports, approachLocalizers, localizers)

	if false {
		fmt.Printf("parsed ARINC242 in %s\n", time.Since(start))
	}

	return result
}

// setRunwayStarts places each runway's Start, where a full-length takeoff
// roll begins: the displaced threshold distance short of the threshold along
// the runway's surveyed alignment, or the threshold itself where there is no
// displacement or no opposite runway to take the alignment from.
func setRunwayStarts(airports map[av.ICAOAirportCode]Airport, displaced map[av.ICAOAirportCode]map[string]float32) {
	for icao, ap := range airports {
		for i, rwy := range ap.Runways {
			ap.Runways[i].Start = rwy.Threshold
			d := displaced[icao][rwy.Id]
			if d == 0 {
				continue
			}
			opp := slices.IndexFunc(ap.Runways, func(r av.Runway) bool { return r.Id == av.OppositeRunwayId(rwy.Id) })
			if opp == -1 {
				continue
			}
			nmPerLongitude := math.NMPerLongitudeAt(rwy.Threshold)
			back := math.Heading2LL(ap.Runways[opp].Threshold, rwy.Threshold, nmPerLongitude)
			ap.Runways[i].Start = math.Offset2LL(rwy.Threshold, back, d, nmPerLongitude)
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
	return strings.TrimSpace(string(recs[i].recommendedNavaid))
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
	if rwy[0] == '0' {
		rwy = rwy[1:]
	}

	return string(atype) + alpha + rwy
}

type ssaRecord struct {
	icao                   string
	id                     string
	routeType              byte
	transition             string
	fix                    string
	turnDirectionValid     byte
	pathAndTermination     string
	waypointDescription    []byte
	continuation           byte
	turnDirection          byte
	recommendedNavaid      []byte
	arcRadius              []byte
	theta                  []byte
	rho                    []byte
	outboundMagneticCourse []byte
	routeDistance          []byte
	altDescrip             byte
	alt0, alt1             []byte
	speed                  []byte
	centerFix              []byte
	speedLimitType         byte
	routeQualifier2        byte
}

func (r ssaRecord) Print() {
	fmt.Printf("icao %s id %s fix %5s.%5s %s desc [%s] alt %s/%s[%c] speed %s[%c] turn valid [%c] arc %s dist %s "+
		"center fix %s rho %s outbound mag %s recommended navaid %s\n",
		r.icao, r.id, r.fix, r.transition, string(r.pathAndTermination), string(r.waypointDescription),
		string(r.alt0), string(r.alt1), r.altDescrip, string(r.speed), r.speedLimitType,
		r.turnDirectionValid, string(r.arcRadius), string(r.routeDistance), string(r.centerFix),
		string(r.rho), string(r.outboundMagneticCourse), string(r.recommendedNavaid))
}

func parseSSA(line []byte) ssaRecord {
	return ssaRecord{
		icao:                   string(line[6:10]),
		id:                     strings.TrimSpace(string(line[13:19])),
		routeType:              line[19], // 5.7
		continuation:           line[38],
		transition:             strings.TrimSpace(string(line[20:25])),
		fix:                    strings.TrimSpace(string(line[29:34])),
		waypointDescription:    line[39:43],
		turnDirectionValid:     line[49],
		pathAndTermination:     string(line[47:49]), // 5.21, p188
		turnDirection:          line[43],
		recommendedNavaid:      line[50:54],
		arcRadius:              line[56:62],
		theta:                  line[62:66], // 5.24: the radial of the recommended navaid
		rho:                    line[66:70],
		outboundMagneticCourse: line[70:74],
		routeDistance:          line[74:78],
		altDescrip:             line[82], // sec 5.29
		alt0:                   line[84:89],
		alt1:                   line[89:94],
		speed:                  line[99:102],
		centerFix:              line[106:111],
		speedLimitType:         line[117], // 5.261
		routeQualifier2:        line[119], // 5.7
	}
}

// speedRestriction returns the record's speed limit, if it has one. 5.72, 5.261
func (r ssaRecord) speedRestriction() (av.SpeedRestriction, bool) {
	if empty(r.speed) {
		return av.SpeedRestriction{}, false
	}
	speed := float32(parseInt(r.speed))
	switch r.speedLimitType {
	case '+':
		return av.MakeAtOrAboveSpeedRestriction(speed), true
	case '-':
		return av.MakeAtOrBelowSpeedRestriction(speed), true
	default:
		return av.MakeAtSpeedRestriction(speed), true
	}
}

// courseTermination returns the trigger for a heading flown until the
// record's course to its fix is intercepted. A leg whose bearing from its
// recommended VHF navaid (theta) is its course, or the reciprocal of it,
// lies along that navaid's radial: the radial names the line, which is
// referenced to the station's declination rather than the local variation,
// and the fix the leg leads to gives the direction along it.
func (r ssaRecord) courseTermination(navaids map[string]Navaid) av.WaypointActionTermination {
	crs := parseMagneticCourse(r.outboundMagneticCourse)
	navaid := strings.TrimSpace(string(r.recommendedNavaid))
	if n, ok := navaids[navaid]; ok && n.HasDeclination && !empty(r.theta) {
		opposite := crs + 180
		if opposite > 360 {
			opposite -= 360
		}
		if theta := parseMagneticCourse(r.theta); theta == crs || theta == opposite {
			return av.WaypointActionTermination{Type: av.WaypointActionCourse, Course: theta, CourseFix: navaid}
		}
	}
	return av.WaypointActionTermination{Type: av.WaypointActionCourse, Course: crs}
}

func turnDirection(td byte) av.TurnDirection {
	switch td {
	case 'L':
		return av.TurnLeft
	case 'R':
		return av.TurnRight
	default:
		return av.TurnClosest
	}
}

func turnDirectionToArcDirection(td byte) av.DMEArcDirection {
	switch td {
	case 'R':
		return av.DMEArcDirectionClockwise
	case 'L':
		return av.DMEArcDirectionCounterClockwise
	default:
		return av.DMEArcDirectionUnset
	}
}

func (r *ssaRecord) GetWaypoint() (wp av.Waypoint, arc *av.DMEArc, ok bool) {
	switch string(r.pathAndTermination) {
	case "FM", "VM":
		// these are headings off of the previous waypoint
		panic("shouldn't call GetWaypoint on FM Or VM record")

	case "AF", "RF": // arcs
		break

	case "HF", "PI": // procedure turns
		break

	case "IF", "TF": // initial fix, direct to fix
		break

	case "CF": // course to fix; direct unless the aircraft has to join the course
		break

	case "DF": // direct to fix from unspecified point
		break

	case "FC": // track from the fix for a distance
		break

	case "CI": // course to intercept; no fix, handled in parseTransitions
		ok = false
		return

	default:
		/*
			r.Print()
			panic(string(r.pathAndTermination) + ": unexpected pathAndTermination")
		*/
	}

	var alt0, alt1 int
	if !empty(r.alt0) {
		alt0 = parseAltitude(r.alt0)
	}
	if !empty(r.alt1) {
		alt1 = parseAltitude(r.alt1)
	}

	ok = true
	wp = av.Waypoint{Fix: r.fix}
	if sr, ok := r.speedRestriction(); ok {
		wp.SetSpeedRestriction(sr)
	}
	// 5.17: B is a fly-over waypoint that ends a route type or approach
	// transition; Y is any other.
	if r.waypointDescription[1] == 'Y' || r.waypointDescription[1] == 'B' {
		wp.SetFlyOver(true)
	}
	if r.waypointDescription[3] == 'A' || r.waypointDescription[3] == 'C' || r.waypointDescription[3] == 'D' {
		wp.SetIAF(true)
	}
	if r.waypointDescription[3] == 'B' || r.waypointDescription[3] == 'I' {
		wp.SetIF(true)
	}
	if r.waypointDescription[3] == 'F' {
		wp.SetFAF(true)
	}
	if alt0 != 0 || alt1 != 0 {
		switch r.altDescrip { // 5.29
		case ' ', '@':
			wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(float32(alt0)))
		case '+':
			wp.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(float32(alt0)))
		case '-':
			wp.SetAltitudeRestriction(av.MakeAtOrBelowAltitudeRestriction(float32(alt0)))
		case 'B': // "At or above to at or below"; The higher value will always appear first.
			wp.SetAltitudeRestriction(av.MakeRangeAltitudeRestriction(float32(alt1) /* low */, float32(alt0) /* high */))
		case 'C': // 'at or above' in second; SIDs only
			wp.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(float32(alt1)))
		case 'G', 'I':
			// glideslope alt in second, 'at' in first
			wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(float32(alt0)))
		case 'H', 'J':
			// glideslope alt in second, 'at or above' in first
			wp.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(float32(alt0)))
		case 'V':
			// coded vertical angle alt in second, 'at or above' in first
			wp.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(float32(alt0)))
		case 'X':
			// coded vertical angle alt in second, 'at' in first
			wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(float32(alt0)))
		case 'Y':
			// coded vertical angle alt in second, 'at or below' in first
			wp.SetAltitudeRestriction(av.MakeAtOrBelowAltitudeRestriction(float32(alt0)))
		default:
			panic("unexpected altitude description: " + string(r.altDescrip))
		}
	}

	switch r.pathAndTermination {
	case "AF": // arc to fix. w.r.t. a NAVAID
		arc = &av.DMEArc{
			Fix:       strings.TrimSpace(string(r.recommendedNavaid)),
			Radius:    float32(parseInt(r.rho)) / 10,
			Direction: turnDirectionToArcDirection(r.turnDirection),
		}

	case "RF": // constant radius arc
		// The CIFP gives the arc's center fix and radius directly; radius is
		// in nautical miles with three decimal places, decimal point removed.
		arc = &av.DMEArc{
			Fix:       strings.TrimSpace(string(r.centerFix)),
			Radius:    float32(parseInt(r.arcRadius)) / 1000,
			Direction: turnDirectionToArcDirection(r.turnDirection),
		}

	case "HF", "PI": // procedure turns
		if alt0 == 0 {
			fmt.Printf("%s/%s/%s: HF no alt0?\n", r.icao, r.id, r.fix)
		}
		pt := &av.ProcedureTurn{
			Type:         av.PTType(util.Select(r.pathAndTermination == "HF", av.PTRacetrack, av.PTStandard45)),
			RightTurns:   r.turnDirection != 'L',
			ExitAltitude: alt0,
		}

		// For HF (racetrack), the route distance is the outbound leg
		// length. For PI (standard 45 PT), it's the "remain within"
		// distance from the fix, not the leg length; use defaults instead.
		if r.pathAndTermination == "HF" {
			if r.routeDistance[0] == 'T' { // it's a time
				pt.MinuteLimit = float32(parseInt(r.routeDistance[1:])) / 10
			} else {
				pt.NmLimit = float32(parseInt(r.routeDistance)) / 10
			}
		}

		wp.InitExtra().ProcedureTurn = pt
		wp.SetFlyOver(true)
	}
	return
}

func parseTransitions(recs []ssaRecord, navaids map[string]Navaid, log func(r ssaRecord) bool,
	skip func(r ssaRecord) bool,
	terminate func(r ssaRecord, transitions map[string]av.WaypointArray) bool) map[string]av.WaypointArray {
	transitions := make(map[string]av.WaypointArray)

	// nextLeg returns the record following recs[i] in the same transition.
	nextLeg := func(i int) (ssaRecord, bool) {
		for j := i + 1; j < len(recs); j++ {
			if skip(recs[j]) {
				continue
			}
			if recs[j].transition != recs[i].transition {
				break
			}
			return recs[j], true
		}
		return ssaRecord{}, false
	}

	for i, rec := range recs {
		if log(rec) {
			rec.Print()
		}
		if skip(rec) {
			continue
		}
		if terminate(rec, transitions) {
			break
		}

		if rec.pathAndTermination == "FM" || rec.pathAndTermination == "VM" {
			hdg := parseMagneticCourse(rec.outboundMagneticCourse)
			if n := len(transitions[rec.transition]); n == 0 {
				panic("FM as first waypoint in transition?")
			} else {
				// FM is a course from the fix: the aircraft flies the ground
				// track, correcting for wind. VM is a magnetic heading, which
				// the wind is free to blow off course.
				wp := &transitions[rec.transition][n-1]
				wp.InitExtra().ActionGroups = append(wp.ActionGroups(), av.WaypointActionGroup{
					Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{
						Heading: hdg,
						Turn:    turnDirection(rec.turnDirection),
						Track:   rec.pathAndTermination == "FM",
					}},
				})
			}
		} else if rec.pathAndTermination == "VI" {
			// A heading flown until the following leg's course to its fix is
			// intercepted, after which the aircraft goes direct to that fix.
			next, ok := nextLeg(i)
			n := len(transitions[rec.transition])
			if !ok || n == 0 || next.pathAndTermination != "CF" ||
				empty(rec.outboundMagneticCourse) || empty(next.outboundMagneticCourse) {
				continue
			}
			hdg, crs := parseMagneticCourse(rec.outboundMagneticCourse),
				parseMagneticCourse(next.outboundMagneticCourse)
			if hdg == crs {
				// Parallel to the course, so it would never be intercepted.
				continue
			}

			wp := &transitions[rec.transition][n-1]
			wp.InitExtra().ActionGroups = append(wp.ActionGroups(), av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{Heading: hdg}},
				Until:   next.courseTermination(navaids),
			})
		} else if rec.pathAndTermination == "FC" {
			// A track from the fix for a distance. The fix is usually already
			// the transition's last waypoint, from a preceding IF or TF for
			// it; a transition that begins with the FC starts at its fix.
			// The leg is only flown when a CI follows it to reverse course.
			// Otherwise a CF collinear with it follows, and direct to the
			// CF's fix is the same path.
			wp, _, _ := rec.GetWaypoint()
			if n := len(transitions[rec.transition]); n == 0 || transitions[rec.transition][n-1].Fix != rec.fix {
				transitions[rec.transition] = append(transitions[rec.transition], wp)
			}
			next, ok := nextLeg(i)
			if !ok || next.pathAndTermination != "CI" || empty(rec.outboundMagneticCourse) || empty(rec.routeDistance) {
				continue
			}
			n := len(transitions[rec.transition])
			last := &transitions[rec.transition][n-1]
			last.InitExtra().ActionGroups = append(last.ActionGroups(), av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{
					Heading: parseMagneticCourse(rec.outboundMagneticCourse),
					Track:   true,
				}},
				Until: av.WaypointActionTermination{
					Type:     av.WaypointActionDistance,
					Distance: float32(parseInt(rec.routeDistance)) / 10,
				},
			})
		} else if rec.pathAndTermination == "CI" {
			// A course flown until the following leg's course to its fix is
			// intercepted, after which the aircraft goes direct to that fix.
			// A CI that ends its transition intercepts the common route's
			// first course to a fix; that fix is added to the transition so
			// that it splices onto the common route there.
			n := len(transitions[rec.transition])
			if n == 0 || empty(rec.outboundMagneticCourse) {
				continue
			}
			next, ok := nextLeg(i)
			endsTransition := !ok
			if endsTransition {
				idx := slices.IndexFunc(recs, func(r ssaRecord) bool {
					return r.transition == "" && r.pathAndTermination == "CF" && !skip(r)
				})
				if idx == -1 {
					continue
				}
				next = recs[idx]
			}
			if next.pathAndTermination != "CF" || empty(next.outboundMagneticCourse) {
				continue
			}
			hdg, crs := parseMagneticCourse(rec.outboundMagneticCourse),
				parseMagneticCourse(next.outboundMagneticCourse)
			if hdg != crs {
				// Parallel to the course, it would never be intercepted;
				// direct to the fix is the same thing.
				wp := &transitions[rec.transition][n-1]
				wp.InitExtra().ActionGroups = append(wp.ActionGroups(), av.WaypointActionGroup{
					Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{
						Heading: hdg,
						Track:   true,
						Turn:    turnDirection(rec.turnDirection),
					}},
					Until: next.courseTermination(navaids),
				})
			}
			if endsTransition {
				wp, _, _ := next.GetWaypoint()
				transitions[rec.transition] = append(transitions[rec.transition], wp)
			}
		} else {
			wp, arc, ok := rec.GetWaypoint()
			if arc != nil {
				// it goes on the previous one...
				if n := len(transitions[rec.transition]); n == 0 {
					fmt.Printf("%s/%s/%s: no previous fix to add arc to?\n", rec.icao, rec.id, rec.fix)
				} else {
					transitions[rec.transition][n-1].InitExtra().Arc = arc
				}
			}
			if ok {
				if n := len(transitions[rec.transition]); n > 0 && wp.Fix == transitions[rec.transition][n-1].Fix {
					prev := &transitions[rec.transition][n-1]
					if wp.ProcedureTurn() != nil {
						// New waypoint has PT and same fix as previous: replace.
						transitions[rec.transition][n-1] = wp
					} else if prev.ProcedureTurn() != nil {
						// Previous has PT; new record for the same fix is the
						// inbound crossing (e.g., the FAF after a procedure
						// turn). Merge its flags into the previous waypoint
						// rather than creating a duplicate.
						if wp.FAF() {
							prev.SetFAF(true)
						}
						if wp.IAF() {
							prev.SetIAF(true)
						}
						if wp.IF() {
							prev.SetIF(true)
						}
						if ar := wp.AltitudeRestriction(); ar != nil && ar.Range[0] != 0 {
							prev.ProcedureTurn().ExitAltitude = int(ar.Range[0])
						}
					} else {
						transitions[rec.transition] = append(transitions[rec.transition], wp)
					}
				} else {
					transitions[rec.transition] = append(transitions[rec.transition], wp)
				}
			}
		}
	}

	return transitions
}

// The route types of a STAR's common route and of its runway transitions
// (ARINC 424 5.7); the others are enroute transitions.
const (
	starCommonRouteTypes = "258M"
	starRunwayRouteTypes = "369S"
)

// parseSTAR assembles a STAR from its records. Their route type says which
// part of the STAR they code. The common route's transition identifier is
// no guide: it is blank when the STAR has runway transitions and otherwise
// names the runways the common route serves, ALL or RW28B, say (ARINC 424
// 5.11, notes 2 and 3).
func parseSTAR(recs []ssaRecord, navaids map[string]Navaid) *av.STAR {
	transitions := parseTransitions(recs, navaids,
		func(r ssaRecord) bool { return false },                                          // log
		func(r ssaRecord) bool { return r.continuation != '0' && r.continuation != '1' }, // skip continuation records
		func(r ssaRecord, transitions map[string]av.WaypointArray) bool { return false }) // terminate

	// A STAR's parts don't share transition identifiers, so the identifier
	// gives the route type.
	routeTypes := make(map[string]byte)
	for _, rec := range recs {
		routeTypes[rec.transition] = rec.routeType
	}

	star := av.MakeSTAR()
	for t, wps := range transitions {
		if strings.IndexByte(starCommonRouteTypes, routeTypes[t]) != -1 {
			star.Common = wps
		}
	}
	for t, wps := range transitions {
		switch rt := routeTypes[t]; {
		case strings.IndexByte(starCommonRouteTypes, rt) != -1:
		case strings.IndexByte(starRunwayRouteTypes, rt) != -1:
			rwy := strings.TrimPrefix(strings.TrimPrefix(t, "RW"), "0")
			if _, ok := star.RunwayWaypoints[rwy]; ok {
				panic(rwy + " runway already seen?")
			}
			star.RunwayWaypoints[rwy] = wps
		case len(star.Common) == 0:
			star.Transitions[t] = wps
		default:
			// A transition that doesn't end on the common route has no way
			// onto it.
			if sp := spliceTransition(wps, star.Common); sp != nil {
				star.Transitions[t] = sp
			}
		}
	}

	return star
}

// parseSID assembles a SID from its records. Runway transitions are keyed by
// the airport's runways; a transition coded for both parallels (RW04B)
// applies to each that has none of its own.
func parseSID(recs []ssaRecord, icao av.ICAOAirportCode, runways []av.Runway, navaids map[string]Navaid) *av.SID {
	sid := av.MakeSID()

	// Group the records by transition, in file order. The key includes the
	// route type since the common route and an enroute transition may both
	// have an empty transition identifier.
	var keys []string
	byTransition := make(map[string][]ssaRecord)
	for _, rec := range recs {
		if rec.continuation != '0' && rec.continuation != '1' {
			continue
		}
		if rec.routeType == '0' { // engine-out SID
			continue
		}
		key := string(rec.routeType) + rec.transition
		if _, ok := byTransition[key]; !ok {
			keys = append(keys, key)
		}
		byTransition[key] = append(byTransition[key], rec)
	}

	bothParallels := make(map[string]av.WaypointArray)
	for _, key := range keys {
		routeType, transition := key[0], key[1:]
		runwayTransition := strings.HasPrefix(transition, "RW")
		wps, ok := parseSIDLegs(byTransition[key], navaids, runwayTransition)
		if !ok || len(wps) == 0 {
			continue
		}

		switch {
		case runwayTransition:
			for _, rwy := range sidTransitionRunways(transition, runways) {
				r := wps.Clone()
				if r[0].Fix == "" {
					r[0].Fix = string(icao) + "-" + av.OppositeRunwayId(rwy)
				}
				if strings.HasSuffix(transition, "B") {
					bothParallels[rwy] = r
				} else {
					sid.RunwayTransitions[rwy] = r
				}
			}
		case routeType == '2' || routeType == '5' || routeType == 'M':
			sid.Common = wps
		default:
			sid.EnrouteTransitions[transition] = wps
		}
	}
	for rwy, wps := range bothParallels {
		if _, ok := sid.RunwayTransitions[rwy]; !ok {
			sid.RunwayTransitions[rwy] = wps
		}
	}

	for name, wps := range sid.EnrouteTransitions {
		sid.EnrouteTransitions[name] = av.SpliceSIDTransition(sid.Common, wps)
	}

	return sid
}

// sidTransitionRunways returns the airport's runways a SID runway transition
// applies to: RW04L is 4L, RW04 is 4, and RW04B is each of the parallels
// 4L, 4R, and 4C.
func sidTransitionRunways(transition string, runways []av.Runway) []string {
	id := strings.TrimPrefix(transition, "RW")
	id = strings.TrimPrefix(id, "0")

	ids := util.MapSlice(runways, func(r av.Runway) string { return r.Id })
	if num, both := strings.CutSuffix(id, "B"); both {
		return util.FilterSlice(ids, func(id string) bool {
			return id != num && strings.TrimRight(id, "LRC") == num
		})
	}
	return util.FilterSlice(ids, func(rwy string) bool { return rwy == id })
}

// parseSIDLegs converts the legs of one SID transition to waypoints. Legs
// that end somewhere other than a fix--a heading to an altitude, a course
// to a DME distance, a track from a fix for a distance, a heading to
// intercept a course or cross a radial, vectors--become action groups on
// the waypoint they are flown from, as does a course to a fix that the
// aircraft has to join. A runway transition's first leg is flown from the
// runway's departure end, returned as a waypoint with an empty Fix for the
// caller to name.
// Transitions with legs vice can't fly are reported as not ok.
func parseSIDLegs(recs []ssaRecord, navaids map[string]Navaid, runwayTransition bool) (wps av.WaypointArray, ok bool) {
	// from returns the waypoint the next leg is flown from.
	from := func() *av.Waypoint {
		if len(wps) == 0 {
			wps = append(wps, av.Waypoint{})
		}
		return &wps[len(wps)-1]
	}
	heading := func(rec ssaRecord, track bool) av.WaypointHeadingAction {
		return av.WaypointHeadingAction{
			Heading: parseMagneticCourse(rec.outboundMagneticCourse),
			Track:   track,
			Turn:    turnDirection(rec.turnDirection),
		}
	}
	// fromFix returns the waypoint a leg from the record's fix is flown from
	// and the track that flies it. The aircraft is at the fix if the
	// previous leg terminates there or if the transition starts there.
	// Otherwise--on the runway, or wherever a heading to an altitude
	// ended--the leg's course is the fix's radial, which it joins from
	// where it is.
	fromFix := func(rec ssaRecord) (*av.Waypoint, av.WaypointHeadingAction) {
		h := heading(rec, true)
		if n := len(wps); n > 0 && wps[n-1].Fix == rec.fix {
			return &wps[n-1], h
		} else if n == 0 && !runwayTransition {
			wps = append(wps, av.Waypoint{Fix: rec.fix})
			return &wps[0], h
		}
		h.Fix = rec.fix
		return from(), h
	}
	// radialNavaid returns the navaid whose radial a preceding VR/CR leg
	// ended on if the given course continues along it.
	radialNavaid := func(i int, course int16) string {
		if i == 0 {
			return ""
		}
		prev := recs[i-1]
		if (prev.pathAndTermination == "VR" || prev.pathAndTermination == "CR") &&
			!empty(prev.theta) && parseMagneticCourse(prev.theta) == course {
			return strings.TrimSpace(string(prev.recommendedNavaid))
		}
		return ""
	}
	// joinsCourse reports whether the i'th leg's course has to be joined from
	// wherever the aircraft is rather than being flown as the direct route to
	// the fix: the leg before it ended at an altitude, a DME distance, a
	// distance flown, or a radial instead of at a fix, or it is the first leg
	// of a runway transition and so is flown from the runway. VI and CI legs
	// bring the aircraft onto the following course themselves, vectors leave
	// that to the controller, and a leg that continues the course already
	// being flown is joined already.
	joinsCourse := func(i int) bool {
		if empty(recs[i].outboundMagneticCourse) {
			return false
		}
		if i == 0 {
			return runwayTransition
		}
		prev := recs[i-1]
		switch prev.pathAndTermination {
		case "VA", "CA", "FA", "VD", "CD", "FD", "FC", "VR", "CR":
			return parseMagneticCourse(prev.outboundMagneticCourse) !=
				parseMagneticCourse(recs[i].outboundMagneticCourse)
		default:
			return false
		}
	}
	// legStart returns the waypoint the i'th record's leg is flown from and
	// the heading action that flies it, for legs that are a heading (V),
	// a course (C), or a track from a fix (F).
	legStart := func(i int) (*av.Waypoint, av.WaypointHeadingAction) {
		rec := recs[i]
		switch rec.pathAndTermination[0] {
		case 'F':
			return fromFix(rec)
		case 'C':
			h := heading(rec, true)
			h.Fix = radialNavaid(i, h.Heading)
			return from(), h
		default:
			return from(), heading(rec, false)
		}
	}
	addGroup := func(wp *av.Waypoint, group av.WaypointActionGroup) {
		wp.InitExtra().ActionGroups = append(wp.ActionGroups(), group)
	}

	// A speed limit on a leg that doesn't end at a fix applies until the
	// next fix, so it is carried to that fix's waypoint.
	var legSpeed *av.SpeedRestriction
	addFix := func(wp av.Waypoint) {
		if legSpeed != nil {
			if wp.SpeedRestriction() == nil {
				wp.SetSpeedRestriction(*legSpeed)
			}
			legSpeed = nil
		}
		wps = append(wps, wp)
	}
	noteLegSpeed := func(rec ssaRecord) {
		if sr, ok := rec.speedRestriction(); ok {
			legSpeed = &sr
		}
	}

	for i, rec := range recs {
		pt := rec.pathAndTermination
		switch pt {
		case "IF":
			switch rec.waypointDescription[0] { // 5.17
			case 'G': // the runway
				from()
			case 'A': // the airport: where a vector SID's enroute transitions begin
			default:
				wp, _, _ := rec.GetWaypoint()
				addFix(wp)
			}

		case "TF", "DF", "HA", "HM":
			// Holds to an altitude and manual-termination holds are flown
			// through as plain fixes.
			wp, _, _ := rec.GetWaypoint()
			wp.SetTurn(turnDirection(rec.turnDirection))
			addFix(wp)

		case "CF": // a course to a fix
			wp, _, _ := rec.GetWaypoint()
			if joinsCourse(i) {
				start, h := legStart(i)
				addGroup(start, av.WaypointActionGroup{
					Actions: av.WaypointActions{Heading: h},
					Until:   rec.courseTermination(navaids),
				})
			} else {
				wp.SetTurn(turnDirection(rec.turnDirection))
			}
			addFix(wp)

		case "AF", "RF":
			wp, arc, _ := rec.GetWaypoint()
			if n := len(wps); n > 0 {
				wps[n-1].InitExtra().Arc = arc
			}
			addFix(wp)

		case "VA", "CA", "FA": // to an altitude
			if empty(rec.alt0) || empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			wp, h := legStart(i)
			addGroup(wp, av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: h},
				Until:   av.WaypointActionTermination{Type: av.WaypointActionAltitude, Altitude: parseAltitude(rec.alt0), AtOrAbove: true},
			})
			noteLegSpeed(rec)

		case "VD", "CD", "FD": // to a DME distance from a navaid
			dmeFix := strings.TrimSpace(string(rec.recommendedNavaid))
			if dmeFix == "" || empty(rec.routeDistance) || empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			wp, h := legStart(i)
			addGroup(wp, av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: h},
				Until: av.WaypointActionTermination{
					Type:        av.WaypointActionDME,
					DMEFix:      dmeFix,
					DMEDistance: float32(parseInt(rec.routeDistance)) / 10,
					AtOrAbove:   true,
				},
			})
			noteLegSpeed(rec)

		case "FC": // a track from the fix for a distance
			if empty(rec.routeDistance) || empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			wp, h := legStart(i)
			addGroup(wp, av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: h},
				Until: av.WaypointActionTermination{
					Type:     av.WaypointActionDistance,
					Distance: float32(parseInt(rec.routeDistance)) / 10,
				},
			})
			noteLegSpeed(rec)

		case "VI", "CI": // to intercept the following leg
			if i+1 == len(recs) || empty(rec.outboundMagneticCourse) || empty(recs[i+1].outboundMagneticCourse) {
				return nil, false
			}
			next := recs[i+1]
			hdg := heading(rec, pt == "CI")
			crs := parseMagneticCourse(next.outboundMagneticCourse)
			switch next.pathAndTermination {
			case "CF": // a course to a fix
				if hdg.Heading != crs {
					// If it's parallel to the course, it's the course; direct to
					// the fix is the same thing.
					addGroup(from(), av.WaypointActionGroup{
						Actions: av.WaypointActions{Heading: hdg},
						Until:   next.courseTermination(navaids),
					})
				}
			case "FA", "FC", "FD", "FM": // a course from a fix: its radial
				// Nearly parallel to the radial, the heading might cross it
				// far away or not at all; the following leg joins the radial
				// from wherever the aircraft is anyway.
				if math.HeadingDifference(float32(hdg.Heading), float32(crs)) > 5 {
					addGroup(from(), av.WaypointActionGroup{
						Actions: av.WaypointActions{Heading: hdg},
						Until:   av.WaypointActionTermination{Type: av.WaypointActionRadial, Radial: crs, RadialFix: next.fix},
					})
				}
			default:
				return nil, false
			}
			noteLegSpeed(rec)

		case "VR", "CR": // to a radial of a navaid
			navaid := strings.TrimSpace(string(rec.recommendedNavaid))
			if navaid == "" || empty(rec.theta) || empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			addGroup(from(), av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: heading(rec, pt == "CR")},
				Until: av.WaypointActionTermination{
					Type:      av.WaypointActionRadial,
					Radial:    parseMagneticCourse(rec.theta),
					RadialFix: navaid,
				},
			})
			noteLegSpeed(rec)

		case "VM", "FM": // vectors
			if empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			wp, h := legStart(i)
			addGroup(wp, av.WaypointActionGroup{Actions: av.WaypointActions{Heading: h}})

		default:
			return nil, false
		}
	}

	if len(wps) > 0 && wps[0].Fix == "" && !runwayTransition {
		// Only a runway transition can start somewhere other than a fix.
		return nil, false
	}

	return wps, true
}

// spliceTransition joins a STAR or approach transition onto the common route
// at the fix the transition ends at. Each of them has a record for that fix;
// the transition's comes first, so its procedure turn and restrictions are
// kept, and the common route's fills in what it lacks, such as a speed
// limit, the arc or heading that leaves the fix, and the fix's role in the
// approach.
func spliceTransition(tr av.WaypointArray, base av.WaypointArray) av.WaypointArray {
	n := len(tr)
	idx := slices.IndexFunc(base, func(wp av.Waypoint) bool { return wp.Fix == tr[n-1].Fix })
	if idx == -1 {
		return nil
	}

	tr[n-1] = tr[n-1].MergeWith(base[idx])
	return append(tr, base[idx+1:]...)
}

// fixLocation looks up a fix's location in the fixes map, falling back to navaids.
func fixLocation(name string, fixes map[string]Fix, navaids map[string]Navaid) (math.Point2LL, bool) {
	if f, ok := fixes[name]; ok {
		return f.Location, true
	}
	if n, ok := navaids[name]; ok {
		return n.Location, true
	}
	return math.Point2LL{}, false
}

// markTBarNoPT detects T-bar approach patterns and sets Entry180NoPT on
// the procedure turn of the central fix in the base transition. A T-bar
// approach has a central IF/IAF fix with an HF racetrack, flanked by two
// IAF transitions at roughly ±90° from the final approach course.
func markTBarNoPT(transitions map[string]av.WaypointArray, recs []ssaRecord, fixes map[string]Fix, navaids map[string]Navaid) {
	base := transitions[""]
	if len(base) == 0 {
		return
	}

	// Find an HF record to get the inbound course and the central fix name.
	var hfFix string
	var inboundCourse float32
	for _, rec := range recs {
		if rec.pathAndTermination == "HF" && !empty(rec.outboundMagneticCourse) {
			hfFix = rec.fix
			inboundCourse = float32(parseInt(rec.outboundMagneticCourse)) / 10
			break
		}
	}
	if hfFix == "" {
		return
	}

	// In CIFP data, T-bar approaches have:
	//   - A self-named transition (name == fix) with the HF procedure turn
	//   - The base ("") starting at the central fix (common tail)
	//   - Two flanking IAF transitions ending at the central fix
	// Find the self-named transition containing the PT.
	selfTransition := transitions[hfFix]
	if len(selfTransition) == 0 {
		return
	}
	ptIdx := -1
	for i := range selfTransition {
		if selfTransition[i].Fix == hfFix && selfTransition[i].ProcedureTurn() != nil {
			ptIdx = i
			break
		}
	}
	if ptIdx == -1 {
		return
	}

	// Count flanking transitions: named transitions (other than the self-named
	// one) whose last fix matches the central fix.
	var flankingTransitions []string
	for t, w := range util.SortedMap(transitions) {
		if t == "" || t == hfFix || len(w) == 0 {
			continue
		}
		if w[len(w)-1].Fix == hfFix {
			flankingTransitions = append(flankingTransitions, t)
		}
	}
	if len(flankingTransitions) != 2 {
		return
	}

	// Look up the central fix location.
	centralLoc, ok := fixLocation(hfFix, fixes, navaids)
	if !ok {
		return
	}
	nmPerLongitude := math.NMPerLatitude * math.Cos(math.Radians(centralLoc[1]))

	// Check that each flanking IAF is roughly ±90° from the inbound course.
	for _, t := range flankingTransitions {
		w := transitions[t]
		flankLoc, ok := fixLocation(w[0].Fix, fixes, navaids)
		if !ok {
			return
		}
		bearing := math.Heading2LL(centralLoc, flankLoc, nmPerLongitude)
		diff := math.HeadingDifference(float32(bearing), inboundCourse)
		if diff < 80 || diff > 100 {
			return
		}
	}

	// Both flanking IAFs pass; set Entry180NoPT on the self-named transition's PT.
	selfTransition[ptIdx].InitExtra().ProcedureTurn.Entry180NoPT = true
}

func parseApproach(recs []ssaRecord, fixes map[string]Fix, navaids map[string]Navaid) *av.Approach {
	transitions := parseTransitions(recs, navaids,
		func(r ssaRecord) bool { return false },                                          // log
		func(r ssaRecord) bool { return r.continuation != '0' && r.continuation != '1' }, // skip continuation records
		func(r ssaRecord, transitions map[string]av.WaypointArray) bool {
			if (r.fix == "" && len(transitions[""]) > 0) ||
				r.waypointDescription[0] == 'G' /* field 40: runway as waypoint */ {
				return true
			}
			if r.waypointDescription[3] == 'M' {
				// start of the missed approach
				return true
			}
			return false
		})

	appr := av.Approach{
		Id: tidyFAAApproachId(recs[0].id),
		// The final approach and missed approach records have the
		// minimums in their second route qualifier: S for straight-in and
		// C for circle-to-land.
		CirclingOnly: slices.ContainsFunc(recs, func(r ssaRecord) bool { return r.routeQualifier2 == 'C' }),
	}

	// The route type (ARINC 424 section 5.7) gives the approach's type and
	// the first words of its charted name.
	var kind string
	switch recs[0].id[0] {
	case 'I':
		appr.Type, kind = av.ILSApproach, "ILS"
	case 'L':
		appr.Type, kind = av.LocalizerApproach, "Localizer"
	case 'B':
		appr.Type, kind = av.LocalizerApproach, "Localizer Back Course"
	case 'X':
		appr.Type, kind = av.LDAApproach, "LDA"
	case 'R', 'H': // RNAV, RNAV (RNP)
		appr.Type, kind = av.RNAVApproach, "RNAV"
	case 'P':
		appr.Type, kind = av.RNAVApproach, "GPS"
	case 'V', 'S': // VOR, VOR with a VOR/DME or VORTAC
		appr.Type, kind = av.VORApproach, "VOR"
	case 'D':
		appr.Type, kind = av.VORApproach, "VOR DME"
	case 'N':
		appr.Type, kind = av.NDBApproach, "NDB"
	case 'Q':
		appr.Type, kind = av.NDBApproach, "NDB DME"
	default:
		return nil
	}

	// RZ22L -> 22L, IC32 -> 32C
	center := false
	for i, ch := range appr.Id[1:] {
		if ch == 'C' {
			center = true
		}
		if ch >= '1' && ch <= '9' {
			appr.Runway = appr.Id[i+1:] // +1 since range is over [1:]
			if center {
				appr.Runway += "C"
			}
			break
		}
	}

	// RZ22L is "RNAV Z Runway 22L". An approach that isn't runway-specific
	// is named once the scenario says which runway it serves.
	if appr.Runway != "" {
		appr.FullName = kind + " "
		if appr.Id[1] >= 'W' && appr.Id[1] <= 'Z' {
			appr.FullName += string(appr.Id[1]) + " "
		}
		appr.FullName += "Runway " + appr.Runway
	}

	/*
		   Extract approach heading (now unused)
		for _, r := range recs {
			if r.waypointDescription[3] == 'F' &&
				strings.TrimSpace(string(r.outboundMagneticCourse)) != "" {
				hdg := parseInt(r.outboundMagneticCourse)
				appr.ApproachHeading = float32(hdg) / 10
			}
		}
	*/

	markTBarNoPT(transitions, recs, fixes, navaids)

	if len(transitions) == 1 {
		appr.Waypoints = []av.WaypointArray{transitions[""]}
	} else {
		base := transitions[""]

		for t, w := range util.SortedMap(transitions) {
			if t != "" {
				sp := spliceTransition(w, base)
				if sp == nil {
					//fmt.Printf("%s [%s] [%s]: mismatching fixes for %s transition\n",
					//recs[0].icao, WaypointArray(w).Encode(), WaypointArray(base).Encode(), t)
				} else {
					appr.Waypoints = append(appr.Waypoints, sp)
				}
			}
		}
	}

	return &appr
}

// parseHoldingPattern extracts a holding pattern from an EP holding pattern
// record (4.1.5).
func parseHoldingPattern(line []byte) (av.Hold, bool) {
	// Ignore continuation records
	continuation := line[38]
	if continuation != '0' && continuation != '1' {
		return av.Hold{}, false
	}

	var h av.Hold

	// Fix identifier (columns 30-34)
	h.Fix = strings.TrimSpace(string(line[29:34]))
	if h.Fix == "" {
		return av.Hold{}, false
	}

	// Inbound holding course (columns 40-43)
	courseStr := string(line[39:43])
	if strings.HasSuffix(courseStr, "T") {
		// True bearing - store as-is per design decision
		// Conversion to magnetic will be done at point of use
		if !empty(line[39:42]) {
			h.InboundCourse = math.MagneticHeading(parseInt(line[39:42]))
		}
	} else if !empty(line[39:43]) {
		h.InboundCourse = math.MagneticHeading(float32(parseInt(line[39:43])) / 10.0)
	}

	// Turn direction (column 44)
	switch line[43] {
	case 'L':
		h.TurnDirection = av.TurnLeft
	case 'R':
		h.TurnDirection = av.TurnRight
	default:
		return av.Hold{}, false // Turn direction is required
	}

	// Leg length (columns 45-47) - distance based
	if !empty(line[44:47]) {
		h.LegLengthNM = float32(parseInt(line[44:47])) / 10.0
	}

	// Leg time (columns 48-49) - time based
	if !empty(line[47:49]) {
		h.LegMinutes = float32(parseInt(line[47:49])) / 10.0
	}

	// Minimum altitude (columns 50-54) and aximum altitude (columns 55-59)
	if !empty(line[49:54]) {
		h.MinimumAltitude = parseAltitude(line[49:54])
	}
	if !empty(line[54:59]) {
		h.MaximumAltitude = parseAltitude(line[54:59])
	}

	// Holding speed (columns 60-62)
	if !empty(line[59:62]) {
		h.HoldingSpeed = parseInt(line[59:62])
	}

	return h, true
}

// extractHoldsFromSSA extracts Hold records from procedure waypoints (HF, HA, HM path terminators)
// procName is the procedure identifier (e.g., "ILS06", "CAMRN5")
// procType is the procedure type (e.g., "IAP", "STAR", "SID")
func extractHoldsFromSSA(rec ssaRecord, procName, procType string) (av.Hold, bool) {
	// Only extract from HF, HA, HM path terminators
	if rec.pathAndTermination != "HF" && rec.pathAndTermination != "HA" && rec.pathAndTermination != "HM" {
		return av.Hold{}, false
	}

	var h av.Hold
	h.Fix = rec.fix
	if h.Fix == "" {
		return av.Hold{}, false
	}

	// Turn direction
	if rec.turnDirection == 'R' {
		h.TurnDirection = av.TurnRight
	} else if rec.turnDirection == 'L' {
		h.TurnDirection = av.TurnLeft
	} else {
		return av.Hold{}, false // Turn direction is required
	}

	// Inbound magnetic course (from outboundMagneticCourse field per ARINC-424)
	if !empty(rec.outboundMagneticCourse) {
		h.InboundCourse = math.MagneticHeading(float32(parseInt(rec.outboundMagneticCourse)) / 10.0)
	}

	// Leg length or leg time (from routeDistance field)
	if !empty(rec.routeDistance) {
		if rec.routeDistance[0] == 'T' {
			// Time-based: "T" followed by time in tenths of minutes
			h.LegMinutes = float32(parseInt(rec.routeDistance[1:])) / 10.0
		} else {
			// Distance-based: nautical miles in tenths
			h.LegLengthNM = float32(parseInt(rec.routeDistance)) / 10.0
		}
	}

	// Altitude restrictions
	if !empty(rec.alt0) {
		h.MinimumAltitude = parseAltitude(rec.alt0)
	}
	if !empty(rec.alt1) {
		h.MaximumAltitude = parseAltitude(rec.alt1)
	}

	// Speed restriction
	if !empty(rec.speed) {
		h.HoldingSpeed = parseInt(rec.speed)
	}

	// Set procedure association (just the name, not the type)
	if procName != "" {
		h.Procedure = procName
	}

	return h, true
}

// addClassAirspaceSector adds a sector of Class B, C, or D airspace (4.1.17)
// to the airspace it is part of. A sector's name may follow the airspace's
// with its area, as in "NEW YORK AREA B".
func (r *ARINC424Result) addClassAirspaceSector(recs [][]byte) {
	var airspace map[string][]av.AirspaceVolume
	switch recs[0][8] { // 5.213
	case 'T':
		airspace = r.BravoAirspace
	case 'A':
		airspace = r.CharlieAirspace
	case 'Z':
		airspace = r.DeltaAirspace
	default:
		return
	}

	first := recs[0]
	name := strings.TrimSpace(string(first[93:123]))
	if i := strings.LastIndex(name, " AREA "); i != -1 && !strings.Contains(name[i+len(" AREA "):], " ") {
		name = name[:i]
	}

	// Limits above ground level are relative to the airport the airspace is
	// centered on; surface areas start at zero so that they include
	// everything under them.
	elevation := r.Airports[av.ICAOAirportCode(strings.TrimSpace(string(first[9:14])))].Elevation
	limit := func(s []byte, unit byte) int {
		alt, agl := parseAirspaceLimit(s, unit)
		if agl && alt != 0 {
			alt += elevation
		}
		return alt
	}

	vertices := parseAirspaceBoundary(recs)
	bounds := math.Extent2DFromP2LLs(vertices)
	airspace[name] = append(airspace[name], av.AirspaceVolume{
		Id:            name[:min(len(name), 7)],
		Description:   name,
		Type:          av.AirspaceVolumePolygon,
		Floor:         limit(first[81:86], first[86]),
		Ceiling:       limit(first[87:92], first[92]),
		Vertices:      vertices,
		PolygonBounds: &bounds,
	})
}

// addSpecialUseAirspaceSector adds a sector of a restrictive airspace record
// (4.1.18) to its special use airspace. Each area's sectors are consecutive.
func (r *ARINC424Result) addSpecialUseAirspaceSector(recs [][]byte) {
	first := recs[0]
	typ := SpecialUseAirspaceType(first[8])
	designation := strings.TrimSpace(string(first[9:19]))
	if n := len(r.SpecialUseAirspace); n == 0 || r.SpecialUseAirspace[n-1].Type != typ ||
		r.SpecialUseAirspace[n-1].Designation != designation {
		r.SpecialUseAirspace = append(r.SpecialUseAirspace, SpecialUseAirspace{Type: typ, Designation: designation})
	}

	name := strings.TrimSpace(string(first[93:123]))
	floor, floorAGL := parseAirspaceLimit(first[81:86], first[86])
	ceiling, ceilingAGL := parseAirspaceLimit(first[87:92], first[92])
	vertices := parseAirspaceBoundary(recs)
	bounds := math.Extent2DFromP2LLs(vertices)

	sua := &r.SpecialUseAirspace[len(r.SpecialUseAirspace)-1]
	sua.Volumes = append(sua.Volumes, SpecialUseAirspaceVolume{
		AirspaceVolume: av.AirspaceVolume{
			Id:            designation[:min(len(designation), 7)],
			Description:   name,
			Type:          av.AirspaceVolumePolygon,
			Floor:         floor,
			Ceiling:       ceiling,
			Vertices:      vertices,
			PolygonBounds: &bounds,
		},
		FloorAGL:           floorAGL,
		CeilingAGL:         ceilingAGL,
		ActiveContinuously: first[26] == 'C',
	})
}

// parseAirspaceLimit returns an airspace's floor or ceiling in feet (5.121)
// and whether it is above ground level rather than mean sea level (5.133).
// The ground is zero feet above it; an unlimited ceiling is UnlimitedCeiling.
func parseAirspaceLimit(s []byte, unit byte) (int, bool) {
	switch string(s) {
	case "GND  ":
		return 0, true
	case "UNLTD":
		return UnlimitedCeiling, false
	default:
		return parseAltitude(s), unit == 'A'
	}
}

// parseAirspaceBoundary returns the polygon traced by an airspace sector's
// records. Each record's boundary via (5.118) gives the path from its
// position to the next record's, or back to the first record's from the last
// one: a great circle or rhumb line, which are straight lines at the scale of
// these airspaces, or an arc around the record's arc origin. A circle around
// the arc origin is a sector's only record.
func parseAirspaceBoundary(recs [][]byte) []math.Point2LL {
	position := func(rec []byte) math.Point2LL { return parseLatLong(rec[32:41], rec[41:51]) }

	var vertices []math.Point2LL
	for i, rec := range recs {
		via := rec[30]
		if via != 'C' {
			vertices = append(vertices, position(rec))
		}
		if via != 'C' && via != 'L' && via != 'R' {
			continue
		}

		origin := parseLatLong(rec[51:60], rec[60:70])
		radius := float32(parseInt(rec[70:74])) / 10
		nmPerLongitude := math.NMPerLongitudeAt(origin)
		from, sweep := float32(0), float32(360)
		if via != 'C' {
			from = float32(math.Heading2LL(origin, position(rec), nmPerLongitude))
			to := float32(math.Heading2LL(origin, position(recs[(i+1)%len(recs)]), nmPerLongitude))
			if via == 'R' {
				sweep = math.NormalizeHeading(to - from)
			} else {
				sweep = -math.NormalizeHeading(from - to)
			}
		}

		// An arc's endpoints are its record's position and the next one's,
		// so only the points between them are added. Points are about two
		// degrees apart.
		n := int(math.Ceil(math.Abs(sweep) / 2))
		start := util.Select(via == 'C', 0, 1)
		for j := start; j < n; j++ {
			hdg := math.TrueHeading(math.NormalizeHeading(from + sweep*float32(j)/float32(n)))
			vertices = append(vertices, math.Offset2LL(origin, hdg, radius, nmPerLongitude))
		}
	}
	return vertices
}
