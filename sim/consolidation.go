// sim/consolidation.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"iter"
	"slices"

	"github.com/brunoga/deep"
	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/util"
)

// ControlPosition is an alias for av.ControlPosition for convenience.
type ControlPosition = av.ControlPosition

// TCP is an alias for ControlPosition, provided for clarity in STARS-specific code.
// Use TCP when the code is explicitly STARS-related; use ControlPosition for
// code that handles both STARS and ERAM controllers.
type TCP = ControlPosition

// TCW is a Terminal Controller Workstation identifier - a physical display and keyboard.
// A TCW can control zero, one, or more positions. This is STARS-specific; ERAM does
// not have the same consolidation model. For ERAM for now this is the same as the
// position the user is covering.
type TCW string

///////////////////////////////////////////////////////////////////////////
// TCPConsolidation

// TCPConsolidation tracks the consolidation state for a single TCW (terminal
// controller workstation). A TCW may have a primary position and zero or more
// secondary positions consolidated to it. TCW entries persist regardless of
// whether a human is signed in - they represent physical workstations.
// This is STARS-specific functionality.
type TCPConsolidation struct {
	PrimaryTCP    TCP
	SecondaryTCPs []SecondaryTCP
}

type ConsolidationType int

const (
	ConsolidationBasic ConsolidationType = iota
	ConsolidationFull
)

// SecondaryTCP represents a position that is consolidated to another position.
type SecondaryTCP struct {
	TCP  TCP
	Type ConsolidationType
}

// ControlsPosition returns true if this TCW controls the given position (either as
// primary or as one of its secondary positions).
func (tc *TCPConsolidation) ControlsPosition(pos ControlPosition) bool {
	// Equivalent to slices.Contains(tc.OwnedPositions(), pos), but without the memory allocation;
	// this is called a lot in datablock formatting code, etc.
	if tc.PrimaryTCP == "" {
		return false
	}
	if tc.PrimaryTCP == pos {
		return true
	}
	for _, sp := range tc.SecondaryTCPs {
		if sp.TCP == pos {
			return true
		}
	}
	return false
}

// OwnedPositions returns all positions controlled by this TCW (primary + all secondaries).
func (tc *TCPConsolidation) OwnedPositions() []ControlPosition {
	if tc.PrimaryTCP == "" {
		return nil
	}
	return append([]ControlPosition{tc.PrimaryTCP},
		util.MapSlice(tc.SecondaryTCPs, func(sec SecondaryTCP) ControlPosition { return sec.TCP })...)
}

///////////////////////////////////////////////////////////////////////////
// ControllerConfiguration

// ControllerConfiguration defines which facility configuration to use for a scenario.
// All fields are populated at runtime from the referenced configuration in the
// facility config file.
type ControllerConfiguration struct {
	// DefaultConsolidation defines the consolidation tree. It is populated
	// during post-deserialization: a scenario may define its own
	// "default_consolidation", otherwise it falls back to the one on the
	// referenced facility configuration.
	DefaultConsolidation PositionConsolidation

	// InboundAssignments maps inbound flow names to the TCP that handles them.
	// Populated from the referenced configuration during post-deserialization.
	InboundAssignments map[string]TCP

	// DepartureAssignments maps departure specifiers to the TCP that handles them.
	// Populated from the referenced configuration during post-deserialization.
	DepartureAssignments map[string]TCP

	// GoAroundAssignments maps airport or airport/runway to the TCP that handles go-arounds.
	// This is populated from the referenced configuration during post-deserialization.
	GoAroundAssignments map[string]TCP

	// ListedPositions maps the positions that the scenario info window lists,
	// besides the human ones, to descriptions of their roles; nil lists every
	// position. It comes from the first of the scenario, its configuration,
	// and the facility adaptation that gives "listed_positions".
	ListedPositions map[TCP]string

	// ATISAirports lists, in order, the airports that the scenario info
	// window's ATIS / METAR section shows, of those it would show by
	// default; nil shows all of them. It comes from the first of the
	// scenario, its configuration, and the facility adaptation that gives
	// "atis_airports".
	ATISAirports []av.ICAOAirportCode
}

type PositionConsolidation map[TCP][]TCP

