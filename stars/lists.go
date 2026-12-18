// stars/lists.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/videomaps"
)

// Most system lists are drawn via drawSystemList / ListFormatter, which
// allows a mostly-declarative style for specifying list contents where
// drawSystemList handles the formatting details in a single place.
type ListFormatter struct {
	Title      string
	FrameTitle string
	Lines      int
	Entries    int
	FormatLine func(idx int, sb *strings.Builder)
}

// drawSystemList draws a list with title, optional "MORE" indicator, and formatted lines.
// Returns the frame of the drawn list.
func (sp *Scope) drawSystemList(ctx *scope.Context, drawExtent math.Extent2D, pos *[2]float32,
	style renderer.TextStyle, td *renderer.TextDrawBuilder, formatter ListFormatter) listFrame {
	var allText strings.Builder
	rows := formatter.Lines
	if formatter.Title != "" {
		allText.WriteString(formatter.Title + "\n")
		rows++
	}
	if formatter.Entries > formatter.Lines && formatter.Lines > 0 {
		fmt.Fprintf(&allText, "MORE: %d/%d\n", formatter.Lines, formatter.Entries)
		rows++
	}
	for i := range min(formatter.Entries, formatter.Lines) {
		l := allText.Len()
		formatter.FormatLine(i, &allText)
		if allText.Len() > l {
			allText.WriteByte('\n')
		}
	}

	f := sp.drawListText(ctx, drawExtent, pos, rewriteDelta(allText.String()), style, td, formatter.FrameTitle)
	f.reserve(style.Font, 0, rows)
	return f
}

// formatListEntry formats a single entry of a STARS system list based on
// the provided format string, which uses []-delimited specifiers to
// specify entries in a line; characters outside of brackets are passed
// through unchanged. A number of built-in specifiers are available to show
// values from the FlightPlan; additional custom specifiers can be
// provided in custom for items that are not in the flight plan and are
// limited to specific list types.
func (sp *Scope) formatListEntry(ctx *scope.Context, format string, fp *sim.FlightPlan,
	custom map[string]func() string) string {
	var result strings.Builder
	i := 0
	for i < len(format) {
		if format[i] == '[' {
			// Find the end of the specifier
			endIdx := strings.IndexByte(format[i:], ']')
			if endIdx == -1 {
				// Invalid format, just append the rest
				result.WriteString(format[i:])
				break
			}

			specifier := format[i+1 : i+endIdx]
			if formatter, ok := custom[specifier]; ok {
				result.WriteString(formatter())
			} else if s, ok := sp.formatBuiltinSpecifier(ctx, specifier, fp); ok {
				result.WriteString(s)
			} else {
				// Unknown specifier, keep it as is. (This should be caught at start up time...)
				result.WriteString("[" + specifier + "]")
			}
			i += endIdx + 1
		} else {
			// Regular character, just append
			result.WriteByte(format[i])
			i++
		}
	}

	return result.String()
}

func (sp *Scope) rewriteFixForList(fix string) string {
	if spt, ok := sp.significantPoints[fix]; ok && spt.ShortName != "" {
		fix = spt.ShortName
	}
	if len(fix) > 3 {
		fix = fix[:3]
	}
	return fmt.Sprintf("%3s", fix)
}

func (sp *Scope) formatBuiltinSpecifier(ctx *scope.Context, name string, fp *sim.FlightPlan) (string, bool) {
	switch name {
	case "ACID":
		return fmt.Sprintf("%-7s", string(fp.ACID)), true
	case "ACID_MSAWCA":
		s := string(fp.ACID)
		if fp.DisableMSAW {
			if fp.DisableCA {
				s += "+"
			} else {
				s += "*"
			}
		} else if fp.DisableCA {
			s += STARSTriangleCharacter
		}
		return fmt.Sprintf("%-8s", s), true
	case "ACTYPE":
		return fmt.Sprintf("%4s", fp.AircraftType), true
	case "BEACON":
		haveCode := fp.Rules == av.FlightRulesIFR || ctx.InterpolatedSimTime.Sub(sp.VFRFPFirstSeen[fp.ACID]) > 2*time.Second
		if haveCode {
			return fp.AssignedSquawk.String(), true
		}
		return "VFR ", true
	case "CWT":
		if fp.CWTCategory == "" {
			return " ", true
		}
		return string(fp.CWTCategory[:1]), true
	case "DEP_EXIT_FIX":
		if fp.TypeOfFlight == av.FlightTypeDeparture {
			return sp.rewriteFixForList(fp.ExitFix), true
		}
		return "   ", true
	case "ENTRY_FIX":
		return sp.rewriteFixForList(fp.EntryFix), true
	case "EXIT_FIX":
		return sp.rewriteFixForList(fp.ExitFix), true
	case "EXIT_GATE":
		exit := sp.rewriteFixForList(fp.ExitFix)
		if ctx.FacilityAdaptation.Datablocks.AllowLongScratchpad {
			return exit + fmt.Sprintf("%03d", fp.RequestedAltitude/100), true
		}
		return exit + fmt.Sprintf("%02d", fp.RequestedAltitude/1000), true
	case "INDEX":
		if fp.ListIndex == sim.UnsetSTARSListIndex {
			return "  ", true
		}
		return fmt.Sprintf("%2d", fp.ListIndex), true
	case "NUMAC":
		return strconv.Itoa(fp.AircraftCount), true
	case "OWNER":
		return fmt.Sprintf("%3s", ctx.ResolveController(fp.TrackingController)), true
	case "REQ_ALT":
		return fmt.Sprintf("%03d", fp.RequestedAltitude/100), true
	}
	return "", false
}

