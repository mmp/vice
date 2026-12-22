// eram/wxviews.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"fmt"
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

// The weather station views: ALTIM SET, which shows the stations' altimeter
// settings, and WX REPORT, which shows their METARs, with the AR and WR
// commands that add stations to them.

///////////////////////////////////////////////////////////////////////////
// ALTIM SET

// drawAltimSetView renders the ALTIM SET floating window.
func (ep *Scope) drawAltimSetView(ctx *scope.Context, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	ps := ep.currentPrefs()
	if !ps.AltimSet.Visible {
		return
	}

	// A pick on an entry offers to delete it (4.2.1.1.2).
	var rows []Row
	for i, icao := range ep.AltimSetAirports {
		if icao == "" {
			rows = append(rows, Row{})
			continue
		}
		row := ep.altimRow(ctx, icao)
		row.OnClick = func(c RowClick) {
			ep.openRowPickArea(ctx, c, "DELETE "+string(icao), func() { ep.removeAltimSetEntry(i) })
		}
		rows = append(rows, row)
	}

	ep.DrawView(ctx, transforms, cb, View{
		Prefs: &ps.AltimSet.ViewPreferences,
		ID:    "altim-set",
		Title: "ALTIM SET",
		Menu:  altimSetMenu{},
		RowSource: &ViewRowSource{
			Rows:                  rows,
			FontIndex:             ps.AltimSet.Font,
			ContentChars:          altimSetEntryChars,
			MaxCols:               ps.AltimSet.Col,
			VisibleRows:           ps.AltimSet.Lines,
			ReserveBadgeColumn:    true,
			TearOffs:              &altimSetTearOffs,
			ShowTearOffBars:       ps.AltimSet.ShowIndicators,
			RowSpacing:            RowSpacingCompact,
			ScrollState:           &ep.altimSetScroll,
			EmptyKeepsColumnWidth: true,
		},
	})
}

// addAltimSetStation puts icao in the first empty position of the ALTIM SET
// view, looking down each column from the left, or after the last entry if
// there is none (4.2.1.1.2).
func (ep *Scope) addAltimSetStation(icao av.ICAOAirportCode) {
	if i := slices.Index(ep.AltimSetAirports, ""); i >= 0 {
		ep.AltimSetAirports[i] = icao
	} else {
		ep.AltimSetAirports = append(ep.AltimSetAirports, icao)
	}
}

// The columns of an ALTIM SET entry, in characters: the station, the
// observation time, and the altimeter setting (figure 4-8).
const (
	altimSetTimeCol    = len("MMMMM   ")
	altimSetSettingCol = len("MMMMM   1353  ")
	altimSetEntryChars = len("MMMMM   1353  999")
)

// altimSetTearOffs are the tear-offs of the ALTIM SET view's entries, by
// ICAO code.
var altimSetTearOffs = entryTearOffs{
	locations: func(ep *Scope) *map[string]math.Point2LL { return &ep.currentPrefs().AltimSet.TearOffs },
	tearOff: func(ep *Scope, ctx *scope.Context, id string) (entryTearOff, bool) {
		icao := av.ICAOAirportCode(id)
		if !slices.Contains(ep.AltimSetAirports, icao) {
			return entryTearOff{}, false
		}
		ps := ep.currentPrefs()
		return entryTearOff{
			ViewRowSource: ViewRowSource{
				Rows:               []Row{ep.altimRow(ctx, icao)},
				FontIndex:          ps.AltimSet.Font,
				ContentChars:       altimSetEntryChars,
				ReserveBadgeColumn: true,
				RowSpacing:         RowSpacingCompact,
			},
			brightness: ps.AltimSet.Bright,
			border:     ps.AltimSet.ShowBorder,
		}, true
	},
}

