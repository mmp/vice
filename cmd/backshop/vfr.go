// cmd/backshop/vfr.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"fmt"
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"

	"github.com/AllenDang/cimgui-go/imgui"
)

// vfrTracks is how much of the flights' tracks the map shows.
type vfrTracks int32

const (
	vfrTrails    vfrTracks = iota // what each airborne aircraft flew recently
	vfrRoutes                     // the whole flight of each airborne aircraft
	vfrAllRoutes                  // every flight of the recording
)

// vfrTab shows the VFR traffic that the scenario has at its peak: an hour of it
// is recorded all at once and then played back on the map, faster than it was
// flown.
type vfrTab struct {
	// rateScale is the vfr_rate_scale to fly the traffic with.
	rateScale float32

	run *client.VFRTrafficRun
	err string

	// recording has no flights until a run has finished; recorded is whether
	// one has, since a scenario may have no VFR traffic.
	recording sim.VFRTrafficRecording
	recorded  bool
	airports  []vfrAirportTraffic
	airborne  []float32 // how many aircraft are airborne each minute
	// hidden has the airports whose departures aren't drawn.
	hidden map[av.ICAOAirportCode]bool

	at       sim.Time
	playing  bool
	speed    float32 // how many times faster than it was flown
	advanced time.Time

	tracks       vfrTracks
	trailMinutes int32
}

// vfrAirportTraffic is what departed an airport during the recording. Flights
// that were already airborne at its start aren't counted.
type vfrAirportTraffic struct {
	airport    av.ICAOAirportCode
	rate       float32 // departures an hour the scenario asks for
	departures int
	pattern    int
}

// shortOfRate reports whether well under the departures that the scenario asks
// for took off. An airport's departures are evenly spaced, so a busy one that
// falls this far short had trouble finding routes or had a queue at its runway.
func (t vfrAirportTraffic) shortOfRate() bool {
	return float32(t.departures) < 0.75*t.rate-1
}

func (t *vfrTab) init() {
	t.speed = 60
	t.trailMinutes = 10
	t.hidden = make(map[av.ICAOAirportCode]bool)
}

// reset drops the recording of a scenario that has gone away and takes up the
// rate scale of the selected one.
func (t *vfrTab) reset(a *app) {
	t.clear()
	clear(t.hidden)
	t.rateScale = 0
	if spec := a.selectedSpec(); spec != nil {
		t.rateScale = spec.LaunchConfig.VFRDepartureRateScale
	}
}

func (t *vfrTab) clear() {
	t.run, t.err = nil, ""
	t.recording, t.recorded, t.playing = sim.VFRTrafficRecording{}, false, false
	t.airports, t.airborne = nil, nil
}

// inUse reports whether there is a recording or one is on its way.
func (t *vfrTab) inUse() bool { return t.recorded || t.run != nil }

// record starts recording the selected scenario's traffic.
func (t *vfrTab) record(a *app) {
	req, ok := a.newSimRequest()
	if !ok {
		return
	}
	t.clear()
	req.ScenarioSpec.LaunchConfig.VFRDepartureRateScale = t.rateScale
	for icao, rate := range util.SortedMap(req.ScenarioSpec.LaunchConfig.VFRAirportRates) {
		if rate > 0 {
			t.airports = append(t.airports, vfrAirportTraffic{airport: icao, rate: rate * t.rateScale})
		}
	}
	t.run = a.mgr.LocalServer.RecordPeakVFRTraffic(req)
}

// poll takes in a finished recording and starts playing it. It runs every frame
// rather than with the tab, so that one left behind still lands.
func (t *vfrTab) poll() {
	if t.run == nil || !t.run.Done() {
		return
	}
	recording, err := t.run.Result()
	t.run = nil
	if err != nil {
		t.err = err.Error()
		return
	}

	t.recording, t.recorded = recording, true
	t.at = recording.Start
	t.playing, t.advanced = true, time.Now()

	for i := range t.airports {
		ap := &t.airports[i]
		for _, f := range recording.Flights {
			if f.DepartureAirport != ap.airport || !f.Start.After(recording.Start) {
				continue
			}
			if f.Pattern {
				ap.pattern++
			} else {
				ap.departures++
			}
		}
	}
	for at := recording.Start; !at.After(recording.End); at = at.Add(time.Minute) {
		t.airborne = append(t.airborne, float32(t.airborneAt(at)))
	}
}

func (t *vfrTab) airborneAt(at sim.Time) int {
	n := 0
	for _, f := range t.recording.Flights {
		if _, ok := f.At(at); ok {
			n++
		}
	}
	return n
}

// advance moves playback along, going back to the start after the end.
func (t *vfrTab) advance() {
	if !t.playing {
		return
	}
	now := time.Now()
	t.at = t.at.Add(time.Duration(float32(now.Sub(t.advanced)) * t.speed))
	t.advanced = now
	if t.at.After(t.recording.End) {
		t.at = t.recording.Start
	}
}

