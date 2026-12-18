// sim/nas.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

const UnsetSTARSListIndex = 0

type ERAMComputer struct {
	SquawkCodePool *av.EnrouteSquawkCodePool
	Identifier     string
}

type STARSComputer struct {
	Identifier       string
	FlightPlans      []*FlightPlan
	HoldForRelease   []*Aircraft
	AvailableIndices []int
}

func makeERAMComputer(fac string, loc *av.LocalSquawkCodePool) *ERAMComputer {
	ec := &ERAMComputer{
		SquawkCodePool: av.MakeEnrouteSquawkCodePool(loc),
		Identifier:     fac,
	}

	return ec
}

func (ec *ERAMComputer) CreateSquawk(r *rand.Rand) (av.Squawk, error) {
	return ec.SquawkCodePool.Get(r)
}

func (ec *ERAMComputer) ReturnSquawk(code av.Squawk) error {
	return ec.SquawkCodePool.Return(code)
}

// AssignSquawk allocates an enroute squawk code and assigns it to both the
// aircraft and NAS flight plan.
func (ec *ERAMComputer) AssignSquawk(ac *Aircraft, fp *FlightPlan, r *rand.Rand) error {
	sq, err := ec.CreateSquawk(r)
	if err != nil {
		return err
	}
	ac.Squawk = sq
	fp.AssignedSquawk = sq
	return nil
}

func makeSTARSComputer(id string) *STARSComputer {
	sc := &STARSComputer{
		Identifier:       id,
		AvailableIndices: make([]int, 99),
	}

	for i := range 99 {
		sc.AvailableIndices[i] = i + 1
	}
	return sc
}

// TrackCoast is the coast of a track whose target the tracker lost (STARS
// 2.15.2). For totalCoastTime the track moves on from its last report and
// shows "CST". Then it coasts out: its flight goes to the Coast/Suspend list
// or, if it is in hold or handoff, freezes as an unsupported data block.
type TrackCoast struct {
	Start      Time          // when the tracker lost the target
	LastReport av.RadarTrack // the target's last report before then
	CoastedOut bool
	Frozen     bool // frozen at its coasted-out position ("ZZ")
}

// totalCoastTime is how long a track coasts before it coasts out (DMS VSP
// TKTOTL default).
const totalCoastTime = 30 * time.Second

// coastTerminationInterval is how long a coasted-out flight stays in the
// Coast/Suspend list before its flight plan is terminated (DMS VSP TCFQC
// default). A suspended flight is not terminated.
const coastTerminationInterval = 10 * time.Minute

// IsCoasting reports whether the flight's track is coasting and has yet to
// coast out. Its flight plan is active, though no aircraft holds it.
func (fp *FlightPlan) IsCoasting() bool {
	return fp.Coast != nil && !fp.Coast.CoastedOut
}

// ownedWithoutTrack reports whether only the flight's owner may delete or
// activate its flight plan, though no track holds it: its track coasted, or
// it is suspended.
func (fp *FlightPlan) ownedWithoutTrack() bool {
	return fp.Coast != nil || fp.Suspended
}

// listCoastedOut puts a coasted-out flight that is not suspended in the
// Coast/Suspend list, where its flight plan is terminated after
// coastTerminationInterval.
func (fp *FlightPlan) listCoastedOut(now Time) {
	fp.Location = math.Point2LL{}
	fp.CoastSuspendTime = now
	fp.DeleteTime = now.Add(coastTerminationInterval)
}

// Position returns where the track is at t: the last report moved along its
// heading at its ground speed, until it coasts out.
func (c *TrackCoast) Position(t Time, magneticVariation float32) math.Point2LL {
	d := min(t.Sub(c.Start), totalCoastTime)
	nm := c.LastReport.Groundspeed * float32(d.Hours())
	return math.Offset2LL(c.LastReport.Location, math.MagneticToTrue(c.LastReport.Heading, magneticVariation), nm)
}

// CoastedOutPosition returns where the track coasted out.
func (c *TrackCoast) CoastedOutPosition(magneticVariation float32) math.Point2LL {
	return c.Position(c.Start.Add(totalCoastTime), magneticVariation)
}

// tracksCoast reports whether the track of the flight coasts when the
// tracker loses its target. STARS tracks coast. The flight plan of a virtual
// controller's flight is deleted instead, since no one would terminate it.
func (s *Sim) tracksCoast(fp *FlightPlan) bool {
	if db.DB.IsARTCC(s.State.Facility) {
		return false
	}
	return fp.Suspended || !s.virtuallyTracked(fp)
}

