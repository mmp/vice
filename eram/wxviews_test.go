// eram/wxviews_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/wx"
)

// AR and WR take station identifiers of two to five characters (4.2.1.1.2,
// 4.2.20.1); those that are not in the database are unknown rather than
// invalid.
func TestStationIDLength(t *testing.T) {
	db.InitDB()
	InitCommands()
	h := makeTrackTestHarness()
	for _, tc := range []struct {
		cmd, want string
	}{
		{"AR Q", "REJECT - AR - INVALID AIRPORT CODE"},
		{"AR QQ", "REJECT - AR - UNKNOWN AIRPORT"},
		{"AR QQQQQ", "REJECT - AR - UNKNOWN AIRPORT"},
		{"AR QQQQQQ", "REJECT - AR - INVALID AIRPORT CODE"},
		{"WR QQQQQ", "REJECT - WR - UNKNOWN AIRPORT"},
		{"WR R QQ", "REJECT - WR R - UNKNOWN AIRPORT"},
	} {
		if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, tc.cmd, nil, nil); err == nil || err.Error() != tc.want {
			t.Errorf("%s: got error %v, want %s", tc.cmd, err, tc.want)
		}
	}
}

// WR adds up to three stations at once, or removes them (4.2.20.2).
func TestWXReportStations(t *testing.T) {
	db.InitDB()
	InitCommands()
	h := makeTrackTestHarness()
	h.ctx.Client.State.METAR = map[av.ICAOAirportCode]wx.METAR{"KJFK": {}, "KBOS": {}, "KEWR": {}}

	for _, tc := range []struct {
		cmd  string
		err  error
		want []av.ICAOAirportCode
	}{
		{"WR KJFK BOS KEWR", nil, []av.ICAOAirportCode{"KJFK", "KBOS", "KEWR"}},
		{"WR KBOS", nil, []av.ICAOAirportCode{"KJFK", "KEWR"}},
		{"WR KJFK QQQQQ", NewError("REJECT - WR - UNKNOWN AIRPORT"), []av.ICAOAirportCode{"KJFK", "KEWR"}},
		{"WR KJFK KBOS KEWR KJFK", ErrMessageTooLong, []av.ICAOAirportCode{"KJFK", "KEWR"}},
	} {
		_, err, _ := h.ep.tryExecuteUserCommand(h.ctx, tc.cmd, nil, nil)
		if (err == nil) != (tc.err == nil) || (err != nil && err.Error() != tc.err.Error()) ||
			!slices.Equal(h.ep.WXReportStations, tc.want) {
			t.Errorf("%s: got %v, error %v; want %v, error %v", tc.cmd, h.ep.WXReportStations, err, tc.want, tc.err)
		}
	}
}

// AR puts a station in the first empty position of the ALTIM SET view and
// removes one by emptying its position (4.2.1.1.2).
func TestAltimSetStations(t *testing.T) {
	db.InitDB()
	InitCommands()
	h := makeTrackTestHarness()
	h.ctx.Client.State.METAR = map[av.ICAOAirportCode]wx.METAR{"KJFK": {}, "KBOS": {}, "KEWR": {}, "KLGA": {}}

	for _, tc := range []struct {
		cmd  string
		want []av.ICAOAirportCode
	}{
		{"AR KJFK", []av.ICAOAirportCode{"KJFK"}},
		{"AR BOS", []av.ICAOAirportCode{"KJFK", "KBOS"}},
		{"AR KEWR", []av.ICAOAirportCode{"KJFK", "KBOS", "KEWR"}},
		{"AR KJFK", []av.ICAOAirportCode{"", "KBOS", "KEWR"}},
		{"AR KEWR", []av.ICAOAirportCode{"", "KBOS"}},
		{"AR KLGA", []av.ICAOAirportCode{"KLGA", "KBOS"}},
		{"AR KBOS", []av.ICAOAirportCode{"KLGA"}},
	} {
		if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, tc.cmd, nil, nil); err != nil ||
			!slices.Equal(h.ep.AltimSetAirports, tc.want) {
			t.Errorf("%s: got %q, error %v; want %q", tc.cmd, h.ep.AltimSetAirports, err, tc.want)
		}
	}
}

// The ALTIM SET view gives the observation time in UTC, whatever zone the
// METAR's time was decoded in.
func TestAltimSetTimeIsUTC(t *testing.T) {
	obs := time.Date(2026, 10, 20, 22, 37, 0, 0, time.UTC)
	metar := wx.METAR{Time: obs.In(time.FixedZone("EDT", -4*60*60))}
	if ts, _, _ := altimMetarForDisplay(metar); ts != "2237" {
		t.Errorf("got time %q; want %q", ts, "2237")
	}
}
