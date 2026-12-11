// stars/ssa.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// systemAltimeter returns the station whose setting the SSA ALTSTG field shows
// (5-55): the area's adapted one if the user's position is in an area that
// gives one, otherwise the facility's.
func systemAltimeter(ctx *scope.Context) av.ICAOAirportCode {
	if area := ctx.UserController().Area; area != "" {
		if ac, ok := ctx.FacilityAdaptation.Areas[area]; ok && ac.SystemAltimeter != "" {
			return ac.SystemAltimeter
		}
	}
	return ctx.FacilityAdaptation.Lists.SSA.SystemAltimeter
}

// altimeterAirports returns the airports the SSA altimeter list covers: the
// controller's adapted list first, then the area's, then the facility's, and
// failing all of those the scenario's own IFR airports.
func (sp *Scope) altimeterAirports(ctx *scope.Context) []av.ICAOAirportCode {
	if cc, ok := ctx.FacilityAdaptation.Positions[ctx.UserPrimaryPosition()]; ok && len(cc.Altimeters) > 0 {
		return cc.Altimeters
	}
	if area := ctx.UserController().Area; area != "" {
		if ac, ok := ctx.FacilityAdaptation.Areas[area]; ok && len(ac.Altimeters) > 0 {
			return ac.Altimeters
		}
	}
	if fa := ctx.FacilityAdaptation.Lists.SSA.Altimeters; len(fa) > 0 {
		return fa
	}

	airports := util.FilterSlice(util.SortedMapKeys(ctx.Client.State.Airports), func(icao av.ICAOAirportCode) bool {
		return ctx.Client.State.Airports[icao].HasIFROperations()
	})

	// Sort via 1. system altimeter, 2. tower list index, 3. alphabetic
	system := systemAltimeter(ctx)
	sort.Slice(airports, func(i, j int) bool {
		if airports[i] == system {
			return true
		} else if airports[j] == system {
			return false
		} else {
			a, b := ctx.Client.State.Airports[airports[i]], ctx.Client.State.Airports[airports[j]]
			ai := util.Select(a.TowerListIndex != 0, a.TowerListIndex, 1000)
			bi := util.Select(b.TowerListIndex != 0, b.TowerListIndex, 1000)
			if ai != bi {
				return ai < bi
			}
		}
		return airports[i] < airports[j]
	})

	// 2-79: no more than 6 are displayed.
	return airports[:min(len(airports), 6)]
}