// virtuallyTracked reports whether a virtual controller, or no local one,
// tracks the flight.
func (s *Sim) virtuallyTracked(fp *FlightPlan) bool {
	return !s.State.IsLocalController(fp.TrackingController) || s.isVirtualController(fp.TrackingController)
}

// updateCoasts coasts out the tracks that have coasted for totalCoastTime.
// It deletes the flight plans of coasting or coasted-out flights that a
// virtual controller took in a handoff, as tracksCoast would have.
func (sc *STARSComputer) updateCoasts(s *Sim) {
	now := s.State.SimTime
	sc.FlightPlans = util.FilterSliceInPlace(sc.FlightPlans, func(fp *FlightPlan) bool {
		c := fp.Coast
		if c == nil {
			return true
		}
		if !fp.Suspended && s.virtuallyTracked(fp) {
			s.deleteFlightPlan(fp)
			return false
		}
		if !c.CoastedOut && now.Sub(c.Start) >= totalCoastTime {
			c.CoastedOut = true
			if fp.HoldState || fp.HandoffController != "" {
				// Table A-1 TRACK FREEZE STATE
				c.Frozen = true
				fp.Location = c.CoastedOutPosition(s.State.MagneticVariation)
			} else if !fp.Suspended {
				fp.listCoastedOut(now)
			}
		}
		return true
	})
}

func (sc *STARSComputer) ReleaseDeparture(callsign av.ADSBCallsign) error {
	idx := slices.IndexFunc(sc.HoldForRelease,
		func(ac *Aircraft) bool { return ac.ADSBCallsign == callsign })
	if idx == -1 {
		return av.ErrNoAircraftForCallsign
	}

	if sc.HoldForRelease[idx].Instructions.Release.Released {
		return ErrAircraftAlreadyReleased
	} else {
		sc.HoldForRelease[idx].Instructions.Release.Released = true
		return nil
	}
}

func (sc *STARSComputer) GetReleaseDepartures() []*Aircraft {
	return slices.Clone(sc.HoldForRelease)
}

func (sc *STARSComputer) AddHeldDeparture(ac *Aircraft) {
	sc.HoldForRelease = append(sc.HoldForRelease, ac)
}

// isRadarVisible reports whether the tracker keeps a track for ac. A
// surface tracking filter discards the reports of an unassociated target
// inside it unless the target squawks an SPC (DMS Table 6-10, p. 6-72).
func (s *Sim) isRadarVisible(ac *Aircraft) bool {
	if ac.IsAssociated() {
		return true
	}
	if spc, _ := ac.Squawk.IsSPC(); spc && ac.Mode != av.TransponderModeStandby {
		return true
	}
	filters := s.State.FacilityAdaptation.Filters
	return !filters.SurfaceTracking.Inside(ac.Position(), int(ac.Altitude()))
}