func (in *inspector) drawVFRTab(a *app) {
	if !imgui.BeginTabItem("VFR") {
		return
	}
	defer imgui.EndTabItem()

	if a.cc == nil {
		imgui.Text("No sim running.")
		return
	}

	t := &in.vfr
	imgui.TextWrapped("An hour of the scenario's VFR traffic at its peak, played back on the map: " +
		"late on a Saturday morning with clear skies, when the traffic is at the full rates in the scenario. " +
		"Other times and weather have less. The wind is that of the most recent Saturday. If a recording is " +
		"shown, reloading the resources records it again.")

	imgui.BeginDisabledV(t.run != nil)
	if imgui.Button("Record traffic") {
		t.record(a)
	}
	imgui.EndDisabled()
	imgui.SameLine()
	imgui.SetNextItemWidth(140)
	imgui.SliderFloatV("vfr_rate_scale", &t.rateScale, 0, 3, "%.2f", imgui.SliderFlagsAlwaysClamp)
	tooltip("The scale to record with. It starts at the scenario's own;\n" +
		"to keep another one, set \"vfr_rate_scale\" in the scenario.")

	if t.run != nil {
		imgui.Text("Flying an hour of traffic...")
		return
	}
	if t.err != "" {
		imgui.TextColored(warningColor, t.err)
		return
	}
	if !t.recorded {
		return
	}
	if len(t.recording.Flights) == 0 {
		imgui.Text("The scenario had no VFR traffic.")
		return
	}

	imgui.SameLine()
	if imgui.Button("Clear") {
		t.clear()
		return
	}

	imgui.Separator()
	t.drawPlaybackUI()
	imgui.Separator()
	t.drawAirports()
}

func (t *vfrTab) drawPlaybackUI() {
	if imgui.Button(util.Select(t.playing, "Pause", "Play")) {
		t.playing, t.advanced = !t.playing, time.Now()
	}
	imgui.SameLine()
	imgui.SetNextItemWidth(140)
	imgui.SliderFloatV("Speed", &t.speed, 1, 600, "%.0fx", imgui.SliderFlagsLogarithmic)
	imgui.SameLine()
	imgui.Text(fmt.Sprintf("%d aircraft airborne", t.airborneAt(t.at)))

	// The plot and the scrubber under it share their horizontal extent.
	most := slices.Max(t.airborne)
	imgui.PlotLinesFloatPtrV("##airborne", &t.airborne[0], int32(len(t.airborne)), 0,
		fmt.Sprintf("Airborne, at most %.0f", most), 0, 1.1*most, imgui.Vec2{X: -1, Y: 60}, 4)
	elapsed := float32(t.at.Sub(t.recording.Start).Seconds())
	length := float32(t.recording.End.Sub(t.recording.Start).Seconds())
	imgui.SetNextItemWidth(-1)
	if imgui.SliderFloatV("##at", &elapsed, 0, length, clockText(t.at.Sub(t.recording.Start)), 0) {
		t.at = t.recording.Start.Add(time.Duration(elapsed * float32(time.Second)))
		t.playing = false
	}

	imgui.Text("Tracks:")
	for _, m := range []struct {
		label  string
		tracks vfrTracks
		help   string
	}{
		{"Trails", vfrTrails, "What each airborne aircraft flew most recently"},
		{"Whole flights", vfrRoutes, "The whole flight of each airborne aircraft"},
		{"All flights", vfrAllRoutes, "Every flight of the hour"},
	} {
		imgui.SameLine()
		imgui.RadioButtonIntPtr(m.label, (*int32)(&t.tracks), int32(m.tracks))
		tooltip(m.help)
	}
	if t.tracks == vfrTrails {
		imgui.SameLine()
		imgui.SetNextItemWidth(140)
		imgui.SliderIntV("Length", &t.trailMinutes, 1, 60, "%d min", 0)
	}

	imgui.Text("Altitude:")
	for _, b := range vfrAltitudeBands {
		imgui.SameLine()
		imgui.TextColored(imgui.Vec4{X: b.color.R, Y: b.color.G, Z: b.color.B, W: 1}, b.label)
	}
}

