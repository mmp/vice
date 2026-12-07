// scope/routeprofile.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scope

import (
	gomath "math"
	"slices"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// Altitude and groundspeed profile

// routeProfile estimates the altitude and groundspeed of a typical jet
// along a route, for placing altitude triggers and sizing turns. It is
// driven only by the route's own data--field elevation, cleared altitude,
// restrictions, and climb and descent actions--so that one drawing serves
// every aircraft that flies the route. The altitude is unknown until one of
// those pins it.
type routeProfile struct {
	altitude       float32 // ft MSL; valid iff known
	known          bool
	target         float32 // ft MSL; 0 = level
	fieldElevation float32 // ft MSL, for the AGL bands
	gs             float32 // kt, if a speed restriction pinned it
}

// profileBand gives the climb gradient and groundspeed of a typical jet
// below a height above the field. The sim flies departures at 180 knots
// below 1500' AGL, 210 to 5000' AGL, and 250 below 10000' (nav/speed.go),
// climbing at around 2800 feet per minute less its derates while
// accelerating and above 5000' (nav/alt.go).
type profileBand struct {
	top      float32 // ft AGL
	gradient float32 // ft per nm climbing
	gs       float32 // kt
}

var profileBands = []profileBand{
	{top: 1500, gradient: 700, gs: 180},
	{top: 5000, gradient: 650, gs: 210},
	{top: 10000, gradient: 450, gs: 250},
	{top: gomath.MaxFloat32, gradient: 450, gs: 280},
}

// descentGradient is a typical 3 degree descent, in feet per nm.
const descentGradient = 300

func (p *routeProfile) band() profileBand {
	agl := float32(0)
	if p.known {
		agl = p.altitude - p.fieldElevation
	}
	return profileBands[slices.IndexFunc(profileBands, func(b profileBand) bool { return agl < b.top })]
}

// Groundspeed returns the estimated groundspeed in knots.
func (p *routeProfile) Groundspeed() float32 {
	if p.gs > 0 {
		return p.gs
	}
	return p.band().gs
}

// TurnRadius returns the radius in nm of a standard-rate turn at the
// estimated groundspeed, which is how nav flies maneuvers.
func (p *routeProfile) TurnRadius() float32 {
	return p.Groundspeed() / 3600 / math.Radians(float32(3))
}

// Advance moves the altitude estimate along nm of flight toward the target.
func (p *routeProfile) Advance(nm float32) {
	if !p.known || p.target == 0 {
		return
	}
	if p.target < p.altitude {
		p.altitude = max(p.target, p.altitude-nm*descentGradient)
		return
	}
	for _, b := range profileBands {
		top := b.top + p.fieldElevation
		if p.altitude >= top {
			continue
		}
		climb := min(top, p.target) - p.altitude
		if d := climb / b.gradient; d >= nm {
			p.altitude += nm * b.gradient
			return
		} else {
			p.altitude += climb
			nm -= d
		}
		if p.altitude >= p.target {
			return
		}
	}
}

// DistanceToAltitude returns the distance in nm at which the estimate
// reaches alt, climbing for an at-or-above condition and descending
// otherwise; zero if it is already met. ok is false if the altitude is
// unknown or the target doesn't take it there.
func (p *routeProfile) DistanceToAltitude(alt float32, atOrAbove bool) (float32, bool) {
	if !p.known {
		return 0, false
	}
	if !atOrAbove {
		if p.altitude <= alt {
			return 0, true
		}
		if p.target == 0 || p.target > alt {
			return 0, false
		}
		return (p.altitude - alt) / descentGradient, true
	}

	if p.altitude >= alt {
		return 0, true
	}
	if p.target < alt {
		return 0, false
	}
	var d float32
	a := p.altitude
	for _, b := range profileBands {
		top := b.top + p.fieldElevation
		if a >= top {
			continue
		}
		climb := min(top, alt) - a
		d += climb / b.gradient
		a += climb
		if a >= alt {
			break
		}
	}
	return d, true
}

// CrossFix applies a fix's altitude and speed restrictions to the estimate.
func (p *routeProfile) CrossFix(wp *av.Waypoint) {
	if ar := wp.AltitudeRestriction(); ar != nil {
		lo, hi := ar.Range[0], ar.Range[1]
		if p.known {
			p.altitude = math.Clamp(p.altitude, lo, hi)
		} else {
			p.altitude = util.Select(hi != av.MaxAltitude, hi, lo)
		}
		p.known = true
	}
	if sr := wp.SpeedRestriction(); sr != nil && !sr.IsMach {
		lo, hi := sr.Range[0], sr.Range[1]
		p.gs = util.Select(hi != av.MaxRestrictionSpeed, hi, lo)
	}
}

// Apply applies an action group's climb or descent to the estimate.
func (p *routeProfile) Apply(a av.WaypointActions) {
	if a.ClimbAltitude != 0 {
		p.target = float32(a.ClimbAltitude)
	}
	if a.DescendAltitude != 0 {
		p.target = float32(a.DescendAltitude)
	}
}

// procedureTurnLegLength returns the length in nm of a procedure turn's
// outbound legs at the given groundspeed.
func procedureTurnLegLength(pt *av.ProcedureTurn, appr av.ApproachType, gs float32) float32 {
	nm, minutes := pt.LegLimit(appr)
	switch {
	case nm > 0:
		return nm
	case minutes > 0:
		return minutes * gs / 60
	default:
		return 4
	}
}