func (sp *Scope) drawSSAList(ctx *scope.Context, pw [2]float32, listStyle renderer.TextStyle, td *renderer.TextDrawBuilder,
	transforms scope.Transformations, ld *renderer.ColoredLinesDrawBuilder, drawExtent math.Extent2D, cb *renderer.CommandBuffer) listFrame {
	ps := sp.currentPrefs()
	startY := pw[1]
	startX := pw[0]
	maxX := pw[0]

	font := sp.systemFont(ctx, ps.CharSize.Lists)
	alertStyle := renderer.TextStyle{
		Font:  font,
		Color: ps.Brightness.Lists.ScaleRGB(sp.Colors.TextAlert),
	}
	warnStyle := renderer.TextStyle{
		Font:  font,
		Color: ps.Brightness.Lists.ScaleRGB(sp.Colors.TextWarning),
	}

	x := pw[0]
	newline := func() {
		maxX = max(maxX, pw[0])
		pw[0] = x
		pw[1] -= float32(font.Size)
	}

	// Inverted red triangle and green box...
	trid := renderer.GetColoredTrianglesDrawBuilder()
	defer renderer.ReturnColoredTrianglesDrawBuilder(trid)
	scale := ctx.DrawPixelScale

	pIndicator := math.Add2f(pw, [2]float32{5 * scale, 0})
	tv := math.EquilateralTriangleVertices(7)
	for i := range tv {
		tv[i] = math.Add2f(pIndicator, math.Scale2f(tv[i], -scale))
	}
	trid.AddTriangle(tv[0], tv[1], tv[2], ps.Brightness.Lists.ScaleRGB(sp.Colors.TextAlert))
	trid.GenerateCommands(cb)

	square := [][2]float32{{-5, -5}, {5, -5}, {5, 5}, {-5, 5}}
	square = util.MapSlice(square, func(p [2]float32) [2]float32 { return math.Add2f(math.Scale2f(p, scale), pIndicator) })
	ld.AddLineLoop(ps.Brightness.Lists.ScaleRGB(sp.Colors.List), square)
	ld.GenerateCommands(cb)

	pw[1] -= 10 * scale

	filter := ps.SSAList.Filter

	if filter.All || filter.Wx {
		var b strings.Builder

		for i, have := range sp.weatherRadar.HaveWeather() {
			if have && ps.DisplayWeatherLevel[i] {
				b.WriteByte('(')
				b.WriteByte(byte('1' + i))
				b.WriteByte(')')
			} else if have {
				b.WriteByte(' ')
				b.WriteByte(byte('1' + i))
				b.WriteByte(' ')
			} else {
				b.WriteString("   ")
			}
		}
		td.AddText(b.String(), pw, listStyle)
		newline()
	}

	if filter.All || filter.Time || filter.Altimeter {
		text := ""
		if filter.All || filter.Time {
			text += ctx.InterpolatedSimTime.UTC().Format("1504/05 ")
		}
		if filter.All || filter.Altimeter {
			if metar, ok := ctx.Client.State.METAR[systemAltimeter(ctx)]; ok {
				text += fmt.Sprintf("%4.2f", metar.Altimeter_inHg())
			}
		}
		td.AddText(text, pw, listStyle)
		newline()
	}

	// ATIS/GI text. (Note that per 4-44 filter.All does not apply to GI text.)
	halfSeconds := time.Now().UnixMilli() / 500
	for i := range ctx.Client.State.GIText {
		if filter.GIText[i] && (ctx.Client.State.ATIS[i] != "" || ctx.Client.State.GIText[i] != "") {
			style := listStyle
			if sp.FlashATIS[i] && halfSeconds&1 == 1 {
				style.Color = style.Color.Scale(0.35)
			}
			pw = td.AddText(ctx.Client.State.ATIS[i]+" "+rewriteDelta(ctx.Client.State.GIText[i]), pw, style)
			newline()
		}
	}

	if filter.All || filter.Status || filter.ConfigPlan || filter.Radar {
		if filter.All || filter.Status {
			if ctx.Client.Connected() {
				pw = td.AddText("OK/OK/NA ", pw, listStyle)
			} else {
				pw = td.AddText("NA/NA/NA ", pw, alertStyle)
			}
		}
		if filter.All || filter.ConfigPlan {
			pw = td.AddText(ctx.Client.State.ConfigurationId+" ", pw, listStyle)
		}
		if filter.All || filter.Radar {
			pw = td.AddText(sp.radarSiteId(ctx.FacilityAdaptation.RadarSites), pw, listStyle)
		}
		newline()
	}

	if filter.All || filter.Codes {
		if len(ps.SelectedBeacons) > 0 {
			codes := util.MapSlice(ps.SelectedBeacons,
				func(v av.Squawk) string {
					if v < 0o100 { // bank
						return strconv.FormatInt(int64(v), 8)
					} else {
						return v.String() // leading 0s as needed
					}
				})

			if len(codes) > 5 {
				pw = td.AddText(strings.Join(codes[:5], " "), pw, listStyle)
				codes = codes[5:]
				newline()
			}
			pw = td.AddText(strings.Join(codes, " "), pw, listStyle)
			newline()
		}
	}

	if filter.All || filter.SpecialPurposeCodes {
		// Active special purpose codes.
		codes := make(map[string]any)
		for _, trk := range sp.visibleTracks {
			if ok, code := sp.radarTrack(trk.ADSBCallsign).Squawk.IsSPC(); ok {
				codes[code] = nil
			} else if trk.IsAssociated() && trk.FlightPlan.SPCOverride != "" {
				codes[trk.FlightPlan.SPCOverride] = nil
			}
		}

		if len(codes) > 0 {
			// Two passes: first the red ones then the yellow ones
			for _, spc := range util.SortedMapKeys(codes) {
				if av.StringIsSPC(spc) {
					pw = td.AddText(spc+" ", pw, alertStyle)
				}
			}
			for _, spc := range util.SortedMapKeys(codes) {
				if !av.StringIsSPC(spc) {
					pw = td.AddText(spc+" ", pw, warnStyle)
				}
			}
			newline()
		}
	}

	if filter.All || filter.SysOff {
		var disabled []string
		if ps.DisableCAWarnings {
			disabled = append(disabled, "CA")
		}
		if ps.DisableMCIWarnings {
			disabled = append(disabled, "MCI")
		}
		if ps.DisableMSAW {
			disabled = append(disabled, "MSAW")
		}
		if ps.CRDA.Disabled {
			disabled = append(disabled, "CRDA")
		}
		if ctx.Client.State.AutoHandoffSiteInhibited {
			disabled = append(disabled, "HOP")
		}
		if !ctx.Client.State.ATPAEnabled {
			disabled = append(disabled, "INTRAIL")
		}
		// TODO: others? 2-84
		if len(disabled) > 0 {
			pw = td.AddText(strings.Join(disabled, " "), pw, listStyle)
			newline()
		}
	}

	// For lines >32 characters, chop to 32 characters and then find the
	// last space; replace it with a '+' and then chop the rest.
	ssaChopLong := func(s string) string {
		if len(s) <= 32 {
			return s
		}
		b := []byte(s[:32])
		if idx := bytes.LastIndexByte(b, ' '); idx != -1 {
			b[idx] = '+'
			b = b[:idx+1]
		}
		return string(b)
	}

	if (filter.All || filter.Intrail || filter.Intrail25) && ctx.Client.State.ATPAEnabled { // 8-55 / 2-78
		var off, on, twoFive []string
		for _, r := range ctx.Client.State.ArrivalRunways {
			if ap, ok := ctx.Client.State.Airports[r.Airport]; ok {
				rwy := r.Runway.Base()
				rwyOn := false
				for vol := range util.SortedMapValues(ap.ATPAVolumes) {
					if vol.Runway != rwy {
						continue
					}
					if ctx.Client.State.IsATPAVolumeDisabled(vol.Id) {
						off = append(off, vol.Id)
					} else {
						on = append(on, vol.Id)
						rwyOn = true
					}
				}
				if rwyOn && ctx.Client.State.IsReducedSeparationEnabled(r.Airport, rwy) {
					twoFive = append(twoFive, string(rwy))
				}
			}
		}

		if filter.All || filter.Intrail {
			if len(off) > 0 {
				text := ssaChopLong("INTRAIL OFF: " + strings.Join(off, " "))
				pw = td.AddText(text, pw, listStyle)
				newline()
			} else if len(on) > 0 {
				pw = td.AddText("INTRAIL ON", pw, listStyle)
				newline()
			}
		}
		if filter.All || filter.Intrail25 {
			if len(twoFive) > 0 {
				text := ssaChopLong("INTRAIL 2.5 ON: " + strings.Join(twoFive, " "))
				pw = td.AddText(text, pw, listStyle)
				newline()
			}
		}
	}

	if filter.All || filter.Range || filter.PredictedTrackLines {
		text := ""
		if filter.All || filter.Range {
			text += fmt.Sprintf("%dNM ", int(ps.Range))
		}
		if (filter.All || filter.PredictedTrackLines) && ps.PTLLength > 0 {
			text += fmt.Sprintf("PTL: %.1f", ps.PTLLength)
		}
		pw = td.AddText(text, pw, listStyle)
		newline()
	}

	if filter.All || filter.AltitudeFilters {
		af := ps.AltitudeFilters
		text := fmt.Sprintf("%03d %03d U %03d %03d A",
			af.Unassociated[0]/100, af.Unassociated[1]/100,
			af.Associated[0]/100, af.Associated[1]/100)
		pw = td.AddText(text, pw, listStyle)
		newline()
	}

	if filter.All || filter.AirportWeather {
		airports := sp.altimeterAirports(ctx)

		var altimeters []string
		for _, ap := range airports {
			if metar, ok := ctx.Client.State.METAR[ap]; ok {
				altimeters = append(altimeters, db.AirportDisplayId(ap)+" "+fmt.Sprintf("%4.2fA", metar.Altimeter_inHg())) // 2-79: A -> automatic
			}
		}
		for len(altimeters) >= 3 {
			pw = td.AddText(strings.Join(altimeters[:3], " "), pw, listStyle)
			altimeters = altimeters[3:]
			newline()
		}
		if len(altimeters) > 0 {
			pw = td.AddText(strings.Join(altimeters, " "), pw, listStyle)
			newline()
		}
	}

	if filter.All || filter.WxHistory {
		if sp.wxHistoryDraw != 0 {
			pw = td.AddText("WX HIST: "+strconv.Itoa(sp.wxHistoryDraw), pw, listStyle)
			newline()
		}
	}

	if (filter.All || filter.QuickLookPositions) && (ps.QuickLookAll || len(ps.QuickLookTCPs) > 0) {
		if ps.QuickLookAll {
			if ps.QuickLookAllIsPlus {
				pw = td.AddText("QL: ALL+", pw, listStyle)
			} else {
				pw = td.AddText("QL: ALL", pw, listStyle)
			}
		} else {
			pw = td.AddText("QL: "+sp.qlPositionsString(), pw, listStyle)
		}
		newline()
	}

	if filter.All || filter.Consolidation {
		// Display consolidation status per STARS manual 2-81
		// Format: TCW CON: primary secondary secondary...
		// Only show if the TCW actually owns positions (has a primary)
		var tcps []string
		if cons := ctx.Client.State.GetUserConsolidation(); cons != nil {
			if cons.PrimaryTCP != "" {
				tcps = append(tcps, string(cons.PrimaryTCP))
				for _, sec := range cons.SecondaryTCPs {
					tcps = append(tcps, string(sec.TCP))
				}
			}
		}

		// Do we still own any tracks for a TCP that went to another TCW via basic consolidation?
		othersBasicTCPs := make(map[sim.TCP]struct{})
		for tcw, cons := range ctx.Client.State.CurrentConsolidation {
			if tcw == ctx.UserTCW {
				continue
			}
			for _, sec := range cons.SecondaryTCPs {
				if sec.Type == sim.ConsolidationBasic {
					othersBasicTCPs[sec.TCP] = struct{}{}
				}
			}
		}

		ourOwnedBasicTCPs := make(map[sim.TCP]struct{})
		for _, trk := range sp.visibleTracks {
			if trk.IsUnassociated() {
				continue
			}
			fp := trk.FlightPlan
			if fp.OwningTCW != ctx.UserTCW {
				continue
			}
			if _, ok := othersBasicTCPs[fp.TrackingController]; ok {
				ourOwnedBasicTCPs[fp.TrackingController] = struct{}{}
			}
		}

		ourTCPs := util.SortedMapKeys(ourOwnedBasicTCPs)
		tcps = append(tcps, util.MapSlice(ourTCPs, func(tcp sim.TCP) string { return "*" + string(tcp) })...)

		if len(tcps) > 10 {
			// 2-81 says a plus sign is added to the end; presumably it's also truncated?
			tcps = tcps[:10]
			tcps[9] = tcps[9] + "+"
		}

		text := string(ctx.UserTCW) + " CON: " + strings.Join(tcps, " ")
		pw = td.AddText(text, pw, listStyle)
		newline()
	}

	if filter.All || filter.DisabledTerminal {
		// TODO: others?
		if ps.CRDA.Disabled {
			pw = td.AddText("TW OFF: CRDA", pw, listStyle)
			newline()
		}
	}

	// TCP OFF indicators for the entering TCP (2-85, Table 2-20).
	if filter.All || filter.TCPOff {
		tcp := ctx.UserPrimaryPosition()
		if inh := ctx.Client.State.AutoHandoffTCPInhibits[tcp]; inh != (sim.AutoHandoffInhibit{}) {
			var off []string
			if inh.Intrafacility {
				off = append(off, "HOPT")
			}
			if inh.Interfacility {
				off = append(off, "HOPX")
			}
			pw = td.AddText(string(tcp)+" OFF: "+strings.Join(off, " "), pw, listStyle)
			newline()
		}
	}

	if (filter.All || filter.ActiveCRDAPairs) && !ps.CRDA.Disabled {
		for i, crda := range ps.CRDA.RunwayPairState {
			if !crda.Enabled {
				continue
			}

			text := "*"
			text += util.Select(crda.Mode == CRDAModeStagger, "S ", "T ")
			text += string(sp.CRDAPairs[i].Airport) + " "
			text += sp.CRDAPairs[i].getRegionsString()

			pw = td.AddText(text, pw, listStyle)
			newline()
		}
	}

	maxX = max(maxX, pw[0])
	bounds := math.Extent2D{
		P0: [2]float32{startX, pw[1]},
		P1: [2]float32{maxX, startY},
	}
	return listFrame{bounds: bounds, title: "SSA (S)", pos: &ps.SSAList.Position}
}