func (sp *Scope) drawSystemLists(ctx *scope.Context, drawExtent math.Extent2D, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	ps := sp.currentPrefs()

	transforms.LoadWindowViewingMatrices(cb)

	listStyle := renderer.TextStyle{
		Font:  sp.systemFont(ctx, ps.CharSize.Lists),
		Color: ps.Brightness.Lists.ScaleRGB(sp.Colors.List),
	}

	td := renderer.GetTextDrawBuilder()
	defer renderer.ReturnTextDrawBuilder(td)
	ld := renderer.GetColoredLinesDrawBuilder()
	defer renderer.ReturnColoredLinesDrawBuilder(ld)

	normalizedToWindow := func(p [2]float32) [2]float32 {
		return [2]float32{p[0] * drawExtent.Width(), p[1] * drawExtent.Height()}
	}

	previewAreaColor := ps.Brightness.FullDatablocks.ScaleRGB(sp.Colors.List)
	if ctx.Client.RadioIsActive() && (sp.commandMode == CommandModeTargetGen || sp.commandMode == CommandModeTargetGenLock) &&
		!ctx.TCWIsPrivileged(ctx.UserTCW) {
		previewAreaColor = ps.Brightness.FullDatablocks.ScaleRGB(sp.Colors.TextAlert)
	}

	lists := []listFrame{
		sp.drawPreviewArea(ctx, drawExtent, previewAreaColor, td),
		sp.drawSSAList(ctx, normalizedToWindow(ps.SSAList.Position), listStyle, td, transforms, ld, drawExtent, cb),
		sp.drawVFRList(ctx, drawExtent, listStyle, td),
		sp.drawTABList(ctx, drawExtent, listStyle, td),
		sp.drawAlertList(ctx, drawExtent, listStyle, td),
		sp.drawCoastList(ctx, drawExtent, listStyle, td),
		sp.drawMapsList(ctx, drawExtent, listStyle, td),
		sp.drawRestrictionAreasList(ctx, drawExtent, listStyle, td),
		sp.drawCRDAStatusList(ctx, drawExtent, listStyle, td),
		sp.drawMCISuppressionList(ctx, drawExtent, listStyle, td),
	}

	towerListAirports := ctx.Client.TowerListAirports()
	for i := range ps.TowerLists {
		if ps.TowerLists[i].Visible && i < len(towerListAirports) {
			lists = append(lists, sp.drawTowerList(ctx, drawExtent, towerListAirports[i], i, listStyle, td))
		}
	}

	lists = append(lists, sp.drawSignOnList(ctx, drawExtent, listStyle, td))
	lists = append(lists, sp.drawCoordinationLists(ctx, drawExtent, transforms, td)...)

	sp.drawListFrames(ctx, lists, drawExtent, td, ld)

	td.GenerateCommands(cb)
	ld.GenerateCommands(cb)
}

// listFrame records where a data area or list was drawn so that list
// frames and list moves can be handled for all of them together.
type listFrame struct {
	bounds math.Extent2D
	title  string
	pos    *[2]float32 // normalized list position; updated when the list is moved
}

// reserve grows the frame down and to the right to cover at least the
// given number of character columns and rows, so that the frame shows the
// space allocated to a list that isn't full.
func (l *listFrame) reserve(font *renderer.Font, cols, rows int) {
	if l.pos == nil { // the list wasn't drawn
		return
	}
	l.bounds.P1[0] = max(l.bounds.P1[0], l.bounds.P0[0]+float32(cols)*font.LookupGlyph(' ').AdvanceX)
	l.bounds.P0[1] = min(l.bounds.P0[1], l.bounds.P1[1]-float32(rows*font.Size))
}

// drawListFrames handles list moves (4.9.27) and draws list frames: white
// for a list being moved and the lists it overlaps, green with titles for
// all lists while the middle button is held away from tracks and lists
// (4.9.28), and otherwise green around lists that overlap.
func (sp *Scope) drawListFrames(ctx *scope.Context, lists []listFrame, drawExtent math.Extent2D,
	td *renderer.TextDrawBuilder, ld *renderer.ColoredLinesDrawBuilder) {
	lists = slices.DeleteFunc(lists, func(l listFrame) bool { return l.bounds.Width() <= 0 })
	underCursor := func(l listFrame) bool { return ctx.Mouse != nil && l.bounds.Inside(ctx.Mouse.Pos) }

	// One middle click on a list picks it up and the next one places it.
	place := false
	if ctx.Mouse != nil && ctx.Mouse.Clicked[platform.MouseButtonTertiary] {
		if sp.movingList != "" {
			place = true
		} else if i := slices.IndexFunc(lists, underCursor); i != -1 {
			sp.movingList = lists[i].title
			sp.movingListAnchor = ctx.Mouse.Pos
		}
	}

	if sp.movingList != "" {
		sp.drawMovingListFrames(ctx, lists, drawExtent, place, td, ld)
		return
	}

	if sp.showListFrames && !slices.ContainsFunc(lists, underCursor) {
		for _, l := range lists {
			sp.drawListFrame(ctx, l, sp.Colors.List, td, ld)
		}
		return
	}

	for i, l1 := range lists {
		for _, l2 := range lists[i+1:] {
			if math.Overlaps(l1.bounds, l2.bounds) {
				sp.drawListFrameColor(ctx, l1.bounds, sp.Colors.List, ld)
				sp.drawListFrameColor(ctx, l2.bounds, sp.Colors.List, ld)
			}
		}
	}
}