// Validate checks a consolidation tree: parents and children must be known
// control positions, there must be exactly one root, no cycles, and no position
// may be a child of multiple parents. Errors accumulate in e.
func (pc PositionConsolidation) Validate(controlPositions map[TCP]*av.Controller, e *util.ErrorLogger) {
	for parent, children := range pc {
		if _, ok := controlPositions[parent]; !ok {
			e.ErrorString(`default_consolidation: parent %q is not in "control_positions"`, parent)
		}
		for _, child := range children {
			if _, ok := controlPositions[child]; !ok {
				e.ErrorString(`default_consolidation: child %q (under %q) is not in "control_positions"`, child, parent)
			}
		}
	}

	// Exactly one root position.
	if _, err := pc.RootPosition(); err != nil {
		e.Error(err)
	}

	// No cycles (a position can't be its own ancestor).
	getConsolidatedInto := func(tcp TCP) TCP {
		for parent, children := range pc {
			if slices.Contains(children, tcp) {
				return parent
			}
		}
		return ""
	}
	for tcp := range pc {
		visited := make(map[TCP]bool)
		for current := tcp; current != ""; current = getConsolidatedInto(current) {
			if visited[current] {
				e.ErrorString("cycle detected in consolidation hierarchy involving %q", tcp)
				break
			}
			visited[current] = true
		}
	}

	// No position may be a child of multiple parents.
	childParent := make(map[TCP]TCP)
	for parent, children := range pc {
		for _, child := range children {
			if existingParent, ok := childParent[child]; ok {
				e.ErrorString(`position %q appears as a child of both %q and %q in "default_consolidation"`,
					child, existingParent, parent)
			} else {
				childParent[child] = parent
			}
		}
	}
}

// RootPosition returns the root TCP of the consolidation tree, or empty string if not found.
func (cc *ControllerConfiguration) RootPosition() (TCP, error) {
	return cc.DefaultConsolidation.RootPosition()
}

// GetRootPosition returns the root TCP of the consolidation tree (the one
// that has all others transitively consolidated into it).
func (pc PositionConsolidation) RootPosition() (TCP, error) {
	if len(pc) == 0 {
		return "", fmt.Errorf("no positions defined")
	}

	// Find all TCPs that appear as children
	children := make(map[TCP]bool)
	for _, childList := range pc {
		for _, child := range childList {
			children[child] = true
		}
	}

	// The root is a key that is not a child of anyone
	var roots []TCP
	for parent := range pc {
		if !children[parent] {
			roots = append(roots, parent)
		}
	}

	if len(roots) == 0 {
		return "", fmt.Errorf("no root position found (circular dependency?)")
	}
	if len(roots) > 1 {
		return "", fmt.Errorf("multiple root positions found: %v", roots)
	}
	return roots[0], nil
}

// AllPositions returns all TCPs defined in this configuration
func (cc *ControllerConfiguration) AllPositions() []TCP {
	return cc.DefaultConsolidation.AllPositions()
}

func (pc PositionConsolidation) AllPositions() []TCP {
	positions := make(map[TCP]bool)
	for parent, children := range pc {
		positions[parent] = true
		for _, child := range children {
			positions[child] = true
		}
	}
	return util.SortedMapKeys(positions)
}

// IsHumanPosition reports whether pos is one a human may sign in to, which is
// to say one the consolidation tree covers.
func (pc PositionConsolidation) IsHumanPosition(pos ControlPosition) bool {
	return slices.Contains(pc.AllPositions(), TCP(pos))
}

// Validate checks the configuration for errors
func (cc *ControllerConfiguration) Validate(controlPositions map[TCP]*av.Controller, e *util.ErrorLogger) {
	e.Push(`"configuration"`)
	defer e.Pop()

	// Check that all positions are valid control positions.
	// This must remain here because the scenario's control positions may
	// differ from the facility config's (due to neighbor loading).
	for _, tcp := range cc.AllPositions() {
		if _, ok := controlPositions[tcp]; !ok {
			e.ErrorString(`position %q not found in "control_positions"`, tcp)
		}
	}

	// Check inbound assignments refer to valid control positions
	for flow, tcp := range cc.InboundAssignments {
		if _, ok := controlPositions[tcp]; !ok {
			e.ErrorString(`inbound_assignments: %q assigns to %q which is not in "control_positions"`, flow, tcp)
		}
	}

	// Check departure assignments refer to valid control positions
	for airport, tcp := range cc.DepartureAssignments {
		if _, ok := controlPositions[tcp]; !ok {
			e.ErrorString(`departure_assignments: %q assigns to %q which is not in "control_positions"`, airport, tcp)
		}
	}
}

///////////////////////////////////////////////////////////////////////////
// Sim consolidation methods