func (t *vfrTab) drawAirports() {
	departures, pattern, rate := 0, 0, float32(0)
	for _, ap := range t.airports {
		departures += ap.departures
		pattern += ap.pattern
		rate += ap.rate
	}
	imgui.Text(fmt.Sprintf("%d departures, %.0f in the scenario; %d pattern flights", departures, rate, pattern))

	if imgui.Button("All") {
		clear(t.hidden)
	}
	imgui.SameLine()
	if imgui.Button("None") {
		for _, ap := range t.airports {
			t.hidden[ap.airport] = true
		}
	}

	if !imgui.BeginTableV("vfrairports", 6, tableFlags, imgui.Vec2{}, 0) {
		return
	}
	defer imgui.EndTable()
	setupDrawColumn()
	imgui.TableSetupColumn("Airport")
	imgui.TableSetupColumn("Runway")
	imgui.TableSetupColumn("Scenario rate")
	imgui.TableSetupColumn("Departures")
	imgui.TableSetupColumn("Pattern flights")
	imgui.TableHeadersRow()

	for _, ap := range t.airports {
		imgui.PushIDStr(string(ap.airport))
		imgui.TableNextRow()
		imgui.TableNextColumn()
		draw := !t.hidden[ap.airport]
		if imgui.Checkbox("##draw", &draw) {
			t.hidden[ap.airport] = !draw
		}
		imgui.TableNextColumn()
		imgui.Text(string(ap.airport))
		imgui.TableNextColumn()
		imgui.Text(string(t.recording.Runways[ap.airport]))
		imgui.TableNextColumn()
		imgui.Text(fmt.Sprintf("%.1f", ap.rate))
		imgui.TableNextColumn()
		if ap.shortOfRate() {
			imgui.TextColored(warningColor, fmt.Sprint(ap.departures))
			tooltip("Well under the scenario's rate. Either few of the routes tried from this runway\n" +
				"stay clear of airspace and terrain, or the runway can't take this many departures.")
		} else {
			imgui.Text(fmt.Sprint(ap.departures))
		}
		imgui.TableNextColumn()
		imgui.Text(fmt.Sprint(ap.pattern))
		imgui.PopID()
	}
}

// vfrAltitudeBand is a range of altitudes whose aircraft are drawn alike.
type vfrAltitudeBand struct {
	below float32 // feet MSL
	label string
	color renderer.RGB
}

var vfrAltitudeBands = []vfrAltitudeBand{
	{2000, "below 2,000'", renderer.RGB{R: 1, G: .5, B: .25}},
	{4000, "2,000'", renderer.RGB{R: .95, G: .85, B: .3}},
	{6000, "4,000'", renderer.RGB{R: .4, G: .85, B: .4}},
	{10000, "6,000'", renderer.RGB{R: .3, G: .8, B: .95}},
	{60000, "10,000' and up", renderer.RGB{R: .8, G: .6, B: 1}},
}

func vfrAltitudeColor(altitude float32) renderer.RGB {
	for _, b := range vfrAltitudeBands {
		if altitude < b.below {
			return b.color
		}
	}
	return vfrAltitudeBands[len(vfrAltitudeBands)-1].color
}

// draw draws the traffic at the moment that playback is at: each aircraft with
// its altitude in hundreds of feet, over the tracks.
func (t *vfrTab) draw(a *app, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	if !t.recorded {
		return
	}

	// The tracks are drawn in lat-long, which leaves it to the GPU to transform
	// their many points; the aircraft and the text are in window coordinates.
	tracks := renderer.GetColoredLinesDrawBuilder()
	defer renderer.ReturnColoredLinesDrawBuilder(tracks)
	aircraft := renderer.GetColoredTrianglesDrawBuilder()
	defer renderer.ReturnColoredTrianglesDrawBuilder(aircraft)
	td := renderer.GetTextDrawBuilder()
	defer renderer.ReturnTextDrawBuilder(td)

	for i := range t.recording.Flights {
		f := &t.recording.Flights[i]
		if t.hidden[f.DepartureAirport] {
			continue
		}

		now, airborne := f.At(t.at)
		switch {
		case t.tracks == vfrAllRoutes || (t.tracks == vfrRoutes && airborne):
			for j := 1; j < len(f.Samples); j++ {
				s0, s1 := f.Samples[j-1], f.Samples[j]
				tracks.AddLine(s0.Location, s1.Location, vfrAltitudeColor(s1.Altitude).Scale(.5))
			}
		case t.tracks == vfrTrails && airborne:
			t.addTrail(tracks, f, now)
		}

		if airborne {
			color := vfrAltitudeColor(now.Altitude)
			pw := transforms.WindowFromLatLongP(now.Location)
			aircraft.AddCircle(pw, 3, 8, color)
			td.AddText(fmt.Sprintf("%03d", int(now.Altitude+50)/100), [2]float32{pw[0] + 6, pw[1] + 6},
				renderer.TextStyle{Font: a.scope.textFont, Color: color})
		}
	}

	transforms.LoadLatLongViewingMatrices(cb)
	cb.LineWidth(1, a.plat.DPIScale())
	tracks.GenerateCommands(cb)

	transforms.LoadWindowViewingMatrices(cb)
	aircraft.GenerateCommands(cb)
	td.GenerateCommands(cb)
}

// addTrail adds what the aircraft flew over the length of the trails, up to
// where it is now. It is dimmer the longer ago it was.
func (t *vfrTab) addTrail(ld *renderer.ColoredLinesDrawBuilder, f *sim.VFRFlightRecording, now sim.FlightSample) {
	length := time.Duration(t.trailMinutes) * time.Minute
	s0, age := now, t.at.Sub(f.Start.Add(time.Duration(f.Index(t.at))*f.Interval))
	for i := f.Index(t.at); i >= 0 && age <= length; i-- {
		s1 := f.Samples[i]
		dim := math.Lerp(float32(age)/float32(length), .8, .25)
		ld.AddLine(s0.Location, s1.Location, vfrAltitudeColor(s1.Altitude).Scale(dim))
		s0, age = s1, age+f.Interval
	}
}