// drawMovingListFrames draws the frame of the list being moved at the
// cursor, along with the frames of the lists it overlaps there, and moves
// the list there if place is set.
func (sp *Scope) drawMovingListFrames(ctx *scope.Context, lists []listFrame, drawExtent math.Extent2D, place bool,
	td *renderer.TextDrawBuilder, ld *renderer.ColoredLinesDrawBuilder) {
	i := slices.IndexFunc(lists, func(l listFrame) bool { return l.title == sp.movingList })
	if i == -1 || ctx.Mouse == nil {
		return
	}

	list := lists[i]
	delta := math.Sub2f(ctx.Mouse.Pos, sp.movingListAnchor)
	moved := listFrame{bounds: list.bounds.Offset(delta), title: list.title}
	sp.drawListFrame(ctx, moved, sp.Colors.MovingListFrame, td, ld)
	for j, l := range lists {
		if j != i && math.Overlaps(l.bounds, moved.bounds) {
			sp.drawListFrame(ctx, l, sp.Colors.MovingListFrame, td, ld)
		}
	}

	if place {
		list.pos[0] += delta[0] / drawExtent.Width()
		list.pos[1] += delta[1] / drawExtent.Height()
		sp.movingList = ""
	}
}

func (sp *Scope) drawListFrame(ctx *scope.Context, l listFrame, color renderer.RGB,
	td *renderer.TextDrawBuilder, ld *renderer.ColoredLinesDrawBuilder) {
	sp.drawListFrameColor(ctx, l.bounds, color, ld)

	// Draw title above the frame
	ps := sp.currentPrefs()
	font := sp.systemFont(ctx, ps.CharSize.Lists)
	style := renderer.TextStyle{Font: font, Color: ps.Brightness.Lists.ScaleRGB(color)}
	td.AddText(l.title, [2]float32{l.bounds.P0[0], l.bounds.P1[1] + float32(font.Size)}, style)
}

func (sp *Scope) drawListFrameColor(ctx *scope.Context, bounds math.Extent2D, color renderer.RGB,
	ld *renderer.ColoredLinesDrawBuilder) {
	ps := sp.currentPrefs()
	c := ps.Brightness.Lists.ScaleRGB(color)
	ld.AddLineLoop(c, [][2]float32{bounds.P0, {bounds.P1[0], bounds.P0[1]}, bounds.P1, {bounds.P0[0], bounds.P1[1]}})
}

func (sp *Scope) drawListText(ctx *scope.Context, drawExtent math.Extent2D, pos *[2]float32,
	text string, style renderer.TextStyle, td *renderer.TextDrawBuilder,
	frameTitle string) listFrame {
	if text == "" {
		return listFrame{}
	}

	pw := [2]float32{pos[0] * drawExtent.Width(), pos[1] * drawExtent.Height()}
	// A trailing newline ends the last row rather than starting another.
	ext := style.Font.LayoutBounds(strings.TrimSuffix(text, "\n"), 0)
	td.AddText(text, pw, style)

	return listFrame{
		bounds: math.Extent2D{
			P0: [2]float32{pw[0], pw[1] - ext.Height()},
			P1: [2]float32{pw[0] + ext.Width(), pw[1]},
		},
		title: frameTitle,
		pos:   pos,
	}
}

func (sp *Scope) drawPreviewArea(ctx *scope.Context, drawExtent math.Extent2D, color renderer.RGB,
	td *renderer.TextDrawBuilder) listFrame {
	var text strings.Builder
	text.WriteString(sp.previewAreaOutput)
	text.WriteByte('\n')

	// Command mode indicator (possibly)
	modestr := sp.commandMode.PreviewString(sp)
	text.WriteString(modestr)
	if sp.commandMode == CommandModeMultiFunc {
		text.WriteString(sp.multiFuncPrefix)
	}
	if sp.commandMode == CommandModeTargetGen || sp.commandMode == CommandModeTargetGenLock {
		text.WriteByte(' ')
		text.WriteString(string(sp.tgtGenDefaultCallsign(ctx)))
	}
	if modestr != "" {
		text.WriteString("\n")
	}

	text.WriteString(strings.Join(strings.Fields(sp.previewAreaInput), "\n")) // spaces are rendered as newlines

	ps := sp.currentPrefs()
	style := renderer.TextStyle{
		Font:  sp.systemFont(ctx, ps.CharSize.Lists),
		Color: color,
	}
	f := sp.drawListText(ctx, drawExtent, &ps.PreviewAreaPosition, rewriteDelta(text.String()),
		style, td, "PREVIEW AREA (P)")
	// 2.14: one extrinsic message line, three readout lines, and at least
	// two preview display lines. The manual doesn't give a width; 40
	// columns leaves room past the 32-character input lines.
	f.reserve(style.Font, 40, 6)
	return f
}

func getDuplicateBeaconCodes(ctx *scope.Context) map[av.Squawk]any {
	n := len(ctx.Client.State.UnassociatedFlightPlans) + len(ctx.Client.State.Tracks)
	count := make(map[av.Squawk]int, n)

	for _, trk := range ctx.Client.State.Tracks {
		if trk.IsAssociated() {
			count[trk.FlightPlan.AssignedSquawk]++
		}
	}
	for _, fp := range ctx.Client.State.UnassociatedFlightPlans {
		// The flight plans of unsupported data blocks and coasting tracks
		// were counted with the tracks.
		if fp.Location.IsZero() && (fp.Coast == nil || fp.Coast.CoastedOut) {
			count[fp.AssignedSquawk]++
		}
	}

	dupes := make(map[av.Squawk]any)
	for sq, n := range count {
		if n > 1 {
			dupes[sq] = nil
		}
	}
	return dupes
}

