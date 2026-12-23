// speech/stt/context.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"maps"
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/speech"
)

// Aircraft holds context for a single aircraft for STT processing. Zero
// means "unknown"/"none" throughout, so the JSON tags omit empty values:
// this struct is logged verbatim with every transmission and stored in the
// test corpus, where zeroes are pure noise.
type Aircraft struct {
	Callsign                  string
	LastAddressed             bool                         `json:",omitempty"` // Most recent recipient on the user's TCW frequency
	LastHeard                 bool                         `json:",omitempty"` // The pilot the user heard transmit last
	AircraftType              string                       `json:",omitempty"` // Aircraft type code (e.g., "C172", "BE36")
	Fixes                     map[string]string            `json:",omitempty"` // spoken name -> fix ID
	CandidateApproaches       map[string]string            `json:",omitempty"` // canonical name ("RNAV Z Runway 28R") -> approach ID
	CandidateVisualApproaches map[string]string            `json:",omitempty"` // spoken name -> runway ID for active plain visual approaches
	ApproachFixes             map[string]map[string]string `json:",omitempty"` // approach ID -> (spoken name -> fix ID), with the STAR's transition to its runway
	ReportingPoints           map[string]string            `json:",omitempty"` // spoken name -> identifier, for the expected charted visual's reporting points ahead
	AssignedApproach          string                       `json:",omitempty"` // ID of the approach the aircraft expects: an approach ID as in CandidateApproaches, or "_VIS" and the runway for a plain visual approach
	ExpectedDirectFix         string                       `json:",omitempty"` // Fix the controller said to "expect direct" (if any)
	DepartureAirport          string                       `json:",omitempty"` // Airport the aircraft departed, unless it is also the destination; never a direct target
	ArrivalAirport            string                       `json:",omitempty"` // Airport the aircraft flies to
	SID                       string                       `json:",omitempty"`
	STAR                      string                       `json:",omitempty"`
	Route                     []string                     `json:",omitempty"` // Ordered route waypoint fix names (full route, no truncation)
	RouteWaypoints            []Waypoint                   `json:",omitempty"` // The fixes of Route that could be located, in order
	ApproachWaypoints         [][]Waypoint                 `json:",omitempty"` // The named fixes of each transition of the assigned approach, in order
	Position                  math.Point2LL                `json:",omitzero"`  // Where the aircraft is
	HeadingLeg                bool                         `json:",omitempty"` // Flying a heading leg of a procedure, like a SID's after the climb off the runway
	Altitude                  int                          `json:",omitempty"` // Current altitude in feet
	Heading                   int                          `json:",omitempty"` // Current magnetic heading in degrees (0 if unknown)
	IAS                       int                          `json:",omitempty"` // Current indicated airspeed in knots (0 if unknown)
	Speed                     int                          `json:",omitempty"` // Ground speed in knots, in a context from before it had the indicated airspeed
	AssignedAltitude          int                          `json:",omitempty"` // Controller-assigned altitude in feet (0 if none)
	AssignedHeading           int                          `json:",omitempty"` // Controller-assigned heading in degrees (0 if none)
	AssignedSpeed             av.Airspeed                  `json:",omitzero"`  // Controller-assigned speed in knots or Mach (zero if none)
	State                     string                       `json:",omitempty"` // "departure", "arrival", "cleared approach", "overflight", "vfr flight following"
	DepartedHere              bool                         `json:",omitempty"` // The aircraft took off in the sim, so it may still be climbing out
	VFR                       bool                         `json:",omitempty"` // The flight plan's rules are VFR
	ControllerFrequency       string                       `json:",omitempty"` // Current controller position the aircraft is tuned to
	TrackingController        string                       `json:",omitempty"` // Controller tracking this aircraft (from flight plan)
	TrackedByUser             bool                         `json:",omitempty"` // The user's TCW has the track, so it has not been handed off
	AddressingForm            sim.CallsignAddressingForm   `json:",omitempty"` // How this aircraft was addressed (based on which key matched)
	LAHSORunways              []string                     `json:",omitempty"` // Runways that intersect the approach runway (for LAHSO matching)
	WaitingForGoAhead         bool                         `json:",omitempty"` // A VFR pilot made an abbreviated request and waits for "go ahead"
	RequestedApproach         string                       `json:",omitempty"` // ID of the approach the pilot asks for, in the form of AssignedApproach
	FieldInSight              bool                         `json:",omitempty"` // The pilot reported the airport in sight
	ReportingPointInSight     string                       `json:",omitempty"` // Identifier of the expected charted visual's reporting point that the pilot reported in sight
	RequestedVisualApproach   bool                         `json:",omitempty"` // The pilot asked for the visual approach with the airport in sight
	TrafficInSight            []string                     `json:",omitempty"` // Callsigns of the traffic the pilot reported in sight, oldest first
}