// SignOn signs a controller on at the given TCW and consolidates the provided
// TCPs to it. The controller's client gets its events from a subscription it
// makes separately.
func (s *Sim) SignOn(tcw TCW, tcps []TCP) error {
	if _, ok := s.State.CurrentConsolidation[tcw]; !ok {
		return av.ErrNoController
	}

	s.publish()

	for _, tcp := range tcps {
		if err := s.ConsolidateTCP(tcw, tcp, ConsolidationFull); err != nil {
			s.lg.Errorf("%s->%s: %v", tcp, tcw, err)
		}
	}

	return nil
}

// consolidationContext describes where a TCP currently lives in the consolidation structure.
type consolidationContext struct {
	isPrimary      bool // sendingTCP is a primary at some TCW
	isSecondary    bool // sendingTCP is a secondary at some TCW
	currentTCW     TCW  // which TCW owns this TCP (as primary or secondary)
	secondaryIdx   int  // index in SecondaryTCPs slice (only valid if isSecondary)
	atReceivingTCW bool // already at the target TCW
}

// classifyConsolidation determines where sendingTCP currently lives in the consolidation
// structure relative to receivingTCW.
func (s *Sim) classifyConsolidation(sendingTCP TCP, receivingTCW TCW) *consolidationContext {
	for tcw, cons := range s.State.CurrentConsolidation {
		if cons.PrimaryTCP == sendingTCP {
			return &consolidationContext{
				isPrimary:      true,
				currentTCW:     tcw,
				atReceivingTCW: (tcw == receivingTCW),
			}
		}

		for i, sec := range cons.SecondaryTCPs {
			if sec.TCP == sendingTCP {
				return &consolidationContext{
					isSecondary:    true,
					currentTCW:     tcw,
					secondaryIdx:   i,
					atReceivingTCW: (tcw == receivingTCW),
				}
			}
		}
	}

	s.lg.Infof("Attempted invalid consolidation of TCP %s to TCW %s", sendingTCP, receivingTCW)
	return nil
}

// findBasicConsolidation checks if tcp is a basic/limited consolidated secondary somewhere.
// Returns the TCW where it's consolidated and true, or empty string and false if not found.
func (s *Sim) findBasicConsolidation(tcp TCP) (TCW, bool) {
	for tcw, cons := range s.State.CurrentConsolidation {
		for _, sec := range cons.SecondaryTCPs {
			if sec.TCP == tcp && sec.Type == ConsolidationBasic {
				return tcw, true
			}
		}
	}
	return "", false
}

