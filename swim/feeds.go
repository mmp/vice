// swim/feeds.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// Package swim encodes the messages of the FAA SWIM feeds compactly, and
// decodes them again.
//
// Most of the volume of the feeds is positions of aircraft, and each position
// repeats everything else that is known about its aircraft. The encoder splits
// messages into records, groups the records by the aircraft or other subject
// that they describe, and stores each XML path as a column that holds only the
// changes from one record of a subject to the next.
package swim

import (
	"slices"
	"strings"
)

// Feed describes one SWIM feed: how its messages split into records, and
// which parts of them are not worth storing.
type Feed struct {
	Name string

	// records are the paths of the elements that each hold one record. A
	// message without any is a single record.
	records []string
	// keys are the alternatives for identifying a record's subject. Each is
	// the names of elements or attributes; the first with all of its names
	// present is used. A record that has none is grouped by its destination.
	keys [][]string
	// clock is the path of the value that gives a record's time. The sender's
	// time is stored for records that don't have it.
	clock string
	// drop are the paths of values that are never stored.
	drop []string
	// once are the paths of values stored only for a subject's first record.
	once       []string
	predictors map[string]predictor

	// status reports whether a destination carries only status messages about
	// the feed itself.
	status func(topic []string) bool
	// topic returns the parts of a destination that the message doesn't repeat.
	topic func(topic []string) []string
}

// predictor says how a numeric value is predicted from what is already known
// when it is reached. Values without one are predicted to stay the same.
type predictor struct {
	// ref is the path of an earlier value in the record that this one is
	// usually equal to.
	ref string
	// clock is the path of an earlier time in the record. The value is
	// predicted to keep changing at the same rate.
	clock string
}

// FeedByName returns the feed with the given name, ignoring case.
func FeedByName(name string) (*Feed, bool) {
	i := slices.IndexFunc(feeds, func(f *Feed) bool { return strings.EqualFold(f.Name, name) })
	if i < 0 {
		return nil, false
	}
	return feeds[i], true
}

// FeedNames returns the names of the feeds that can be encoded.
func FeedNames() []string {
	var names []string
	for _, f := range feeds {
		names = append(names, f.Name)
	}
	return names
}

const (
	fdpsFlight   = "MessageCollection/message:FlightMessageType/flight:NasFlightType/"
	fdpsPosition = fdpsFlight + "enRoute:NasEnRouteType/position:NasAircraftPositionType/"
	fdpsNameVal  = fdpsFlight + "supplementalData:NasSupplementalDataType/additionalFlightInformation/nameValue"
	fdpsLocation = fdpsPosition + "position:LocationPointType/location/pos"
	fdpsTarget   = fdpsPosition + "targetPosition/pos"

	staRecord = "TATrackAndFlightPlan/record/"

	tbfmAir = "env/tma/air/"

	tfmsFlight = "tfmDataService/fltdOutput/fltdMessage/"
	tfmsFXA    = "tfmDataService/fiOutput/fiMessage/tmiFlightDataList/flightData/tmiFlightInfoList/fxaFlightData/fxaFlight/"
)