// Waypoint is a fix of an aircraft's route or of its assigned approach.
type Waypoint struct {
	Fix      string
	Location math.Point2LL
	IAF      bool `json:",omitempty"`
	IF       bool `json:",omitempty"`
	FAF      bool `json:",omitempty"`
}

// ApproachWaypoints returns the named fixes of each transition of an
// approach, in order.
func ApproachWaypoints(appr *av.Approach) [][]Waypoint {
	var transitions [][]Waypoint
	for _, wps := range appr.Waypoints {
		var transition []Waypoint
		for _, wp := range wps {
			if av.IsNamedFix(wp.Fix) {
				transition = append(transition, Waypoint{Fix: wp.Fix, Location: wp.Location, IAF: wp.IAF(), IF: wp.IF(), FAF: wp.FAF()})
			}
		}
		transitions = append(transitions, transition)
	}
	return transitions
}

// Flight states, as BuildAircraftContext sets them in Aircraft.State.
const (
	stateDeparture       = "departure"
	stateArrival         = "arrival"
	stateClearedApproach = "cleared approach"
	stateOverflight      = "overflight"
	stateVFR             = "vfr flight following"
)

// StateForPhase returns the State of an aircraft in the given phase of
// flight, cleared for an approach or not, as of when the controller speaks
// to it.
func StateForPhase(phase nav.FlightPhase, clearedApproach bool) string {
	switch {
	case phase == nav.PhaseDeparture:
		return stateDeparture
	case phase == nav.PhaseEnroute:
		return stateOverflight
	case clearedApproach:
		return stateClearedApproach
	default:
		return stateArrival
	}
}

// DecodeFromState decodes a transcript using the simulation state directly.
// It builds the aircraft context internally from the provided state.
// Only tracks on the user's frequency (ControllerFrequency) are included in the context.
func (t *Transcriber) DecodeFromState(state *sim.UserState, userTCW sim.TCW, transcript string) (string, error) {
	return t.DecodeTranscript(t.BuildAircraftContext(state, userTCW), transcript, "")
}