// removeAltimSetEntry removes the idx'th entry of the ALTIM SET view and
// its tear-off. Its position stays empty, so the entries after it don't
// move (4.2.1.1.2); empty positions after the last entry are dropped so
// the view contracts.
func (ep *Scope) removeAltimSetEntry(idx int) {
	delete(ep.currentPrefs().AltimSet.TearOffs, string(ep.AltimSetAirports[idx]))
	ep.AltimSetAirports[idx] = ""
	n := len(ep.AltimSetAirports)
	for n > 0 && ep.AltimSetAirports[n-1] == "" {
		n--
	}
	ep.AltimSetAirports = ep.AltimSetAirports[:n]
}

// altimRow builds one ALTIM SET row. Its text is the row's Label, which is
// not word-wrapped, so the columns keep their spacing.
func (ep *Scope) altimRow(ctx *scope.Context, icao av.ICAOAirportCode) Row {
	metar, ok := ctx.Client.State.METAR[icao]
	e := makeAltimSetEntry(metar, ok, ctx.Client.State.SimTime.Time())
	label := fmt.Sprintf("%-5s   %4s  %3s", db.AirportDisplayId(icao), e.time, e.setting)
	row := Row{TearOff: string(icao), Label: label}
	if !e.staleTime && !e.belowStandard {
		return row
	}

	ps := ep.currentPrefs()
	font := ep.ERAMFont(ps.AltimSet.Font)
	color := ep.viewTextColor(ps.AltimSet.Bright)
	cw := charWidth(font)
	// The underline is 2px below the bottom of the digits' ink, so it
	// follows the glyphs' descent at every font size.
	inkBottom := font.InkBounds("0123456789", 0).P0[1]
	underline := func(origin [2]float32, col, n int, b *ViewBuilders) {
		x, y := origin[0]+float32(col)*cw, origin[1]+inkBottom-2
		b.Ld.AddLine([2]float32{x, y}, [2]float32{x + float32(n)*cw, y}, color)
	}
	row.AfterDraw = func(_ math.Extent2D, origin [2]float32, b *ViewBuilders) {
		if e.staleTime {
			underline(origin, altimSetTimeCol, len(e.time), b)
		}
		if e.belowStandard {
			underline(origin, altimSetSettingCol, len(e.setting), b)
		}
	}
	return row
}

const (
	// altimStaleAge is the age at which an altimeter report's time is
	// underlined (9.4).
	altimStaleAge = 65 * time.Minute
	// altimTooOldAge is the default age at which an altimeter report is too
	// old to use and its setting is shown as missing (9.4).
	altimTooOldAge = 120 * time.Minute
)

// altimSetEntry is what the ALTIM SET view shows for a station: the time
// in UTC HHMM and the last three digits of the altimeter setting, or -M-.
type altimSetEntry struct {
	time, setting string
	// staleTime is set when the report is more than altimStaleAge old.
	staleTime bool
	// belowStandard is set when the setting is below 29.92.
	belowStandard bool
}

// makeAltimSetEntry returns the station's entry at now, given its METAR if
// ok. A report that is altimTooOldAge old shows -M- and the time it became
// too old (4.2.1.1.2, 9.4); a station with no report or no altimeter in its
// report shows -M- with no time.
func makeAltimSetEntry(metar wx.METAR, ok bool, now time.Time) altimSetEntry {
	hhmm := func(t time.Time) string { return t.UTC().Format("1504") }
	altim := int(math.Round(metar.Altimeter_inHg() * 100))
	switch {
	case !ok || altim <= 0:
		return altimSetEntry{setting: "-M-"}
	case now.Sub(metar.Time) >= altimTooOldAge:
		return altimSetEntry{time: hhmm(metar.Time.Add(altimTooOldAge)), setting: "-M-"}
	default:
		return altimSetEntry{
			time:          hhmm(metar.Time),
			setting:       fmt.Sprintf("%03d", altim%1000),
			staleTime:     now.Sub(metar.Time) > altimStaleAge,
			belowStandard: altim < 2992,
		}
	}
}

// altimSetMenu is the ALTIM SET view's menu (figure 4-10).
type altimSetMenu struct{}

func (altimSetMenu) title() string { return "AS" }