func (sc *STARSComputer) Update(s *Sim) {
	// Delete any dropped flight plans after the few minute delay has passed.
	sc.FlightPlans = util.FilterSlice(sc.FlightPlans, func(fp *FlightPlan) bool {
		if !fp.DeleteTime.IsZero() && s.State.SimTime.After(fp.DeleteTime) {
			// Return beacon code, list index
			s.deleteFlightPlan(fp)
			return false
		}
		return true
	})
	sc.updateCoasts(s)

	// In order: associating a track can hand it off and send it on course,
	// both of which draw random numbers, and adds to the flight plan list.
	for ac := range util.SortedMapValues(s.Aircraft) {
		if !ac.IsAirborne() || ac.Squawk == 0o1200 {
			continue
		}

		if !s.isRadarVisible(ac) {
			continue
		}

		inVolumes := func(f FilterRegions) bool {
			return f.Inside(ac.Position(), int(ac.Altitude()))
		}

		filters := s.State.FacilityAdaptation.Filters

		drop := func() bool {
			fp := ac.FlightPlan
			if fp == nil {
				fp = sc.lookupFlightPlanBySquawk(ac.Squawk)
			}
			// The arrival filter drops an arriving aircraft's plan, but not
			// the plan of a local flight still climbing out of its filter,
			// or a VFR plan that names no destination.
			if ac.Phase() == nav.PhaseArrival && (fp == nil || fp.ExitFix != "") &&
				!ac.Instructions.GoAround.WentAround && inVolumes(filters.ArrivalDrop) {
				return true
			} else if fp := ac.FlightPlan; fp != nil {
				if fp.LastLocalController != "" && s.State.IsExternalController(fp.TrackingController) &&
					inVolumes(filters.SecondaryDrop) {
					return true
				}
			}
			return false
		}()
		// Suspended flight plans are not eligible for automatic deletion (STARS 2.15.2).
		if ac.IsAssociated() && drop && !ac.FlightPlan.Suspended {
			fp := ac.DisassociateFlightPlan()
			fp.DeleteTime = s.State.SimTime.Add(4 * time.Minute) // hold it for a bit before deleting
			sc.FlightPlans = append(sc.FlightPlans, fp)
		} else if ac.IsUnassociated() && !drop { // unassociated--associate?
			fp := sc.lookupFlightPlanBySquawk(ac.Squawk)
			associate := func() bool {
				if ac.Mode == av.TransponderModeStandby {
					// No beacon code, so can't acquire.
					return false
				}

				if fp == nil {
					// No flight plan for the beacon code
					return false
				}

				if !fp.DeleteTime.IsZero() {
					// Don't auto-associate flight plans that have been dropped.
					return false
				}

				if inVolumes(filters.SurfaceTracking) {
					// Only an SPC target is visible inside the filter, and it
					// tags up once it leaves.
					return false
				}

				if fp.ManuallyCreated {
					// Always associate manually-created flight plans automatically
					return true
				}

				if ac.DepartedHere() {
					// Simulate delay in tagging up between the first time it's left the surface tracking filter.
					if !ac.DepartureFPAcquisitionTime.IsZero() && s.State.SimTime.After(ac.DepartureFPAcquisitionTime) {
						return true
					} else if ac.DepartureFPAcquisitionTime.IsZero() {
						ac.DepartureFPAcquisitionTime = s.State.SimTime.Add(8 * time.Second)
					}
					return false
				} else { // entered the sim in flight
					if inVolumes(filters.AutoAcquisition) {
						return true
					}
					// Inbound handoff from an external facility
					if (fp.HandoffController != "" && s.State.IsLocalController(fp.HandoffController)) ||
						// Handoff to a virtual controller
						s.State.IsLocalController(fp.TrackingController) {
						return true
					}
				}
				return false
			}()
			alertMissingFP := func() bool {
				if ac.Mode == av.TransponderModeStandby || ac.Squawk == 0o1200 || fp != nil {
					return false
				}
				// Only do the expensive inVolumes checks if they're actually necessary.
				return !ac.MissingFlightPlan && !inVolumes(filters.SurfaceTracking) && inVolumes(filters.Departure)
			}()

			if associate {
				if fp := sc.takeFlightPlanBySquawk(ac.Squawk); fp != nil {
					fp.OwningTCW = s.tcwForPosition(fp.TrackingController)

					if fp.ManuallyCreated {
						// If an aircraft tagged up on a manually created
						// FP, assume that they called and asked for flight
						// following and so are already on frequency.
						s.setControllerFrequency(ac, ControlPosition(fp.TrackingController))
					}
					if s.State.IsLocalController(fp.TrackingController) {
						fp.LastLocalController = fp.TrackingController
					}

					s.associateFlightPlan(ac, fp)

					s.eventStream.Post(Event{
						Type: FlightPlanAssociatedEvent,
						ACID: fp.ACID,
					})

					// If it was handed off virtual-to-virtual before the
					// track associated, send it on course now.
					if s.DeferredOnCourse[fp.ACID] {
						delete(s.DeferredOnCourse, fp.ACID)
						s.enqueueDepartOnCourse(ac.ADSBCallsign)
					}

					// Remove it from the released departures list
					sc.HoldForRelease = slices.DeleteFunc(sc.HoldForRelease,
						func(ac2 *Aircraft) bool { return ac.ADSBCallsign == ac2.ADSBCallsign })
				}
			} else if alertMissingFP {
				ac.MissingFlightPlan = true
			}
		}

		// FDAM processing: apply entry/exit actions for associated tracks.
		if ac.IsAssociated() && !s.FDAMSystemInhibited {
			s.processFDAMRegions(ac)
		}

		// Auto-handoff filter processing for associated tracks.
		if ac.IsAssociated() && !s.State.AutoHandoffSiteInhibited {
			s.processHandoffFilterRegions(ac)
		}
	}
}