// BuildAircraftContext creates the STT aircraft context from simulation state.
func (t *Transcriber) BuildAircraftContext(
	state *sim.UserState,
	userTCW sim.TCW,
) map[string]Aircraft {
	acCtx := make(map[string]Aircraft)
	lastAddressedCallsign := string(state.LastSTTCallsigns[userTCW])

	for _, ac := range state.OnFrequency {
		if !state.TCWControlsPosition(userTCW, ac.ControllerFrequency) {
			continue
		}
		// The flight plan is that of the aircraft's track, if radar sees it
		// and the track is associated. The controller works from it, so its
		// aircraft type is the one the controller uses. A VFR pilot who has
		// called for flight following has none yet.
		var fp *sim.FlightPlan
		if trk, ok := state.Tracks[ac.ADSBCallsign]; ok {
			fp = trk.FlightPlan
		}
		aircraftType := ac.AircraftType
		if fp != nil {
			aircraftType = fp.AircraftType
		}

		sttAc := Aircraft{
			Callsign:            string(ac.ADSBCallsign),
			LastAddressed:       lastAddressedCallsign == string(ac.ADSBCallsign),
			Altitude:            int(ac.Altitude),
			Heading:             int(ac.Heading),
			IAS:                 int(ac.IAS),
			AssignedHeading:     ac.AssignedHeading,
			AssignedSpeed:       ac.AssignedSpeed,
			ControllerFrequency: string(ac.ControllerFrequency),
			AircraftType:        aircraftType,
			Route:               ac.RouteFixes,
			ExpectedDirectFix:   ac.ExpectedDirectFix,
			Position:            ac.Position,
			HeadingLeg:          ac.OnHeadingLeg,
			DepartedHere:        ac.DepartedHere,
			ArrivalAirport:      string(ac.ArrivalAirport),

			WaitingForGoAhead:       ac.WaitingForGoAhead,
			RequestedApproach:       ac.ApproachRequest,
			FieldInSight:            ac.FieldInSight,
			ReportingPointInSight:   ac.ReportingPointInSight,
			RequestedVisualApproach: ac.RequestedVisualApproach,
			// Only a flight that took off in the sim has a SID, and it
			// keeps it while it climbs, even once it expects an approach.
			SID:  ac.SID,
			STAR: ac.STAR,
		}
		for _, traffic := range ac.TrafficInSight {
			sttAc.TrafficInSight = append(sttAc.TrafficInSight, string(traffic))
		}
		for _, fix := range ac.RouteFixes {
			if p, ok := state.Locate(fix); ok {
				sttAc.RouteWaypoints = append(sttAc.RouteWaypoints, Waypoint{Fix: fix, Location: p})
			}
		}
		if ac.DepartureAirport != ac.ArrivalAirport {
			sttAc.DepartureAirport = string(ac.DepartureAirport)
		}

		// Add tracking controller and assigned altitude from the flight plan.
		if fp != nil {
			sttAc.TrackingController = string(fp.TrackingController)
			sttAc.TrackedByUser = state.TCWControlsPosition(userTCW, fp.TrackingController)
			sttAc.AssignedAltitude = fp.AssignedAltitude
			sttAc.VFR = fp.Rules == av.FlightRulesVFR
		}

		sttAc.Fixes = spokenFixes(ac.Fixes)

		if len(ac.ReportingPoints) > 0 {
			sttAc.ReportingPoints = make(map[string]string)
			for _, rp := range ac.ReportingPoints {
				for _, name := range rp.Names {
					sttAc.ReportingPoints[strings.ToLower(name)] = rp.Id
				}
			}
		}

		if fp == nil && ac.RequestedFlightFollowing {
			sttAc.State = stateVFR
		} else {
			sttAc.State = StateForPhase(ac.Phase, ac.ClearedForApproach)
		}

		// Arrivals, and flights to an airport of the scenario, can be given
		// its approaches.
		ap, landsHere := state.Airports[ac.ArrivalAirport]
		if ac.ArrivalAirport != "" && (ac.Phase == nav.PhaseArrival || landsHere) {
			sttAc.CandidateApproaches = make(map[string]string)
			sttAc.CandidateVisualApproaches = make(map[string]string)
			sttAc.ApproachFixes = make(map[string]map[string]string)
			// An approach the aircraft can be given, with its fixes and those
			// of the aircraft's STAR's transition to its runway, which leads
			// onto it.
			addApproach := func(code string, appr *av.Approach) {
				sttAc.CandidateApproaches[appr.FullName] = code
				approachFixes := make(map[string]string)
				for _, wps := range appr.Waypoints {
					for _, wp := range wps {
						if av.IsNamedFix(wp.Fix) && namedByControllers(wp.Fix) {
							approachFixes[speech.GetFixTelephony(wp.Fix)] = wp.Fix
						}
					}
				}
				for _, fix := range ac.STARRunwayFixes[appr.Runway] {
					if namedByControllers(fix) {
						approachFixes[speech.GetFixTelephony(fix)] = fix
					}
				}
				if len(approachFixes) > 0 {
					sttAc.ApproachFixes[code] = approachFixes
				}
			}
			sttAc.AssignedApproach = ac.ApproachId
			if landsHere {
				// The approach the aircraft expects is one it can be given even
				// if its runway isn't in use, as one a pilot asks for may not be.
				if appr, ok := ap.Approaches[ac.ApproachId]; ok {
					sttAc.ApproachWaypoints = ApproachWaypoints(appr)
					addApproach(ac.ApproachId, appr)
				}
				// Add active approaches for the arrival airport
				for _, rwy := range state.ActiveArrivalRunways(ac.ArrivalAirport) {
					for _, phrase := range visualApproachTelephonyVariants(string(rwy)) {
						sttAc.CandidateVisualApproaches[phrase] = string(rwy)
					}

					for code, appr := range ap.Approaches {
						if appr.Runway == rwy {
							addApproach(code, appr)
						}
					}
					for _, r := range av.IntersectingRunways(db.Lookups{}, ac.ArrivalAirport, rwy, state.NmPerLongitude, 0.5) {
						sttAc.LAHSORunways = append(sttAc.LAHSORunways, string(r))
					}
				}
			}
		}

		// Key by telephony (spoken callsign). Use the true CWT category
		// from the aircraft performance DB rather than the NAS flight plan,
		// since the user may have changed the flight plan's aircraft type.
		telephony := speech.GetCallsignSpoken(string(ac.ADSBCallsign),
			db.DB.AircraftPerformance[ac.AircraftType].Category.CWT)

		// Default addressing form is full callsign
		sttAc.AddressingForm = sim.AddressingFormFull
		acCtx[telephony] = sttAc

		// For GA callsigns (N-prefix), also add type-based addressing variants
		if addresses := typeAddresses(string(ac.ADSBCallsign), sttAc.AircraftType); len(addresses) > 0 {
			// Create a copy with TypeTrailing3 addressing form.
			// Bake /T into the callsign so downstream code gets it automatically.
			typeAc := sttAc
			typeAc.Callsign += "/T"
			typeAc.AddressingForm = sim.AddressingFormTypeTrailing3
			typeAc.LastAddressed = lastAddressedCallsign == typeAc.Callsign
			for _, address := range addresses {
				acCtx[address] = typeAc
			}
		}
	}

	return acCtx
}