func (sp *Scope) drawVFRList(ctx *scope.Context, drawExtent math.Extent2D, style renderer.TextStyle,
	td *renderer.TextDrawBuilder) listFrame {
	ps := sp.currentPrefs()
	if !ps.VFRList.Visible {
		return listFrame{}
	}

	vfr := util.FilterSlice(ctx.Client.State.UnassociatedFlightPlans,
		func(fp *sim.FlightPlan) bool {
			// Only include NAS VFR flight plans.
			return fp.Rules != av.FlightRulesIFR && fp.Location.IsZero() && fp.PlanType == sim.LocalEnroute &&
				!fp.Suspended && fp.Coast == nil
		})

	for _, fp := range vfr {
		if _, ok := sp.VFRFPFirstSeen[fp.ACID]; !ok {
			sp.VFRFPFirstSeen[fp.ACID] = ctx.InterpolatedSimTime
		}
	}
	// Prune entries for plans no longer in the unassociated list.
	for acid := range sp.VFRFPFirstSeen {
		if !slices.ContainsFunc(vfr, func(fp *sim.FlightPlan) bool { return fp.ACID == acid }) {
			delete(sp.VFRFPFirstSeen, acid)
		}
	}
	slices.SortFunc(vfr, func(a, b *sim.FlightPlan) int {
		return sp.VFRFPFirstSeen[a.ACID].Compare(sp.VFRFPFirstSeen[b.ACID])
	})

	return sp.drawSystemList(ctx, drawExtent, &ps.VFRList.Position, style, td, ListFormatter{
		Title:      "VFR LIST",
		FrameTitle: "VFR LIST (TV)",
		Lines:      ps.VFRList.Lines,
		Entries:    len(vfr),
		FormatLine: func(idx int, sb *strings.Builder) {
			fp := vfr[idx]
			format := ctx.FacilityAdaptation.Lists.VFR.Format
			// TODO: default after INDEX: + in-out-in flight, / dupe acid, * DM message on departure
			sb.WriteString(sp.formatListEntry(ctx, format, fp, map[string]func() string{
				"VFR_STATUS": func() string {
					if seen, ok := sp.VFRFPFirstSeen[fp.ACID]; ok && ctx.InterpolatedSimTime.Sub(seen) > 2*time.Second {
						return "VFR"
					}
					return "   "
				},
			}))
		},
	})
}

func (sp *Scope) drawTABList(ctx *scope.Context, drawExtent math.Extent2D, style renderer.TextStyle,
	td *renderer.TextDrawBuilder) listFrame {
	ps := sp.currentPrefs()
	if !ps.TABList.Visible {
		return listFrame{}
	}

	plans := util.FilterSlice(ctx.Client.State.UnassociatedFlightPlans,
		func(fp *sim.FlightPlan) bool {
			if seen, ok := sp.VFRFPFirstSeen[fp.ACID]; ok {
				// If it's a VFR still waiting for a NAS code, don't show it yet.
				if ctx.InterpolatedSimTime.Sub(seen) < 2*time.Second {
					return false
				}
			}

			if !fp.Location.IsZero() || fp.Suspended || fp.Coast != nil {
				// Unsupported DBs and the flights in the Coast/Suspend list aren't included in the list.
				return false
			}

			// Departures are owned by their assigned position. Resolve list
			// membership through the live consolidation via that position
			// (below) rather than the OwningTCW baked at spawn, so a departure
			// follows its owner as positions consolidate/split; otherwise it
			// stays stuck in the list of whoever was the consolidation master
			// when it spawned.
			if fp.TypeOfFlight != av.FlightTypeDeparture && ctx.UserOwnsFlightPlan(fp) {
				return true
			}

			// TODO: should also include flight plans that we entered but
			// assigned a different initial controller to.

			if fp.InboundHandoffController == "" {
				// Only controlled by virtual
				return false
			}

			return ctx.UserControlsPosition(fp.InboundHandoffController)
		})

	// 2-92: default sort is by ACID
	slices.SortFunc(plans, func(a, b *sim.FlightPlan) int {
		return strings.Compare(string(a.ACID), string(b.ACID))
	})

	dupes := getDuplicateBeaconCodes(ctx)

	return sp.drawSystemList(ctx, drawExtent, &ps.TABList.Position, style, td, ListFormatter{
		Title:      "FLIGHT PLAN",
		FrameTitle: "FLIGHT PLAN (T)",
		Lines:      ps.TABList.Lines,
		Entries:    len(plans),
		FormatLine: func(idx int, sb *strings.Builder) {
			fp := plans[idx]
			// TODO: after INDEX, + in-out-in flight, / dupe acid, * DM message on departure
			haveCode := fp.Rules == av.FlightRulesIFR || ctx.InterpolatedSimTime.Sub(sp.VFRFPFirstSeen[fp.ACID]) > 2*time.Second
			sb.WriteString(sp.formatListEntry(ctx, ctx.FacilityAdaptation.Lists.TAB.Format, fp, map[string]func() string{
				"DUPE_BEACON": func() string {
					if _, ok := dupes[fp.AssignedSquawk]; ok && haveCode {
						return "/"
					}
					return " "
				},
			}))
		},
	})
}