// isLocalArrival reports whether STARS treats a flight from dep to arr as a
// local arrival: the sim is a TRACON's, it lands IFR flights at arr, and the
// same TRACON provides approach control at both airports.
func (s *Sim) isLocalArrival(dep, arr av.ICAOAirportCode) bool {
	if !db.DB.IsTRACON(s.State.Facility) || !s.State.LandsAt(arr, av.FlightRulesIFR) {
		return false
	}
	_, ok := sharedTRACON(dep, arr)
	return ok
}

// associateFlightPlan associates fp with ac's track. A departure plan whose
// exit fix is a local arrival airport becomes an arrival plan then, as STARS
// changes one when the flight is first acquired (DMS Table 4-4). A plan that
// a controller entered names its departure airport only by its entry fix.
func (s *Sim) associateFlightPlan(ac *Aircraft, fp *FlightPlan) {
	if fp.TypeOfFlight == av.FlightTypeDeparture {
		dep := fp.DepartureAirport
		if dep == "" {
			dep, _ = s.scenarioAirportForFix(fp.EntryFix)
		}
		if arr, ok := s.scenarioAirportForFix(fp.ExitFix); ok && s.isLocalArrival(dep, arr) {
			fp.TypeOfFlight = av.FlightTypeArrival
			fp.LocalArrival = true
		}
	}
	ac.AssociateFlightPlan(fp)
}

// scenarioAirportForFix returns the scenario's airport that a flight plan's
// entry or exit fix names.
func (s *Sim) scenarioAirportForFix(fix string) (av.ICAOAirportCode, bool) {
	for icao := range s.State.Airports {
		if db.AirportDisplayId(icao) == fix {
			return icao, true
		}
	}
	return "", false
}

func (sc *STARSComputer) lookupFlightPlanByACID(acid ACID) *FlightPlan {
	if idx := slices.IndexFunc(sc.FlightPlans,
		func(fp *FlightPlan) bool { return acid == fp.ACID }); idx != -1 {
		return sc.FlightPlans[idx]
	}
	return nil
}

func (sc *STARSComputer) takeFlightPlanByACID(acid ACID) *FlightPlan {
	if idx := slices.IndexFunc(sc.FlightPlans,
		func(fp *FlightPlan) bool { return acid == fp.ACID }); idx != -1 {
		fp := sc.FlightPlans[idx]
		sc.FlightPlans = append(sc.FlightPlans[:idx], sc.FlightPlans[idx+1:]...)
		return fp
	}
	return nil
}

func (sc *STARSComputer) lookupFlightPlanBySquawk(sq av.Squawk) *FlightPlan {
	if idx := slices.IndexFunc(sc.FlightPlans,
		func(fp *FlightPlan) bool { return sq == fp.AssignedSquawk }); idx != -1 {
		return sc.FlightPlans[idx]
	}
	return nil
}

func (sc *STARSComputer) takeFlightPlanBySquawk(sq av.Squawk) *FlightPlan {
	if idx := slices.IndexFunc(sc.FlightPlans,
		func(fp *FlightPlan) bool { return sq == fp.AssignedSquawk }); idx != -1 {
		fp := sc.FlightPlans[idx]
		sc.FlightPlans = slices.Delete(sc.FlightPlans, idx, idx+1)
		return fp
	}
	return nil
}

func (sc *STARSComputer) CreateFlightPlan(fp FlightPlan) (FlightPlan, error) {
	if fp2 := sc.lookupFlightPlanByACID(fp.ACID); fp2 != nil {
		return fp, ErrDuplicateACID
	}

	fp.ListIndex = sc.getListIndex()

	sc.FlightPlans = append(sc.FlightPlans, &fp)

	return fp, nil
}

func (sc *STARSComputer) getListIndex() int {
	if len(sc.AvailableIndices) == 0 {
		return UnsetSTARSListIndex
	}

	idx := sc.AvailableIndices[0]
	sc.AvailableIndices = sc.AvailableIndices[1:]
	return idx
}

func (sc *STARSComputer) returnListIndex(idx int) {
	if idx != UnsetSTARSListIndex {
		sc.AvailableIndices = append(sc.AvailableIndices, idx)
	}
}