// spokenFixes returns the names that a controller may say for the fixes,
// from the pronunciation files, as a map from name to fix.
func spokenFixes(fixes []string) map[string]string {
	spoken := make(map[string]string)
	for _, fix := range fixes {
		if !namedByControllers(fix) {
			continue
		}
		// For 4-letter ICAO airports, add all telephony variants so STT can match any of them.
		// For 3-letter identifiers, prefer navaid lookup (via GetFixTelephony) since these
		// are typically VORs, not airports. This avoids collisions where a 3-letter VOR
		// identifier matches a foreign airport ICAO code.
		if len(fix) == 4 {
			if variants := speech.GetAirportTelephonyVariants(fix); len(variants) > 0 {
				for _, variant := range variants {
					spoken[variant] = fix
				}
				continue
			}
		}
		spoken[speech.GetFixTelephony(fix)] = fix
	}
	return spoken
}

// namedByControllers reports whether a controller can name the fix: a
// computer navigation fix is only for GPS receivers (AIM 1-1-17).
func namedByControllers(fix string) bool {
	if db.DB == nil {
		return true
	}
	f, ok := db.DB.Fixes[fix]
	return !ok || !f.CNF
}

// typeAddresses returns the ways to address a GA aircraft by its type and
// the last three characters of its callsign, like "skyhawk 3 alpha bravo".
func typeAddresses(callsign, acType string) []string {
	if !strings.HasPrefix(callsign, "N") || acType == "" {
		return nil
	}
	trailing3 := speech.GetTrailing3Spoken(callsign)
	if trailing3 == "" {
		return nil
	}
	var addresses []string
	for _, typeSpoken := range speech.GetACTypePronunciations(acType) {
		// A type name with a number in it could be taken for another
		// callsign.
		if !strings.ContainsAny(typeSpoken, "0123456789") {
			addresses = append(addresses, typeSpoken+" "+trailing3)
		}
	}
	return addresses
}

// UpdateSpokenNames returns a recorded context with the names that the
// pronunciation files give its fixes and aircraft types now. A recorded
// context holds the names from the time of its transmission.
func UpdateSpokenNames(aircraft map[string]Aircraft) map[string]Aircraft {
	// ids returns the fixes of a map from spoken name to fix, in a fixed
	// order.
	ids := func(spoken map[string]string) []string {
		return slices.Compact(slices.Sorted(maps.Values(spoken)))
	}
	// Whether the controller last spoke to each aircraft by its type.
	lastAddressedByType := make(map[string]bool)
	for _, ac := range aircraft {
		if ac.AddressingForm == sim.AddressingFormTypeTrailing3 && ac.LastAddressed {
			lastAddressedByType[strings.TrimSuffix(ac.Callsign, "/T")] = true
		}
	}

	updated := make(map[string]Aircraft, len(aircraft))
	for _, name := range slices.Sorted(maps.Keys(aircraft)) {
		ac := aircraft[name]
		// The entries by type are made again from the one by callsign.
		if ac.AddressingForm == sim.AddressingFormTypeTrailing3 {
			continue
		}
		if len(ac.Fixes) > 0 {
			ac.Fixes = spokenFixes(ids(ac.Fixes))
		}
		if len(ac.ApproachFixes) > 0 {
			approachFixes := make(map[string]map[string]string, len(ac.ApproachFixes))
			for approach, fixes := range ac.ApproachFixes {
				approachFixes[approach] = make(map[string]string, len(fixes))
				for _, fix := range ids(fixes) {
					if namedByControllers(fix) {
						approachFixes[approach][speech.GetFixTelephony(fix)] = fix
					}
				}
			}
			ac.ApproachFixes = approachFixes
		}
		updated[name] = ac

		typeAc := ac
		typeAc.Callsign += "/T"
		typeAc.AddressingForm = sim.AddressingFormTypeTrailing3
		typeAc.LastAddressed = lastAddressedByType[ac.Callsign]
		for _, address := range typeAddresses(ac.Callsign, ac.AircraftType) {
			updated[address] = typeAc
		}
	}
	return updated
}

// visualApproachTelephonyVariants returns the ways a visual approach to a
// runway is spoken.
func visualApproachTelephonyVariants(rwy string) []string {
	spoken := speech.SpokenRunway(rwy)
	return []string{"visual runway " + spoken, "visual approach runway " + spoken, "visual " + spoken}
}