// ConsolidateTCP consolidates sendingTCP to the receivingTCW's keyboard. (3.11.1 and 3.11.3)
// ConsolidationFull transfers active tracks and allows moving already-consolidated positions.
// ConsolidationBasic only consolidates inactive/future and rejects already-consolidated positions.
func (s *Sim) ConsolidateTCP(receivingTCW TCW, sendingTCP TCP, consType ConsolidationType) error {
	if _, ok := s.State.CurrentConsolidation[receivingTCW]; !ok {
		return ErrTCWNotFound
	}

	ctx := s.classifyConsolidation(sendingTCP, receivingTCW)
	if ctx == nil {
		return ErrTCWNotFound
	}

	receivingCons := s.State.CurrentConsolidation[receivingTCW]

	// Receiver must not be a basic/limited consolidated position (3.11.1, 3.11.3)
	if _, isBasic := s.findBasicConsolidation(TCP(receivingTCW)); isBasic {
		return ErrTCWIsConsolidated
	}

	if consType == ConsolidationBasic {
		// Basic consolidation requires receiver to have a primary (3.11.1)
		if receivingCons.PrimaryTCP == "" {
			return ErrTCWNotFound
		}
		// Basic consolidation cannot move already-consolidated positions (3.11.1)
		if ctx.isSecondary {
			return ErrTCPAlreadyConsolidated
		}
	} else if consType == ConsolidationFull {
		// If sending TCP is a basic-consolidated secondary, receiver must be the same TCW (3.11.3)
		if ctx.isSecondary {
			if originalTCW, isBasic := s.findBasicConsolidation(sendingTCP); isBasic && originalTCW != receivingTCW {
				return ErrTCPAlreadyConsolidated
			}
		}
	}

	var transferredTCPs []TCP // TCPs whose track ownership should transfer

	switch {
	case ctx.isSecondary && ctx.atReceivingTCW:
		// Already a secondary at this TCW - upgrade type if needed
		receivingCons.SecondaryTCPs[ctx.secondaryIdx].Type = consType
		transferredTCPs = []TCP{sendingTCP}

	case ctx.isSecondary && !ctx.atReceivingTCW:
		// Secondary at different TCW - move to receiving TCW (full consolidation only)
		oldCons := s.State.CurrentConsolidation[ctx.currentTCW]
		oldCons.SecondaryTCPs = append(oldCons.SecondaryTCPs[:ctx.secondaryIdx],
			oldCons.SecondaryTCPs[ctx.secondaryIdx+1:]...)

		if receivingCons.PrimaryTCP == "" {
			// Vacant position - sending becomes primary
			receivingCons.PrimaryTCP = sendingTCP
		} else {
			// Already has primary - sending becomes secondary
			receivingCons.SecondaryTCPs = append(receivingCons.SecondaryTCPs,
				SecondaryTCP{TCP: sendingTCP, Type: consType})
		}
		transferredTCPs = []TCP{sendingTCP}

	case ctx.isPrimary && ctx.atReceivingTCW:
		// Primary consolidating to own TCW
		transferredTCPs = []TCP{sendingTCP}

	case ctx.isPrimary && !ctx.atReceivingTCW:
		// Primary at different TCW - transfer secondaries, clear old TCW
		oldCons := s.State.CurrentConsolidation[ctx.currentTCW]
		// Collect all TCPs being transferred before modifying slices
		transferredTCPs = []TCP{sendingTCP}
		for _, sec := range oldCons.SecondaryTCPs {
			transferredTCPs = append(transferredTCPs, sec.TCP)
			receivingCons.SecondaryTCPs = append(receivingCons.SecondaryTCPs, sec)
			s.lg.Infof("transferred secondary %s from %s to %s", sec.TCP, ctx.currentTCW, receivingTCW)
		}
		oldCons.SecondaryTCPs = nil
		oldCons.PrimaryTCP = ""

		if receivingCons.PrimaryTCP == "" {
			// Vacant position - sending becomes primary
			receivingCons.PrimaryTCP = sendingTCP
			s.lg.Infof("consolidated primary %s from %s to vacant %s as primary", sendingTCP, ctx.currentTCW, receivingTCW)
		} else {
			// Already has primary - sending becomes secondary
			receivingCons.SecondaryTCPs = append(receivingCons.SecondaryTCPs,
				SecondaryTCP{TCP: sendingTCP, Type: consType})
			s.lg.Infof("consolidated primary %s from %s to %s as secondary", sendingTCP, ctx.currentTCW, receivingTCW)
		}
	}

	// For full consolidation, transfer track ownership
	if consType == ConsolidationFull && len(transferredTCPs) > 0 {
		for fp := range s.activeFlightPlans() {
			if slices.Contains(transferredTCPs, fp.TrackingController) {
				fp.OwningTCW = receivingTCW
				if fp.HandoffController != "" && s.State.TCWControlsPosition(receivingTCW, fp.HandoffController) {
					// It's being flashed to us but was then consolidated; the handoff is now irrelevant...
					fp.HandoffController = ""
					fp.HandoffWasAutomatic = false
				}
				s.lg.Infof("transferred track %s ownership to %s", fp.ACID, receivingTCW)
			}
		}
	}

	s.publish()

	return nil
}

// DeconsolidateTCP returns a secondary TCP to its default keyboard.
// If tcp is empty, it means the user wants to deconsolidate their own TCW's TCP
// back to themselves (e.g., user at TCW "1A" wants TCP "1A" returned to them).
// If tcp is specified, that TCP is deconsolidated back to its default TCW.
func (s *Sim) DeconsolidateTCP(tcw TCW, tcp TCP) error {
	// If no TCP specified, the user wants their own TCW's TCP back
	if tcp == "" {
		tcp = TCP(tcw)
	}

	// Search all TCWs to find where this TCP is consolidated as a secondary
	owningCons, owningTCW := func() (*TCPConsolidation, TCW) {
		for tcw, cons := range s.State.CurrentConsolidation {
			for _, sec := range cons.SecondaryTCPs {
				if sec.TCP == tcp {
					return cons, tcw
				}
			}
		}
		return nil, ""
	}()
	if owningCons == nil {
		return ErrTCPNotConsolidated
	}

	// Validate receiving TCW is vacant before making changes (3.11.4)
	destCons, ok := s.State.CurrentConsolidation[TCW(tcp)]
	if !ok {
		s.lg.Warnf("%s: no TCW for deconsolidated TCP?", tcp)
		return ErrTCWNotFound
	}
	if destCons.PrimaryTCP != "" {
		return ErrTCWNotVacant
	}

	// Remove the secondary from the owner
	owningCons.SecondaryTCPs = slices.DeleteFunc(owningCons.SecondaryTCPs, func(sec SecondaryTCP) bool {
		return sec.TCP == tcp
	})

	// Restore the TCP to its original TCW
	destCons.PrimaryTCP = tcp

	// Transfer ownership of tracks back to the original TCW
	for fp := range s.activeFlightPlans() {
		if fp.TrackingController == TCP(tcp) {
			fp.OwningTCW = TCW(tcp)
			s.lg.Infof("transferred track %s ownership to %s (deconsolidation)", fp.ACID, tcp)
		}
	}

	s.publish()

	s.lg.Infof("deconsolidated %s from %s", tcp, owningTCW)
	return nil
}