func (altimSetMenu) rows(ep *Scope, _ *scope.Context) []MenuItem {
	ps := ep.currentPrefs()
	template := makeActionMenuItem("TEMPLATE", func(MenuClickType) {})
	// The cursor starts on TEMPLATE (4.2.1.3.1).
	template.PlaceCursor = true
	return []MenuItem{
		ep.makeBooleanMenuItem(&ps.AltimSet.Opaque, "O", "T"),
		ep.makeToggleMenuItem(&ps.AltimSet.ShowBorder, "BORDER"),
		ep.makeToggleMenuItem(&ps.AltimSet.ShowIndicators, "TEAROFF"),
		{Label: fmt.Sprintf("LINES %d", ps.AltimSet.Lines), BgColor: colors.popup.backgroundGreen, Color: colors.popup.text,
			OnClick: func(click MenuClickType) bool {
				adjustMenuValue(ep, &ps.AltimSet.Lines, click, 3, 24, 1)
				maxOffset := max(0, len(ep.AltimSetAirports)-ps.AltimSet.Lines)
				ep.altimSetScroll.Offset = math.Clamp(ep.altimSetScroll.Offset, 0, maxOffset)
				return false
			}},
		makeIntMenuItem(ep, &ps.AltimSet.Col, "COL", 1, 4, 1),
		makeIntMenuItem(ep, &ps.AltimSet.Font, "FONT", 1, 3, 1),
		makeIntMenuItem(ep, &ps.AltimSet.Bright, "BRIGHT", 0, 100, 2),
		template,
	}
}

///////////////////////////////////////////////////////////////////////////
// WX View

// drawWXView renders the WX floating window.
func (ep *Scope) drawWXView(ctx *scope.Context, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	ps := ep.currentPrefs()
	if !ps.WX.Visible {
		return
	}

	// A pick on an entry offers to delete it (4.2.20.2).
	var rows []Row
	for i, icao := range ep.WXReportStations {
		row := wxRow(ctx, icao)
		row.OnClick = func(c RowClick) {
			ep.openRowPickArea(ctx, c, "DELETE "+string(icao), func() { ep.removeWXReportStation(i) })
		}
		rows = append(rows, row)
	}

	ep.DrawView(ctx, transforms, cb, View{
		Prefs: &ps.WX.ViewPreferences,
		ID:    "wx",
		Title: "WX",
		Menu:  wxReportMenu{},
		RowSource: &ViewRowSource{
			Rows:               rows,
			FontIndex:          ps.WX.Font,
			ContentChars:       wxEntryChars,
			MaxCols:            1,
			VisibleRows:        ps.WX.Lines,
			ReserveBadgeColumn: true,
			TearOffs:           &wxTearOffs,
			ShowTearOffBars:    ps.WX.ShowIndicators,
			RowSpacing:         RowSpacingAiry,
			ScrollState:        &ep.wxScroll,
		},
	})
}

// wxEntryChars is the width of a WX REPORT entry; its observation wraps
// to fit.
const wxEntryChars = 24

// wxTearOffs are the tear-offs of the WX REPORT view's entries, by ICAO
// code. A torn-off entry stays displayed while the view is suppressed
// (4.2.20.2).
var wxTearOffs = entryTearOffs{
	locations: func(ep *Scope) *map[string]math.Point2LL { return &ep.currentPrefs().WX.TearOffs },
	tearOff: func(ep *Scope, ctx *scope.Context, id string) (entryTearOff, bool) {
		icao := av.ICAOAirportCode(id)
		if !slices.Contains(ep.WXReportStations, icao) {
			return entryTearOff{}, false
		}
		ps := ep.currentPrefs()
		return entryTearOff{
			ViewRowSource: ViewRowSource{
				Rows:               []Row{wxRow(ctx, icao)},
				FontIndex:          ps.WX.Font,
				ContentChars:       wxEntryChars,
				ReserveBadgeColumn: true,
				RowSpacing:         RowSpacingAiry,
			},
			brightness: ps.WX.Bright,
			border:     ps.WX.ShowBorder,
		}, true
	},
}

