// aviation/overflight.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"slices"

	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// Overflight

type Overflight struct {
	Waypoints           WaypointArray               `json:"waypoints"`
	InitialAltitudes    util.SingleOrArray[int]     `json:"initial_altitude"`
	CruiseAltitudes     util.SingleOrArray[int]     `json:"cruise_altitude"`
	AssignedAltitudes   util.SingleOrArray[float32] `json:"assigned_altitude"`
	InitialSpeed        Airspeed                    `json:"initial_speed"`
	AssignedSpeed       Airspeed                    `json:"assigned_speed"`
	SpeedRestriction    SpeedRestriction            `json:"speed_restriction"`
	InitialController   ControlPosition             `json:"initial_controller"`
	Scratchpad          string                      `json:"scratchpad"`
	SecondaryScratchpad string                      `json:"secondary_scratchpad"`
	Description         string                      `json:"description"`
	IsRNAV              bool                        `json:"is_rnav"`
	Airlines            []OverflightAirline         `json:"airlines"`
	TypeOfFlightString  string                      `json:"flight_type"`
	TypeOfFlight        TypeOfFlight                // set via TypeOfFlightString

	FlightStripDisplayRoute string `json:"flight_strip_route"`

	// ERAM gives the data block entries the flight arrives with; ERAM
	// facilities only.
	ERAM *ERAMEntries `json:"eram"`
}

type OverflightAirline struct {
	AirlineSpecifier
	DepartureAirport ICAOAirportCode `json:"departure_airport"`
	ArrivalAirport   ICAOAirportCode `json:"arrival_airport"`
}

// AssignedAltitudeAt returns the altitude assigned to an overflight that
// spawns at its i'th initial altitude, or 0 if it has none.
func (of *Overflight) AssignedAltitudeAt(i int) float32 {
	return spawnAssignedAltitude(of.AssignedAltitudes, i)
}

func (of *Overflight) Finalize(db Database, nmPerLongitude float32, magneticVariation float32,
	airports map[ICAOAirportCode]*Airport, controlPositions map[ControlPosition]*Controller, checkScratchpad func(string) bool,
	e *util.ErrorLogger) {
	defer e.CheckDepth(e.CurrentDepth())
	if len(of.Waypoints) < 2 {
		e.ErrorString(`must provide at least two "waypoints" for overflight`)
		return
	}

	of.Waypoints = of.Waypoints.InitializeLocations(db, nmPerLongitude, magneticVariation, false, e)
	if len(of.Waypoints) == 0 {
		// InitializeLocations returns an empty route only if every waypoint
		// names an airway. takeAirways logged an error for that.
		return
	}

	of.Waypoints[len(of.Waypoints)-1].MergeActions(WaypointActions{Delete: true})
	of.Waypoints[len(of.Waypoints)-1].SetFlyOver(true)

	of.Waypoints.CheckOverflight(e, controlPositions, checkScratchpad)
	checkFlightStripRoute(of.FlightStripDisplayRoute, e)

	if len(of.Airlines) == 0 {
		e.ErrorString(`must specify at least one airline in "airlines"`)
	}
	for i := range of.Airlines {
		of.Airlines[i].Check(db, e)

		if of.Airlines[i].DepartureAirport == "" {
			e.ErrorString(`must specify "departure_airport"`)
		} else if _, ok := airports[of.Airlines[i].DepartureAirport]; !ok {
			if err := db.CheckAirport("departure", of.Airlines[i].DepartureAirport); err != nil {
				e.Error(err)
			}
		}

		if of.Airlines[i].ArrivalAirport == "" {
			e.ErrorString(`must specify "arrival_airport"`)
		} else if _, ok := airports[of.Airlines[i].ArrivalAirport]; !ok {
			if err := db.CheckAirport("arrival", of.Airlines[i].ArrivalAirport); err != nil {
				e.Error(err)
			}
		}
	}

	if len(of.InitialAltitudes) == 0 {
		e.ErrorString(`must specify at least one "initial_altitude"`)
	}
	checkAssignedAltitudes(of.AssignedAltitudes, of.InitialAltitudes, e)

	if of.InitialSpeed.IsZero() {
		e.ErrorString(`must specify "initial_speed"`)
	} else {
		checkSpeed(e, `"initial_speed"`, of.InitialSpeed)
	}

	if !of.AssignedSpeed.IsZero() {
		checkSpeed(e, `"assigned_speed"`, of.AssignedSpeed)
		if of.AssignedSpeed.IsMach && slices.ContainsFunc(of.InitialAltitudes, func(alt int) bool { return alt < MachTransitionAltitude }) {
			e.ErrorString(`"assigned_speed": a Mach number may only be assigned at FL240 and above`)
		}
	}

	if !of.SpeedRestriction.IsZero() {
		checkSpeedRange(e, of.SpeedRestriction)
	}
	airlines := util.MapSlice(of.Airlines, func(al OverflightAirline) routedAirline {
		return routedAirline{al.AirlineSpecifier, al.DepartureAirport, al.ArrivalAirport}
	})
	checkAirlineSpeeds(db, airlines, speedFloor(of.SpeedRestriction, of.Waypoints), e)
	checkAirlineCeilings(db, airlines, of.InitialAltitudes, e)

	if of.InitialController == "" {
		e.ErrorString(`Must specify "initial_controller".`)
	} else if _, ok := controlPositions[of.InitialController]; !ok {
		e.ErrorString(`controller %q not found for "initial_controller"`, of.InitialController)
	}

	if !checkScratchpad(of.Scratchpad) {
		e.ErrorString("%s: invalid scratchpad", of.Scratchpad)
	}
	if !checkScratchpad(of.SecondaryScratchpad) {
		e.ErrorString("%s: invalid secondary scratchpad", of.SecondaryScratchpad)
	}

	if of.ERAM != nil {
		of.ERAM.CheckInbound(len(of.AssignedAltitudes) > 0, of.Scratchpad, of.SecondaryScratchpad, e)
	}

	switch of.TypeOfFlightString {
	case "", "overflight":
		of.TypeOfFlight = FlightTypeOverflight
	case "departure":
		of.TypeOfFlight = FlightTypeDeparture
	case "arrival":
		of.TypeOfFlight = FlightTypeArrival
	default:
		e.ErrorString(`%s: unknown "flight_type" value. Options: "departure", "arrival", "overflight".`,
			of.TypeOfFlightString)
	}

}