// TCWControlsPosition returns true if the given TCW controls the specified position.
// Thread-safe wrapper around State.TCWControlsPosition.
func (s *Sim) TCWControlsPosition(tcw TCW, pos ControlPosition) bool {
	return s.State.TCWControlsPosition(tcw, pos)
}

// SetPrivilegedTCW sets or clears privileged (instructor) status for a TCW.
// Privileged TCWs can control any aircraft regardless of which position owns it.
func (s *Sim) SetPrivilegedTCW(tcw TCW, privileged bool) {
	if privileged {
		s.PrivilegedTCWs[tcw] = true
	} else {
		delete(s.PrivilegedTCWs, tcw)
	}
	s.publish()
}

// TCWIsPrivileged returns whether the given TCW has elevated privileges.
func (s *Sim) TCWIsPrivileged(tcw TCW) bool {
	return s.PrivilegedTCWs[tcw]
}

// GetConsolidatedPositions returns all positions controlled by a TCW
func (s *Sim) GetPositionsForTCW(tcw TCW) []ControlPosition {
	return s.State.GetPositionsForTCW(tcw)
}

func (s *Sim) GetCurrentConsolidation() map[TCW]*TCPConsolidation {
	return deep.MustCopy(s.State.CurrentConsolidation)
}

// DefaultConsolidation returns a copy of the scenario's default position
// consolidation.
func (s *Sim) DefaultConsolidation() PositionConsolidation {
	return deep.MustCopy(s.ScenarioDefaultConsolidation)
}

// ScenarioRootPosition returns the root position from the scenario's default consolidation.
func (s *Sim) ScenarioRootPosition() TCP {
	if root, err := s.ScenarioDefaultConsolidation.RootPosition(); err != nil {
		return ""
	} else {
		return root
	}
}

// AllScenarioPositions returns all positions defined in the scenario's default consolidation.
func (s *Sim) AllScenarioPositions() []TCP {
	return s.ScenarioDefaultConsolidation.AllPositions()
}

// humanControlled reports whether a human controller is working the
// aircraft.
func (s *Sim) humanControlled(ac *Aircraft) bool {
	return s.ScenarioDefaultConsolidation.IsHumanPosition(ac.ControllerFrequency)
}

// isVirtualController returns true if the given position is virtual
// (i.e., simulated by the system rather than allocated to humans).
// Virtual controllers auto-accept handoffs and pointouts.
// Human-allocatable positions (from ControllerConfig) do NOT auto-accept,
// regardless of whether a human is currently signed in.
func (s *Sim) isVirtualController(pos ControlPosition) bool {
	// A controller is virtual if it's a valid control position but NOT
	// a human-allocatable position (i.e., not in the consolidation hierarchy).
	if _, ok := s.ControlPositions[TCP(pos)]; !ok {
		return false
	}
	return !s.ScenarioDefaultConsolidation.IsHumanPosition(pos)
}

// activeFlightPlans returns the flight plans of active flights: those of
// tracks, of unsupported data blocks, and of tracks that coasted.
func (s *Sim) activeFlightPlans() iter.Seq[*FlightPlan] {
	return func(yield func(*FlightPlan) bool) {
		for _, ac := range s.Aircraft {
			if ac.FlightPlan != nil && !yield(ac.FlightPlan) {
				return
			}
		}
		for _, fp := range s.STARSComputer.FlightPlans {
			if (!fp.Location.IsZero() || fp.Coast != nil) && !yield(fp) {
				return
			}
		}
	}
}

func (s *Sim) isTRACONController(pos ControlPosition) bool {
	ctrl, ok := s.State.Controllers[pos]
	return ok && !ctrl.ERAMFacility
}

// areaForTCP returns the TRACON area a control position belongs to, or "" if
// it has none.
func (s *Sim) areaForTCP(tcp TCP) string {
	if ctrl, ok := s.ControlPositions[tcp]; ok {
		return ctrl.Area
	}
	return ""
}