// removeWXReportStation removes the idx'th station of the WX REPORT view
// and its tear-off.
func (ep *Scope) removeWXReportStation(idx int) {
	delete(ep.currentPrefs().WX.TearOffs, string(ep.WXReportStations[idx]))
	ep.WXReportStations = slices.Delete(ep.WXReportStations, idx, idx+1)
}

// wxRow returns a station's entry in the WX REPORT view.
func wxRow(ctx *scope.Context, icao av.ICAOAirportCode) Row {
	return Row{TearOff: string(icao), Label: db.AirportDisplayId(icao), Body: wxMetarBody(ctx, icao)}
}

// wxMetarBody returns the row body text for a station: the wrappable METAR
// text (HHMM + remaining fields) when METAR data is available, or "-M-" as
// a status placeholder otherwise.
func wxMetarBody(ctx *scope.Context, icao av.ICAOAirportCode) string {
	metar, ok := ctx.Client.State.METAR[icao]
	if !ok || metar.Raw == "" {
		return "-M-"
	}

	// Find the time-group token: digits followed by 'Z'. (Plain strings.Index
	// would match the 'Z' inside station IDs like "CYYZ".)
	rawFields := strings.Fields(metar.Raw)
	timeField := slices.IndexFunc(rawFields, func(f string) bool {
		return len(f) >= 5 && f[len(f)-1] == 'Z' && util.IsAllNumbers(f[:len(f)-1])
	})
	if timeField == -1 {
		return "-M-"
	}

	tok := rawFields[timeField]
	body := tok[len(tok)-5 : len(tok)-1]
	if timeField+1 < len(rawFields) {
		body += " " + strings.Join(rawFields[timeField+1:], " ")
	}
	return body
}

// wxReportMenu is the WX REPORT view's menu.
type wxReportMenu struct{}

func (wxReportMenu) title() string { return "WX" }

func (wxReportMenu) rows(ep *Scope, _ *scope.Context) []MenuItem {
	ps := ep.currentPrefs()
	return []MenuItem{
		ep.makeBooleanMenuItem(&ps.WX.Opaque, "O", "T"),
		ep.makeToggleMenuItem(&ps.WX.ShowBorder, "BORDER"),
		ep.makeToggleMenuItem(&ps.WX.ShowIndicators, "TEAROFF"),
		makeIntMenuItem(ep, &ps.WX.Lines, "LINES", 3, 24, 1),
		makeIntMenuItem(ep, &ps.WX.Font, "FONT", 1, 3, 1),
		makeIntMenuItem(ep, &ps.WX.Bright, "BRIGHT", 0, 100, 2),
	}
}

///////////////////////////////////////////////////////////////////////////
// AR and WR

// isStationID reports whether s has the two to five characters of an
// altimeter or weather station identifier (4.2.1.1.2, 4.2.20.1).
func isStationID(s string) bool {
	return len(s) >= 2 && len(s) <= 5
}

func lookupCommandAirport(airport string) (av.ICAOAirportCode, bool) {
	airport = strings.ToUpper(strings.TrimSpace(airport))
	if !isStationID(airport) {
		return "", false
	}
	// Users type an airport's FAA id or, less often, its full ICAO id.
	if ap, ok := db.DB.LookupFAAAirport(av.FAAAirportCode(airport)); ok {
		return ap.Id, true
	}
	if ap, ok := db.DB.LookupICAOAirport(av.ICAOAirportCode(airport)); ok {
		return ap.Id, true
	}
	return "", false
}