func (sp *Scope) drawAlertList(ctx *scope.Context, drawExtent math.Extent2D, style renderer.TextStyle,
	td *renderer.TextDrawBuilder) listFrame {
	// The alert list can't be hidden.
	var text strings.Builder
	var lists []string
	ps := sp.currentPrefs()

	if ps.DisableMSAW && ps.DisableCAWarnings && ps.DisableMCIWarnings {
		return listFrame{}
	}

	var msaw []sim.Track
	if !ps.DisableMSAW {
		lists = append(lists, "LA")
		for _, trk := range sp.visibleTracks {
			if sp.TrackState[trk.ADSBCallsign].MSAW && trk.IsAssociated() && !trk.FlightPlan.DisableMSAW {
				msaw = append(msaw, trk)
			}
		}

		// Sort by start time
		slices.SortFunc(msaw, func(a, b sim.Track) int {
			sa, sb := sp.TrackState[a.ADSBCallsign], sp.TrackState[b.ADSBCallsign]
			return sa.MSAWStart.Compare(sb.MSAWStart)
		})
	}
	cmpCA := func(a, b CAAircraft) int {
		if c := strings.Compare(string(a.ADSBCallsigns[0]), string(b.ADSBCallsigns[0])); c != 0 {
			return c
		}
		return strings.Compare(string(a.ADSBCallsigns[1]), string(b.ADSBCallsigns[1]))
	}

	var ca, mci []CAAircraft
	if !ps.DisableCAWarnings {
		lists = append(lists, "CA")
		ca = slices.SortedFunc(slices.Values(sp.CAAircraft), cmpCA)
		// TODO: filter out suppressed CA pairs
	}
	if !ps.DisableMCIWarnings {
		lists = append(lists, "MCI")
		mci = slices.SortedFunc(slices.Values(util.FilterSlice(sp.MCIAircraft, func(mci CAAircraft) bool {
			// remove suppressed ones
			trk0, ok0 := ctx.GetTrackByCallsign(mci.ADSBCallsigns[0])
			_, ok1 := ctx.GetTrackByCallsign(mci.ADSBCallsigns[1])
			return ok0 && ok1 && trk0.IsAssociated() &&
				trk0.FlightPlan.MCISuppressedCode != sp.radarTrack(mci.ADSBCallsigns[1]).Squawk
		})), cmpCA)
	}

	n := len(msaw) + len(ca) + len(mci)
	if len(lists) > 0 {
		text.WriteString(strings.Join(lists, "/") + "\n")
		const alertListMaxLines = 50 // this is hard-coded
		if n > alertListMaxLines {
			fmt.Fprintf(&text, "MORE: %d/%d\n", alertListMaxLines, n)
		}

		next := func() (*sim.Track, *CAAircraft, *CAAircraft) {
			if len(msaw) > 0 && (len(ca) == 0 || sp.TrackState[msaw[0].ADSBCallsign].MSAWStart.Before(ca[0].Start)) &&
				(len(mci) == 0 || sp.TrackState[msaw[0].ADSBCallsign].MSAWStart.Before(mci[0].Start)) {
				trk := msaw[0]
				msaw = msaw[1:]
				return &trk, nil, nil
			} else if len(ca) > 0 && (len(mci) == 0 || ca[0].Start.Before(mci[0].Start)) {
				r := &ca[0]
				ca = ca[1:]
				return nil, r, nil
			} else if len(mci) > 0 {
				r := &mci[0]
				mci = mci[1:]
				return nil, nil, r
			} else {
				return nil, nil, nil
			}
		}

		for range min(n, alertListMaxLines) {
			msawtrk, capair, mcipair := next()

			alt := func(trk *sim.Track) string {
				if trk.IsAssociated() && trk.FlightPlan.PilotReportedAltitude != 0 {
					return strconv.Itoa(trk.FlightPlan.PilotReportedAltitude/100) + "*"
				}
				return strconv.Itoa(int((sp.radarTrack(trk.ADSBCallsign).TransponderAltitude + 50) / 100))
			}

			// FIXME: should be using ACIDs for the second two cases.
			if msawtrk != nil {
				fmt.Fprintf(&text, "%-13s%4s LA\n", msawtrk.FlightPlan.ACID, alt(msawtrk))
			} else if capair != nil {
				fmt.Fprintf(&text, "%-17s CA\n", capair.ADSBCallsigns[0]+"*"+capair.ADSBCallsigns[1])
			} else if mcipair != nil {
				// For MCIs, the unassociated track is always the second callsign.
				// Beacon code is reported for MCI or blank if we don't have it.
				_, ok := ctx.GetTrackByCallsign(mcipair.ADSBCallsigns[1])
				if ok && sp.radarTrack(mcipair.ADSBCallsigns[1]).Mode != av.TransponderModeStandby {
					fmt.Fprintf(&text, "%-17s MCI\n",
						string(mcipair.ADSBCallsigns[0])+"*"+sp.radarTrack(mcipair.ADSBCallsigns[1]).Squawk.String())
				} else {
					fmt.Fprintf(&text, "%-17s MCI\n", mcipair.ADSBCallsigns[0]+"*")
				}
			} else {
				break
			}
		}

		if text.Len() > 0 {
			return sp.drawListText(ctx, drawExtent, &ps.AlertList.Position, text.String(),
				style, td, "ALERT LIST (TM)")
		}
	}
	return listFrame{}
}

