// stars/maps.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"slices"
	"time"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/videomaps"
)

func (sp *Scope) drawWX(ctx *scope.Context, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	ps := sp.currentPrefs()

	if !sp.wxNextHistoryStepTime.IsZero() && ctx.InterpolatedSimTime.After(sp.wxNextHistoryStepTime) {
		sp.wxHistoryDraw--
		if sp.wxHistoryDraw > 0 {
			sp.wxNextHistoryStepTime = ctx.InterpolatedSimTime.Add(5 * time.Second)
		} else {
			sp.wxNextHistoryStepTime = sim.Time{}
			if sp.previewAreaOutput == "IN PROGRESS" {
				sp.previewAreaOutput = ""
			}
		}
	}

	weatherBrightness := float32(ps.Brightness.Weather) / float32(100)
	wxStipple := ps.Brightness.WxContrast.ScaleRGB(sp.Colors.WXStipple)
	sp.weatherRadar.Draw(ctx, sp.wxHistoryDraw, weatherBrightness, sp.Colors.WX, wxStipple,
		sp.Colors.WXLevelStipple, ps.DisplayWeatherLevel, transforms, cb)
}

func (sp *Scope) drawTRACONBoundary(ctx *scope.Context, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	if !sp.showTRACONBoundary {
		return
	}

	facility, ok := db.DB.LookupFacility(ctx.Client.State.Facility)
	if !ok {
		return
	}

	// Draw the TRACON boundary as a red circle
	ld := renderer.GetLinesDrawBuilder()
	defer renderer.ReturnLinesDrawBuilder(ld)

	ld.AddLatLongCircle(facility.Center(), ctx.NmPerLongitude, facility.Radius, 360)

	transforms.LoadLatLongViewingMatrices(cb)
	cb.LineWidth(1, ctx.DPIScale)
	cb.SetRGB(renderer.RGB{R: 1, G: 0, B: 0})
	ld.GenerateCommands(cb)
}

func (sp *Scope) drawVideoMaps(ctx *scope.Context, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	ps := sp.currentPrefs()

	transforms.LoadLatLongViewingMatrices(cb)

	cb.LineWidth(1, ctx.DPIScale)
	var draw []scope.Map
	for _, vm := range sp.allVideoMaps {
		if _, ok := ps.VideoMapVisible[vm.Id]; ok {
			draw = append(draw, vm)
		}
	}
	slices.SortFunc(draw, func(a, b scope.Map) int { return a.Id - b.Id })

	for _, vm := range draw {
		if vm.Group == 0 {
			cidx := math.Clamp(vm.Color-1, 0, len(sp.Colors.MapA)-1) // switch to 0-based indexing
			color := ps.Brightness.VideoGroupA.ScaleRGB(sp.Colors.MapA[cidx])
			cb.SetRGB(color)
		} else {
			cidx := math.Clamp(vm.Color-1, 0, len(sp.Colors.MapB)-1) // switch to 0-based indexing
			color := ps.Brightness.VideoGroupB.ScaleRGB(sp.Colors.MapB[cidx])
			cb.SetRGB(color)
		}
		cb.Call(vm.CommandBuffer)
	}
}

func (sp *Scope) makeMaps(client *client.ControlClient, lg *log.Logger) {
	sp.allVideoMaps = nil
	usedIds := make(map[int]any)

	// addMap inserts a scope.Map into allVideoMaps, probing forward
	// through STARS Id space [1, 1000) for a free slot starting at the
	// map's Id. Maps with Id == 0 are appended without claiming
	// a slot (they have no DCB Id and are unreachable via the [NUM]
	// command; they still show up in the MAPS list if they carry a label).
	addMap := func(vm scope.Map) {
		if vm.Id == 0 {
			sp.allVideoMaps = append(sp.allVideoMaps, vm)
			return
		}
		for i := range 999 {
			// See if id is available
			id := (vm.Id + i) % 1000
			if id == 0 {
				continue // 0 isn't a valid DCB Id
			}
			if _, ok := usedIds[id]; !ok {
				vm.Id = id
				sp.allVideoMaps = append(sp.allVideoMaps, vm)
				usedIds[id] = nil
				return
			}
		}
		// Unable to find a free slot!
	}

	ss := client.State
	vmf, err := client.LoadVideoMapLibrary(ss.ControllerVideoMapFile)
	if err != nil {
		lg.Errorf("%v", err)
		vmf = &videomaps.Library{}
	}

	// First grab the video maps needed for the DCB
	var dcbMaps []videomaps.STARSMap
	addedNames := make(map[string]bool)
	for _, name := range client.State.ControllerVideoMaps {
		if m, ok := vmf.Maps[name]; ok && !addedNames[name] {
			dcbMaps = append(dcbMaps, m)
			addedNames[name] = true
		}
	}
	for _, vm := range scope.BuildMaps(dcbMaps) {
		addMap(vm)
	}

	// Then add every other library map. Maps colliding with a DCB-held
	// Id get probe-reassigned so they stay reachable via [NUM] and
	// visible in the MAPS list. Iterate by sorted name so the warning
	// (and the choice of which map keeps a collided Id) is deterministic
	// across runs.
	var additionalMaps []videomaps.STARSMap
	for name, vm := range util.SortedMap(vmf.Maps) {
		if !addedNames[name] {
			additionalMaps = append(additionalMaps, vm)
		}
	}
	for _, vm := range scope.BuildMaps(additionalMaps) {
		addMap(vm)
	}

	for _, vm := range scope.SystemMaps(scope.SystemMapSpec{
		Facility:          ss.Facility,
		Center:            ss.Center,
		NmPerLongitude:    ss.NmPerLongitude,
		MagneticVariation: ss.MagneticVariation,
		Adaptation:        &ss.FacilityAdaptation,
		Airports:          ss.Airports,
		ArrivalAirports:   ss.ArrivalAirports,
	}) {
		addMap(vm)
	}

	// Start with the video maps associated with the Sim.
	sp.dcbVideoMaps = nil
	for _, name := range client.State.ControllerVideoMaps {
		if idx := slices.IndexFunc(sp.allVideoMaps, func(v scope.Map) bool { return v.Name == name }); idx != -1 && name != "" {
			sp.dcbVideoMaps = append(sp.dcbVideoMaps, &sp.allVideoMaps[idx])
		} else {
			sp.dcbVideoMaps = append(sp.dcbVideoMaps, nil)
		}
	}
}