var feeds = []*Feed{
	{
		// SFDPS: en route flight data and tracks from the ARTCCs.
		Name:    "FDPS",
		records: []string{"MessageCollection/message:FlightMessageType"},
		keys:    [][]string{{"gufi", "@centre"}},
		clock:   fdpsFlight + "@timestamp",
		drop: []string{
			fdpsNameVal + "[MSG_SEQ_NO]/@value",
			fdpsNameVal + "[SOURCE_TIME]/@value",
			fdpsNameVal + "[SOURCE_TIME_AND_SEQ]/@value",
		},
		predictors: map[string]predictor{
			fdpsLocation:                            {clock: fdpsPosition + "@positionTime"},
			fdpsTarget:                              {ref: fdpsLocation},
			fdpsPosition + "targetAltitude":         {ref: fdpsPosition + "altitude"},
			fdpsPosition + "@positionTime":          {ref: fdpsPosition + "@targetPositionTime"},
			fdpsFlight + "assignedAltitude/simple":  {ref: fdpsPosition + "altitude"},
			fdpsNameVal + "[ADSB_ALT_175A]/@value":  {ref: fdpsPosition + "targetAltitude"},
			fdpsNameVal + "[ADSB_POS_174A]/@value":  {ref: fdpsTarget},
			fdpsNameVal + "[ADSB_TIME_177A]/@value": {ref: fdpsPosition + "@positionTime"},
		},
		// Whether the center that sent the message is authoritative for the flight.
		topic: func(t []string) []string { return t[6:7] },
	},
	{
		// STDDS: STARS tracks and flight plans, and tower departure events.
		Name:    "STDDS",
		records: []string{"TATrackAndFlightPlan/record"},
		keys:    [][]string{{"src", "trackNum"}, {"src", "sfpn"}},
		clock:   staRecord + "track/mrtTime",
		drop: []string{
			staRecord + "recSeqNum",
			staRecord + "recSTARSTimestamp",
			staRecord + "recSTARSSrcID",
			staRecord + "recSTARSTimeSync",
			staRecord + "recSAFATimeSync",
			staRecord + "recSAFAReceiptTime",
			// These are the raw velocities in other units: a raw unit is
			// 900/4096 knots horizontally and 6000/4096 ft/min vertically.
			staRecord + "track/vx",
			staRecord + "track/vy",
			staRecord + "track/vVert",
		},
		// xPos and yPos are in 1/256 nm, in an ellipsoidal stereographic
		// projection with its own origin for each TRACON. A few points with
		// both forms are enough to recover the projection.
		once: []string{staRecord + "track/lat", staRecord + "track/lon"},
		predictors: map[string]predictor{
			staRecord + "track/xPos":                    {clock: staRecord + "track/mrtTime"},
			staRecord + "track/yPos":                    {clock: staRecord + "track/mrtTime"},
			staRecord + "flightPlan/assignedBeaconCode": {ref: staRecord + "track/reportedBeaconCode"},
		},
		status: func(t []string) bool { return t[0] == "ISMC" || (t[0] == "TAIS" && t[3] == "ST") },
		topic:  func(t []string) []string { return t },
	},
	{
		// TBFM: arrival metering.
		Name:    "TBFM",
		records: []string{"env/tma/air", "env/tma/adp", "env/tma/con", "env/tma/oth"},
		keys:    [][]string{{"@envSrce", "@tmaId"}},
		clock:   "env/@envTime",
		drop:    []string{"env/tma/@msgId", "env/tma/@msgTime"},
		predictors: map[string]predictor{
			tbfmAir + "flt/aid":     {ref: tbfmAir + "@aid"},
			tbfmAir + "flt/apt":     {ref: tbfmAir + "@apt"},
			tbfmAir + "flt/dap":     {ref: tbfmAir + "@dap"},
			tbfmAir + "eta/eta_dfx": {ref: tbfmAir + "eta/eta_mfx"},
			tbfmAir + "eta/eta_sfx": {ref: tbfmAir + "eta/eta_dfx"},
			tbfmAir + "sta/sta_sfx": {ref: tbfmAir + "sta/sta_dfx"},
			tbfmAir + "mrp/dfx":     {ref: tbfmAir + "mrp/mfx"},
			tbfmAir + "mrp/sfx":     {ref: tbfmAir + "mrp/dfx"},
		},
		// Whether the message is periodic or an update, and whether the
		// scheduled time changed.
		topic: func(t []string) []string { return t[7:9] },
	},
	{
		// TFDM: surface management at towers.
		Name: "TFDM",
		keys: [][]string{{"tfdmId", "@locationIndicator"}},
		predictors: map[string]predictor{
			"NasMessage/flight:TfdmFlightType/flightPlan/tfdmIdOfFlightPlanUsedForSurfaceManagement": {
				ref: "NasMessage/flight:TfdmFlightType/flightIdentification:NasFlightIdentificationType/tfdmId"},
		},
		// The product, the message type, and whether it is periodic.
		topic: func(t []string) []string { return []string{t[0], t[4], t[5]} },
	},
	{
		// TFMS: traffic flow management, with flight data and flow programs.
		Name:    "TFMS",
		records: []string{"tfmDataService/fltdOutput/fltdMessage", "tfmDataService/fiOutput/fiMessage"},
		keys:    [][]string{{"@flightRef"}, {"flightReference"}, {"@msgType", "@sourceFacility"}},
		clock:   tfmsFlight + "@sourceTimeStamp",
		predictors: map[string]predictor{
			tfmsFlight + "trackInformation/timeAtPosition": {ref: tfmsFlight + "@sourceTimeStamp"},
			tfmsFXA + "bentryTm":                           {ref: tfmsFXA + "entryTm"},
			tfmsFXA + "eentryTm":                           {ref: tfmsFXA + "entryTm"},
			tfmsFXA + "ientryTm":                           {ref: tfmsFXA + "entryTm"},
			tfmsFXA + "oentryTm":                           {ref: tfmsFXA + "entryTm"},
			tfmsFXA + "extendedExitTm":                     {ref: tfmsFXA + "exitTm"},
		},
		status: func(t []string) bool { return strings.HasPrefix(t[0], "TFMS_STATUS") },
	},
}