func handleAltimAdd(ep *Scope, ctx *scope.Context, airport string) (CommandStatus, error) {
	airport = strings.ToUpper(strings.TrimSpace(airport))
	if len(airport) == 0 {
		return CommandStatus{}, NewError("REJECT - AR - MISSING AIRPORT")
	}
	if !isStationID(airport) {
		return CommandStatus{}, NewError("REJECT - AR - INVALID AIRPORT CODE")
	}

	// Confirm airport exists in the database
	icao, ok := lookupCommandAirport(airport)
	if !ok {
		return CommandStatus{}, NewError("REJECT - AR - UNKNOWN AIRPORT")
	}

	// Toggle: if already in the list, remove it.
	if i := slices.Index(ep.AltimSetAirports, icao); i >= 0 {
		ep.removeAltimSetEntry(i)
		return CommandStatus{feedbackArea: []string{"ACCEPT", "ALTIMETER REQ"}}, nil
	}

	ep.addAltimSetStation(icao)

	// Make the window visible when the first airport is added.
	ps := ep.currentPrefs()
	ps.AltimSet.Visible = true

	requestMETARIfMissing(ctx, icao)

	return CommandStatus{feedbackArea: []string{"ACCEPT", "ALTIMETER REQ"}}, nil
}

// WR - WX REPORT Add Airport Handler

// handleWXReportAdd adds up to three stations to the WX REPORT view, or
// removes those already in it (4.2.20.2).
func handleWXReportAdd(ep *Scope, ctx *scope.Context, stations string) (CommandStatus, error) {
	ids := strings.Fields(strings.ToUpper(stations))
	if len(ids) > 3 {
		return CommandStatus{}, ErrMessageTooLong
	}

	var icaos []av.ICAOAirportCode
	for _, id := range ids {
		if !isStationID(id) {
			return CommandStatus{}, NewError("REJECT - WR - INVALID AIRPORT CODE")
		}
		icao, ok := lookupCommandAirport(id)
		if !ok {
			return CommandStatus{}, NewError("REJECT - WR - UNKNOWN AIRPORT")
		}
		icaos = append(icaos, icao)
	}

	// Added stations go to the top of the list in the order given.
	for _, icao := range slices.Backward(icaos) {
		toggleWXReportStation(ep, ctx, icao)
	}

	return CommandStatus{feedbackArea: []string{"ACCEPT", "WEATHER STAT REQ"}}, nil
}

// toggleWXReportStation adds the station to the top of the WX REPORT view,
// or removes it if it is already there.
func toggleWXReportStation(ep *Scope, ctx *scope.Context, icao av.ICAOAirportCode) {
	if i := slices.Index(ep.WXReportStations, icao); i >= 0 {
		ep.removeWXReportStation(i)
		return
	}

	ep.WXReportStations = slices.Insert(ep.WXReportStations, 0, icao)

	// Make the window visible when the first airport is added.
	ps := ep.currentPrefs()
	ps.WX.Visible = true

	requestMETARIfMissing(ctx, icao)
}

// requestMETARIfMissing asks the server to start supplying METAR for icao
// when the client has not yet seen any METAR for that airport. The RPC
// is fire-and-forget: if the server rejects the airport the row keeps
// showing "-M-", matching the behavior for known airports without
// bundled data.
func requestMETARIfMissing(ctx *scope.Context, icao av.ICAOAirportCode) {
	if _, ok := ctx.Client.State.METAR[icao]; !ok {
		ctx.Client.AddMETARAirport(icao)
	}
}

// WR R - WX REPORT Display (show METAR in Response Area)

func handleWXReportDisplay(ep *Scope, ctx *scope.Context, airport string) (CommandStatus, error) {
	airport = strings.ToUpper(strings.TrimSpace(airport))
	if len(airport) == 0 {
		return CommandStatus{}, NewError("REJECT - WR R - MISSING AIRPORT")
	}
	if !isStationID(airport) {
		return CommandStatus{}, NewError("REJECT - WR R - INVALID AIRPORT CODE")
	}

	// Confirm airport exists in the database
	icao, ok := lookupCommandAirport(airport)
	if !ok {
		return CommandStatus{}, NewError("REJECT - WR R - UNKNOWN AIRPORT")
	}

	// Get METAR from the pre-populated wx system
	metar, hasMetar := ctx.Client.State.METAR[icao]

	// Determine what to display
	var displayText string
	if hasMetar && metar.Raw != "" {
		displayText = metar.Raw
	} else {
		displayText = fmt.Sprintf("NO DATA\n%s", icao)
	}

	ep.responseArea = formatInput(displayText)

	return CommandStatus{}, nil
}