func (sp *Scope) drawCoastList(ctx *scope.Context, drawExtent math.Extent2D, style renderer.TextStyle, td *renderer.TextDrawBuilder) listFrame {
	// The user's suspended flights, with or without tracks, and coasted-out
	// ones (2.15.2).
	listed := func(fp *sim.FlightPlan) bool {
		return ctx.UserOwnsFlightPlan(fp) &&
			(fp.Suspended && fp.DeleteTime.IsZero() || fp.Coast != nil && fp.Coast.CoastedOut && fp.Location.IsZero())
	}
	var fps []*sim.FlightPlan
	for _, trk := range ctx.Client.State.Tracks {
		if trk.IsAssociated() && listed(trk.FlightPlan) {
			fps = append(fps, trk.FlightPlan)
		}
	}
	for _, fp := range ctx.Client.State.UnassociatedFlightPlans {
		if listed(fp) && !slices.ContainsFunc(fps, func(f *sim.FlightPlan) bool { return f.ACID == fp.ACID }) {
			fps = append(fps, fp)
		}
	}
	// 2.15.2: the most recent entry is at the bottom.
	slices.SortFunc(fps, func(a, b *sim.FlightPlan) int { return a.CoastSuspendTime.Compare(b.CoastSuspendTime) })

	ps := sp.currentPrefs()
	return sp.drawSystemList(ctx, drawExtent, &ps.CoastList.Position, style, td, ListFormatter{
		Title:      "COAST/SUSPEND",
		FrameTitle: "COAST/SUSPEND (TC)",
		Lines:      max(len(fps), ps.CoastList.Lines), // Show all of them
		Entries:    len(fps),
		FormatLine: func(idx int, sb *strings.Builder) {
			fp := fps[idx]
			sb.WriteString(sp.formatListEntry(ctx, ctx.FacilityAdaptation.Lists.CoastSuspend.Format, fp,
				map[string]func() string{
					"STATUS": func() string { return util.Select(fp.Suspended, "S", "C") },
					"ALT":    func() string { return sp.coastListAltitude(ctx, fp) },
				}))
		},
	})
}

// coastListAltitude returns the altitude field of a Coast/Suspend list entry
// (Figure 2-30).
func (sp *Scope) coastListAltitude(ctx *scope.Context, fp *sim.FlightPlan) string {
	pilotReported := func() string {
		return util.Select(fp.PilotReportedAltitude != 0, fmt.Sprintf("%03d*", fp.PilotReportedAltitude/100), "")
	}
	if c := fp.Coast; c != nil {
		if c.Frozen {
			return "ZZ" // frozen before it entered the list
		} else if fp.Suspended {
			return "CST"
		} else if c.LastReport.Mode == av.TransponderModeAltitude {
			return fmt.Sprintf("%03d", int(c.LastReport.TransponderAltitude+50)/100)
		}
		return pilotReported()
	}

	// A suspended flight with a track always shows an altitude of one sort or another.
	trk, ok := ctx.Client.State.GetTrackByACID(fp.ACID)
	if !ok {
		return ""
	} else if rt := sp.radarTrack(trk.ADSBCallsign); rt.Mode == av.TransponderModeAltitude {
		return fmt.Sprintf("%03d", int(rt.TransponderAltitude+50)/100)
	} else if fp.PilotReportedAltitude != 0 {
		return pilotReported()
	}
	return "RDR"
}

func (sp *Scope) drawMapsList(ctx *scope.Context, drawExtent math.Extent2D, style renderer.TextStyle, td *renderer.TextDrawBuilder) listFrame {
	ps := sp.currentPrefs()
	if !ps.VideoMapsList.Visible {
		return listFrame{}
	}

	var text strings.Builder
	format := func(m videomaps.STARSMap) {
		if m.Label == "" {
			return
		}
		_, vis := ps.VideoMapVisible[m.Id]
		text.WriteString(util.Select(vis, ">", " "))
		fmt.Fprintf(&text, "%3d ", m.Id)
		fmtlabel := func(s string) string {
			if len(s) > 8 {
				s = s[:8]
			}
			s = strings.ToUpper(s)
			s = strings.ReplaceAll(s, " ", "_")
			return s
		}
		fmt.Fprintf(&text, "%-8s ", fmtlabel(m.Label))
		text.WriteString(strings.ToUpper(m.Name) + "\n")
	}

	text.WriteString(scope.VideoMapCategoryNames[ps.VideoMapsList.Selection])
	text.WriteByte('\n')
	var m []videomaps.STARSMap
	if ps.VideoMapsList.Selection == scope.VideoMapCurrent {
		for _, vm := range sp.allVideoMaps {
			if _, ok := ps.VideoMapVisible[vm.Id]; ok {
				m = append(m, vm.STARSMap)
			}
		}
	} else {
		for _, vm := range sp.allVideoMaps {
			if vm.Category == int(ps.VideoMapsList.Selection) {
				m = append(m, vm.STARSMap)
			}
		}
	}

	// Sort by number
	slices.SortFunc(m, func(a, b videomaps.STARSMap) int { return a.Id - b.Id })

	// If more than 50, only display the first 50.
	if len(m) > 50 {
		m = m[:50]
	}

	for _, vm := range m {
		format(vm)
	}

	return sp.drawListText(ctx, drawExtent, &ps.VideoMapsList.Position, text.String(),
		style, td, "MAPS")
}

func (sp *Scope) drawRestrictionAreasList(ctx *scope.Context, drawExtent math.Extent2D, style renderer.TextStyle, td *renderer.TextDrawBuilder) listFrame {
	ps := sp.currentPrefs()
	if !ps.RestrictionAreaList.Visible {
		return listFrame{}
	}

	// Collect all restriction areas with their indices
	type indexedRA struct {
		ra  av.RestrictionArea
		idx int
	}
	var areas []indexedRA
	for idx, ra := range util.SortedMap(ctx.Client.State.RestrictionAreas) {
		areas = append(areas, indexedRA{ra, idx})
	}

	return sp.drawSystemList(ctx, drawExtent, &ps.RestrictionAreaList.Position, style, td, ListFormatter{
		Title:      "GEO RESTRICTIONS",
		FrameTitle: "GEO RESTRICTIONS (TRA)",
		Lines:      len(areas), // Show all restriction areas
		Entries:    len(areas),
		FormatLine: func(idx int, sb *strings.Builder) {
			area := areas[idx]
			if settings, ok := ps.RestrictionAreaSettings[area.idx]; ok && settings.Visible {
				sb.WriteByte('>')
			} else {
				sb.WriteByte(' ')
			}
			fmt.Fprintf(sb, "%-3d ", area.idx)
			if area.ra.Title != "" {
				sb.WriteString(strings.ToUpper(area.ra.Title))
			} else {
				sb.WriteString(strings.ToUpper(area.ra.Text[0]))
			}
		},
	})
}

func (sp *Scope) drawCRDAStatusList(ctx *scope.Context, drawExtent math.Extent2D, style renderer.TextStyle,
	td *renderer.TextDrawBuilder) listFrame {
	ps := sp.currentPrefs()
	if !ps.CRDAStatusList.Visible {
		return listFrame{}
	}

	// Pre-compute the line data since it needs stateful processing
	var lines []string
	for i, crda := range ps.CRDA.RunwayPairState {
		var line strings.Builder
		if !crda.Enabled {
			line.WriteString(" ")
		} else {
			line.WriteString(util.Select(crda.Mode == CRDAModeStagger, "S", "T"))
		}

		pair := sp.CRDAPairs[i]
		line.WriteString(strconv.Itoa(pair.Index))
		line.WriteByte(' ')
		line.WriteString(string(pair.Airport) + " ")
		line.WriteString(pair.getRegionsString())
		if crda.Enabled {
			for line.Len() < 16 {
				line.WriteByte(' ')
			}
			line.WriteString(string(ctx.UserPrimaryPosition()))
		}
		lines = append(lines, line.String())
	}

	return sp.drawSystemList(ctx, drawExtent, &ps.CRDAStatusList.Position, style, td, ListFormatter{
		Title:      "CRDA STATUS",
		FrameTitle: "CRDA STATUS (TN)",
		Lines:      len(lines), // Show all CRDA pairs
		Entries:    len(lines),
		FormatLine: func(idx int, sb *strings.Builder) {
			sb.WriteString(lines[idx])
		},
	})
}

func (sp *Scope) drawMCISuppressionList(ctx *scope.Context, drawExtent math.Extent2D, style renderer.TextStyle,
	td *renderer.TextDrawBuilder) listFrame {
	ps := sp.currentPrefs()
	if !ps.MCISuppressionList.Visible {
		return listFrame{}
	}

	// Filter tracks with MCI suppression
	mciTracks := util.FilterSlice(sp.visibleTracks, func(trk sim.Track) bool {
		return trk.IsAssociated() && trk.FlightPlan.MCISuppressedCode != av.Squawk(0)
	})

	return sp.drawSystemList(ctx, drawExtent, &ps.MCISuppressionList.Position, style, td, ListFormatter{
		Title:      "MCI SUPPRESSION",
		FrameTitle: "MCI SUPPRESSION (TQ)",
		Lines:      len(mciTracks), // Show all MCI tracks
		Entries:    len(mciTracks),
		FormatLine: func(idx int, sb *strings.Builder) {
			trk := mciTracks[idx]
			fp := trk.FlightPlan
			sb.WriteString(sp.formatListEntry(ctx, ctx.FacilityAdaptation.Lists.MCISuppression.Format, fp,
				map[string]func() string{
					"SUPP_BEACON": func() string { return trk.FlightPlan.MCISuppressedCode.String() },
				}))
		},
	})
}

func (sp *Scope) drawTowerList(ctx *scope.Context, drawExtent math.Extent2D, airport av.ICAOAirportCode, towerIndex int,
	style renderer.TextStyle, td *renderer.TextDrawBuilder) listFrame {
	ps := sp.currentPrefs()
	loc := ctx.Client.State.Airports[airport].Location
	m := make(map[float32]string)
	for _, trk := range sp.visibleTracks {
		if trk.IsAssociated() && trk.ArrivalAirport == airport {
			dist := math.NMDistance2LL(loc, sp.radarTrack(trk.ADSBCallsign).Location)
			// We'll punt on the chance that two aircraft have the
			// exact same distance to the airport...
			m[dist] = sp.formatListEntry(ctx, ctx.FacilityAdaptation.Lists.Tower.Format, trk.FlightPlan, nil)
		}
	}

	k := util.SortedMapKeys(m)

	return sp.drawSystemList(ctx, drawExtent, &ps.TowerLists[towerIndex].Position, style, td, ListFormatter{
		Title:      db.AirportDisplayId(airport) + " TOWER",
		FrameTitle: db.AirportDisplayId(airport) + " TOWER (P" + strconv.Itoa(towerIndex+1) + ")",
		Lines:      ps.TowerLists[towerIndex].Lines,
		Entries:    len(k),
		FormatLine: func(idx int, sb *strings.Builder) {
			sb.WriteString(m[k[idx]])
		},
	})
}

func (sp *Scope) drawSignOnList(ctx *scope.Context, drawExtent math.Extent2D, style renderer.TextStyle, td *renderer.TextDrawBuilder) listFrame {
	ps := sp.currentPrefs()
	if !ps.SignOnList.Visible {
		return listFrame{}
	}

	if ctrl := ctx.UserController(); ctrl != nil {
		signOnTime := ctx.Client.SessionStats.SignOnTime
		initials := ctx.Client.SessionStats.Initials
		if initials != "" {
			initials = " " + initials
		}
		s := string(ctx.UserTCW) + initials + " " + signOnTime.UTC().Format("1504")
		return sp.drawListText(ctx, drawExtent, &ps.SignOnList.Position, s,
			style, td, "SIGN ON (TS)")
	}
	return listFrame{}
}

func (sp *Scope) drawCoordinationLists(ctx *scope.Context, drawExtent math.Extent2D, transforms scope.Transformations,
	td *renderer.TextDrawBuilder) []listFrame {
	ps := sp.currentPrefs()
	font := sp.systemFont(ctx, ps.CharSize.Lists)
	titleStyle := renderer.TextStyle{
		Font:  font,
		Color: ps.Brightness.Lists.ScaleRGB(sp.Colors.List),
	}

	normalizedToWindow := func(p [2]float32) [2]float32 {
		return [2]float32{p[0] * drawExtent.Width(), p[1] * drawExtent.Height()}
	}

	releaseDepartures := ctx.Client.State.GetSTARSReleaseDepartures()

	var frames []listFrame
	fa := ctx.FacilityAdaptation

	// Per airport, the set of owners that have a dedicated (owner-scoped) list.
	// A catch-all list (no owner_tcp) shows only the remainder -- departures
	// whose owner has no dedicated list -- so each departure lands in exactly
	// one list.
	dedicatedOwners := make(map[av.ICAOAirportCode]map[sim.TCP]bool)
	for _, cl := range fa.Lists.Coordination {
		if cl.OwnerTCP == "" {
			continue
		}
		for _, ap := range cl.Airports {
			if dedicatedOwners[ap] == nil {
				dedicatedOwners[ap] = make(map[sim.TCP]bool)
			}
			dedicatedOwners[ap][cl.OwnerTCP] = true
		}
	}

	for i, cl := range fa.Lists.Coordination {
		listStyle := renderer.TextStyle{
			Font:  font,
			Color: ps.Brightness.Lists.ScaleRGB(util.Select(cl.YellowEntries, sp.Colors.TextWarning, sp.Colors.List)),
		}
		dimStyle := renderer.TextStyle{
			Font:  font,
			Color: listStyle.Color.Scale(0.5),
		}

		// Auto-place the list if we haven't drawn it before
		list := ps.CoordinationLists[cl.Id]
		if list == nil {
			list = &CoordinationList{
				Group: cl.Name,
				BasicSTARSList: BasicSTARSList{
					Position: [2]float32{.25, .9 - .08*float32(i)},
					Lines:    10,
				},
			}
			if ps.CoordinationLists == nil {
				ps.CoordinationLists = make(map[string]*CoordinationList)
			}
			ps.CoordinationLists[cl.Id] = list
		}

		// Get the aircraft that should be included in this list: ones that
		// are from one of this list's departure airports and haven't been
		// deleted from the list by the controller.
		rel := util.FilterSlice(releaseDepartures,
			func(dep sim.ReleaseDeparture) bool {
				if !ctx.UserControlsPosition(dep.DepartureController) {
					return false
				}

				if !slices.Contains(cl.Airports, dep.DepartureAirport) {
					return false
				}
				// An owner-scoped list shows only its owner's departures; a
				// catch-all list shows the remainder -- departures whose owner
				// has no dedicated list -- so each departure lands in one list.
				if cl.OwnerTCP != "" {
					if dep.DepartureController != cl.OwnerTCP {
						return false
					}
				} else if dedicatedOwners[dep.DepartureAirport][dep.DepartureController] {
					return false
				}
				for callsign, state := range sp.TrackState {
					if callsign == dep.ADSBCallsign {
						return !state.ReleaseDeleted
					}
				}
				return true // shouldn't get here
			})
		if len(rel) == 0 && !ps.DisplayEmptyCoordinationLists {
			continue
		}

		startPos := normalizedToWindow(list.Position)
		pw := startPos
		maxX := pw[0]

		halfSeconds := time.Now().UnixMilli() / 500
		blinkDim := halfSeconds&1 == 0

		addText := func(s string, style renderer.TextStyle) {
			pw = td.AddText(s, pw, style)
			maxX = max(maxX, startPos[0]+font.LayoutBounds(s, 0).Width())
		}

		rows := 1 + list.Lines
		if list.AutoRelease {
			addText(strings.ToUpper(cl.Name)+"    AUTO\n", titleStyle)
		} else {
			addText(strings.ToUpper(cl.Name)+"\n", titleStyle)
		}
		if len(rel) > list.Lines {
			addText(fmt.Sprintf("MORE: %d/%d\n", list.Lines, len(rel)), listStyle)
			rows++
		}
		var text strings.Builder
		for i := range min(len(rel), list.Lines) {
			dep := rel[i]
			text.Reset()
			text.WriteString("     ")
			if idx := slices.IndexFunc(ctx.Client.State.UnassociatedFlightPlans,
				func(fp *sim.FlightPlan) bool { return string(fp.ACID) == string(dep.ADSBCallsign) }); idx == -1 {
				fmt.Fprintf(&text, " %-10s NO FP\n", string(dep.ADSBCallsign))
			} else {
				fp := ctx.Client.State.UnassociatedFlightPlans[idx]
				text.WriteString(sp.formatListEntry(ctx, cl.Format, fp, map[string]func() string{
					"ACKED": func() string { return util.Select(dep.Released, "+", " ") },
				}))
				text.WriteString("\n")
			}
			addText(rewriteDelta(text.String()), util.Select(!dep.Released && blinkDim, dimStyle, listStyle))
		}

		f := listFrame{
			bounds: math.Extent2D{
				P0: [2]float32{startPos[0], pw[1]},
				P1: [2]float32{maxX, startPos[1]},
			},
			title: strings.ToUpper(cl.Name),
			pos:   &list.Position,
		}
		f.reserve(font, 0, rows)
		frames = append(frames, f)
	}

	return frames
}
