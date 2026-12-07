// cmd/sttreview/triage_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mmp/vice/math"
	viceserver "github.com/mmp/vice/server"
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
)

var start = time.Date(2026, 11, 24, 15, 4, 5, 0, time.UTC)

// testReport returns a report of a transmission to AAL123 or UAL456 that
// vice decoded as decoded, at the given seconds after start.
func testReport(id, session string, seconds int, transcript, decoded string) *report {
	callsign, command, _ := bytes.Cut([]byte(decoded), []byte(" "))
	return &report{
		ID: id,
		STTReport: viceserver.STTReport{TestFile: stt.TestFile{
			Time:       start.Add(time.Duration(seconds) * time.Second).Format(time.RFC3339Nano),
			Msg:        "STT command",
			SessionID:  session,
			Transcript: transcript,
			Callsign:   string(callsign),
			Command:    string(command),
			STTAircraft: map[string]stt.Aircraft{
				"American 123": {Callsign: "AAL123", Altitude: 11000, State: "arrival"},
				"United 456":   {Callsign: "UAL456", Altitude: 9000, State: "arrival"},
			},
		}},
	}
}

// decodedReport returns a report of a transmission that vice decoded as
// the current decoder does.
func decodedReport(t *testing.T, id string, seconds int, transcript string) *report {
	r := testReport(id, "s", seconds, transcript, "")
	out, err := stt.NewTranscriber(nil).DecodeTranscript(r.BuildAircraftMap(), transcript, "")
	if err != nil {
		t.Fatal(err)
	}
	r.Callsign, r.Command, _ = strings.Cut(out, " ")
	return r
}

func TestTriage(t *testing.T) {
	reports := []*report{
		// Understood, and the models agree.
		decodedReport(t, "d/1", 0, "united four fifty six descend and maintain five thousand"),
		// Cut off, and said again 10 seconds later.
		decodedReport(t, "d/2", 100, "american one twenty three descend and"),
		decodedReport(t, "d/3", 110, "american one twenty three descend and maintain five thousand"),
		// The shipped model's transcript and vice's, from an older model,
		// decode differently.
		olderModelReport(t, "d/4", 200, "american one twenty three heading"),
		// Reviewed already.
		decodedReport(t, "d/5", 300, "american one twenty three heading"),
		// Understood, but no label has a squawk code.
		decodedReport(t, "d/6", 400, "american one twenty three squawk one two three four"),
		// A new instruction to the same aircraft, after the readback.
		decodedReport(t, "d/7", 420, "american one twenty three descend and maintain five thousand"),
		// The next instruction to the same aircraft soon after is not a
		// repeat.
		decodedReport(t, "d/8", 500, "american one twenty three turn left heading two seven zero"),
		decodedReport(t, "d/9", 508, "american one twenty three descend and maintain four thousand"),
		// The other transcripts agree on a command that the shipped
		// model's misses.
		olderModelReport(t, "d/10", 600, "united four fifty six descend and maintain five thousand"),
	}
	cache, err := loadTranscriptCache(filepath.Join(t.TempDir(), "transcripts.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	add := func(report, model, text string) {
		if err := cache.add(transcript{Report: report, Model: model, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	models := []string{modelName(shippedModel), "b", "c"}
	for _, m := range models {
		add("d/1", m, "united four fifty six descend and maintain five thousand")
	}
	add("d/4", models[0], "american one twenty three fly heading two seven zero")
	add("d/10", models[0], "united four fifty six descend and maintain nine thousand")
	add("d/10", models[1], "united four fifty six descend and maintain five thousand")
	add("d/10", models[2], "united four fifty six descend and maintain five thousand")

	reviewed := map[string]bool{"d/5": true}
	decoded := decodeAll(reports, reviewed, cache, models, nil)
	// Every rule is common but the squawk's.
	labelRules := make(map[string]int)
	for _, it := range decoded {
		for _, rule := range it.shipped.Rules {
			labelRules[rule] = rareLabels
		}
	}
	squawk := slices.IndexFunc(decoded, func(it *item) bool { return it.report.ID == "d/6" })
	for _, rule := range decoded[squawk].shipped.Rules {
		if strings.Contains(rule, "squawk") {
			delete(labelRules, rule)
		}
	}
	items := rank(decoded, reviewed, map[string]int{"D#": rareLabels, "H#": rareLabels, "L#": rareLabels}, labelRules)

	byID := make(map[string]*item)
	for i, it := range items {
		t.Logf("%s: %q -> %q, score %d, %q", it.report.ID, it.report.Transcript, it.current, it.score, it.signals)
		byID[it.report.ID] = it
		if i > 0 && !it.sample && items[i-1].score < it.score {
			t.Errorf("%s with score %d comes after a score of %d", it.report.ID, it.score, items[i-1].score)
		}
	}
	// d/6, d/2, d/10, and d/4 are flagged, in the order of their strongest
	// signals. The others have no signal, so they come after as random
	// samples, one of them in the fifth place. d/5 is reviewed.
	flagged := []string{"d/6", "d/2", "d/10", "d/4"}
	for i, id := range flagged {
		if items[i].report.ID != id {
			t.Errorf("item %d is %s, want %s", i, items[i].report.ID, id)
		}
	}
	if n := len(util.FilterSlice(items, func(it *item) bool { return !it.sample })); len(items) != 9 || n != len(flagged) {
		t.Fatalf("listed %d transmissions, %d flagged; want 9, with %q flagged", len(items), n, flagged)
	}
	if it := byID["d/6"]; it.score != scoreRareRule+scoreRareShape || len(it.signals) != 2 ||
		!strings.HasPrefix(it.signals[0], "rare phrase: 0 labels use") || it.signals[1] != "rare command: 0 labels have SQ#" {
		t.Errorf("d/6: score %d, signals %q", it.score, it.signals)
	}
	if it := byID["d/2"]; it.repeat == nil || it.repeat.report.ID != "d/3" || it.repeat.shipped.Decoded != "AAL123 D50" {
		t.Errorf("d/2: repeat %v", it.repeatView())
	}
	// The signals and the answer judge the shipped model's transcript.
	if it := byID["d/4"]; it.score != scoreModelsDiffer || it.shipped.Decoded != "AAL123 H270" {
		t.Errorf("d/4: score %d, signals %q, shipped decode %q", it.score, it.signals, it.shipped.Decoded)
	}
	if it := byID["d/10"]; it.score != scoreModelsAgree || it.consensus != "UAL456 D50" || it.shipped.Decoded != "UAL456 D90" {
		t.Errorf("d/10: score %d, signals %q, consensus %q, shipped decode %q", it.score, it.signals, it.consensus,
			it.shipped.Decoded)
	}
	// No model transcribed d/2, so the shipped decode is vice's.
	if it := byID["d/2"]; it.shipped.Decoded != it.current {
		t.Errorf("d/2: shipped decode %q, want the current decode %q", it.shipped.Decoded, it.current)
	}
}

// olderModelReport returns a report of a transmission that vice
// transcribed with an older model and decoded as the current decoder does.
func olderModelReport(t *testing.T, id string, seconds int, transcript string) *report {
	r := decodedReport(t, id, seconds, transcript)
	r.Model = "ggml-medium.en-jlvatc-q5_0.bin"
	return r
}

func TestRestates(t *testing.T) {
	for _, tt := range []struct {
		first, second string
		want          bool
	}{
		{"AAL123 AGAIN", "AAL123 D50", true},
		{"AAL123 SAYAGAIN/ALTITUDE", "AAL123 D50", true},
		{"AAL123 D10", "AAL123 D50", true},
		{"AAL123 R020", "AAL123 R320", true},
		{"AAL123 H170 D50", "AAL123 H160", true},
		// The next instruction, of another category.
		{"AAL123 L270", "AAL123 D40", false},
		{"AAL123 FC", "AAL123 AGAIN", false},
		// The same altitude and approach again, after a direct.
		{"AAL123 A40 CI8R", "AAL123 DGRAYY A40 CI8R", false},
	} {
		if got := restates(tt.first, tt.second); got != tt.want {
			t.Errorf("restates(%q, %q) = %v, want %v", tt.first, tt.second, got, tt.want)
		}
	}
}

// A model is not run on a transmission that vice transcribed with it: vice's
// transcript stands in for the model's.
func TestViceTranscriptStandsInForItsModel(t *testing.T) {
	cache, err := loadTranscriptCache(filepath.Join(t.TempDir(), "transcripts.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	r := decodedReport(t, "d/1", 0, "american one twenty three descend and maintain five thousand")
	r.Model = "ggml-rasr-parakeet-v1.bin"

	if needsTranscript(cache, r, "models/ggml-rasr-parakeet-v1.bin") || !needsTranscript(cache, r, "models/ggml-parakeet-tdt-0.6b-v3.bin") {
		t.Error("needsTranscript should skip only the model that vice used")
	}
	it := decodeItem(newDecoder(nil), r, true, cache, []string{"ggml-rasr-parakeet-v1", "ggml-parakeet-tdt-0.6b-v3"})
	if len(it.models) != 1 || it.models[0].Model != "ggml-rasr-parakeet-v1" || it.models[0].Transcript != r.Transcript ||
		it.models[0].Decoded != it.current {
		t.Errorf("model decodes %+v", it.models)
	}

	p := filepath.Join(t.TempDir(), "ggml-parakeet-tdt-0.6b-v2.bin")
	if err := cache.add(transcript{Report: "d/1", Model: "ggml-parakeet-tdt-0.6b-v2", Text: "american"}); err != nil {
		t.Fatal(err)
	}
	if !needsTranscript(cache, r, p) {
		t.Error("a transcript without its second text is not complete")
	}
}

// A transmission that vice transcribed with a model outside the list, such
// as whisper medium, still gets the transcripts of the first two models
// before the rule that stops early can skip one: one agreeing model of three
// does not settle it, and two do.
func TestFirstModelsAlwaysCompared(t *testing.T) {
	cache, err := loadTranscriptCache(filepath.Join(t.TempDir(), "transcripts.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	r := decodedReport(t, "d/1", 0, "american one twenty three descend and maintain five thousand")
	r.Model = "ggml-medium.en-jlvatc-q5_0.bin"
	models := []string{"ggml-parakeet-tdt-0.6b-v2", "ggml-rasr-parakeet-v1", "ggml-parakeet-tdt-0.6b-v3"}
	decoder := newDecoder(nil)

	retry := ""
	if err := cache.add(transcript{Report: "d/1", Model: "ggml-parakeet-tdt-0.6b-v2", Text: r.Transcript, Retry: &retry}); err != nil {
		t.Fatal(err)
	}
	if !needsTranscript(cache, r, "models/ggml-rasr-parakeet-v1.bin") ||
		decodeItem(decoder, r, true, cache, models).settled(models[:1], len(models)) {
		t.Fatal("rasr is skipped after only v2 agrees")
	}

	if err := cache.add(transcript{Report: "d/1", Model: "ggml-rasr-parakeet-v1", Text: r.Transcript}); err != nil {
		t.Fatal(err)
	}
	if !decodeItem(decoder, r, true, cache, models).settled(models[:2], len(models)) {
		t.Error("v3 is still needed after v2 and rasr agree with the current decode")
	}

	// Transcripts from a later model do not settle an earlier one: with
	// rasr and v3 cached, v2 still runs.
	other := decodedReport(t, "d/2", 0, r.Transcript)
	for _, m := range []string{"ggml-rasr-parakeet-v1", "ggml-parakeet-tdt-0.6b-v3"} {
		if err := cache.add(transcript{Report: "d/2", Model: m, Text: r.Transcript}); err != nil {
			t.Fatal(err)
		}
	}
	if decodeItem(decoder, other, true, cache, models).settled(models[:0], len(models)) {
		t.Error("v2 is skipped because later models agree")
	}
}

// The transmissions from the most recent build come first, whatever their
// scores, and those from an unknown build come last.
func TestRankByBuild(t *testing.T) {
	unknown := decodedReport(t, "unknown", 0, "american one twenty three squawk one two three four")
	older := decodedReport(t, "older", 100, "united four fifty six descend and maintain five thousand")
	older.built = start.Add(-48 * time.Hour)
	newer := decodedReport(t, "newer", 200, "american one twenty three turn left heading two seven zero")
	newer.built = start.Add(-24 * time.Hour)

	decoded := decodeAll([]*report{unknown, older, newer}, nil, nil, nil, nil)
	var got []string
	for _, it := range rank(decoded, nil, nil, nil) {
		got = append(got, it.report.ID)
	}
	if want := []string{"newer", "older", "unknown"}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

// Every sampleEvery-th transmission in the list is a random one, until the
// flagged ones run out.
func TestInterleave(t *testing.T) {
	var flagged, others []*item
	for range 10 {
		flagged = append(flagged, &item{})
		others = append(others, &item{sample: true})
	}
	list := interleave(flagged, others)
	var got []bool
	for _, it := range list {
		got = append(got, it.sample)
	}
	f, s := false, true
	want := []bool{f, f, f, f, s, f, f, f, f, s, f, f, s, s, s, s, s, s, s, s}
	if !slices.Equal(got, want) {
		t.Errorf("samples at %v, want %v", got, want)
	}
}

// Speakers, as their reporter IDs or computers name them, take turns: each
// one's best transmission comes before any speaker's second.
func TestTakeTurns(t *testing.T) {
	var items []*item
	add := func(id, processor string, score int) {
		r := &report{ID: id}
		r.Processor = processor
		items = append(items, &item{report: r, score: score})
	}
	add("a1", "GPU A", 9)
	add("a2", "GPU A", 8)
	add("a3", "GPU A", 7)
	add("b1", "GPU B", 5)
	add("b2", "GPU B", 1)
	add("c1", "GPU C", 6)
	// A reporter ID names the speaker, even on another speaker's computer.
	add("d1", "GPU A", 4)
	items[len(items)-1].report.ReporterID = "d"

	list := takeTurns(items, func(a, b *item) int { return b.score - a.score })
	var got []string
	for _, it := range list {
		got = append(got, it.report.ID)
	}
	if want := []string{"a1", "c1", "b1", "d1", "a2", "b2", "a3"}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

// The signals say what the fix prior did, and they do not change the order
// of the list.
func TestFixPriorSignals(t *testing.T) {
	at := math.Point2LL{-80, 35}
	north := func(nm float32) math.Point2LL { return math.Point2LL{at[0], at[1] + nm/60} }
	// A departure on the heading leg of its SID, with FITON first on its
	// route, and the same aircraft with FITON last and far away.
	near := stt.Aircraft{Callsign: "AAL123", State: "departure", Altitude: 3000, HeadingLeg: true, Position: at,
		Fixes: map[string]string{"Fiton": "FITON", "Mrpit": "MRPIT", "Hookz": "HOOKZ", "Carwn": "CARWN"},
		RouteWaypoints: []stt.Waypoint{{Fix: "FITON", Location: north(12)}, {Fix: "MRPIT", Location: north(40)},
			{Fix: "HOOKZ", Location: north(90)}, {Fix: "CARWN", Location: north(200)}}}
	far := near
	far.HeadingLeg = false
	far.RouteWaypoints = []stt.Waypoint{{Fix: "CARWN", Location: north(12)}, {Fix: "MRPIT", Location: north(40)},
		{Fix: "HOOKZ", Location: north(90)}, {Fix: "FITON", Location: north(200)}}

	makeReport := func(id string, seconds int, transcript string, ac stt.Aircraft) *report {
		r := testReport(id, id, seconds, transcript, "")
		r.STTAircraft = map[string]stt.Aircraft{"American 123": ac}
		out, err := stt.NewTranscriber(nil).DecodeTranscript(r.BuildAircraftMap(), transcript, "")
		if err != nil {
			t.Fatal(err)
		}
		r.Callsign, r.Command, _ = strings.Cut(out, " ")
		return r
	}
	unlocated := near
	unlocated.Position, unlocated.HeadingLeg, unlocated.RouteWaypoints = math.Point2LL{}, false, nil
	reports := []*report{
		makeReport("d/absent", 0, "american one twenty three climb and maintain five thousand", unlocated),
		makeReport("d/applies", 100, "american one twenty three climb and maintain five thousand", near),
		makeReport("d/declines", 200, "american one twenty three cleared direct flight", far),
		makeReport("d/decides", 300, "american one twenty three cleared direct flight", near),
	}
	decoded := decodeAll(reports, nil, nil, nil, nil)
	labelRules := make(map[string]int)
	for _, it := range decoded {
		for _, rule := range it.shipped.Rules {
			labelRules[rule] = rareLabels
		}
	}
	items := rank(decoded, nil, map[string]int{"C#": rareLabels, "D<fix>": rareLabels, "SAYAGAIN/FIX": rareLabels}, labelRules)

	byID := make(map[string]*item)
	for _, it := range items {
		t.Logf("%s: %q, without the fix context %q, score %d, %q", it.report.ID, it.shipped.Decoded, it.unlocated, it.score, it.signals)
		byID[it.report.ID] = it
		if it.sample != (it.score == 0) {
			t.Errorf("%s: sample %v with score %d", it.report.ID, it.sample, it.score)
		}
	}
	priorSignal := func(id string) string {
		i := slices.IndexFunc(byID[id].signals, func(s string) bool { return strings.HasPrefix(s, "fix prior: ") })
		if i < 0 {
			return ""
		}
		return byID[id].signals[i]
	}
	if it := byID["d/decides"]; it.shipped.Decoded != "AAL123 DFITON" || it.unlocated != "AAL123 SAYAGAIN/FIX" ||
		!strings.Contains(priorSignal("d/decides"), "AAL123 SAYAGAIN/FIX") {
		t.Errorf("the fix prior's decode is %q, and %q without the fix context; signals %q", it.shipped.Decoded, it.unlocated, it.signals)
	}
	if !strings.Contains(priorSignal("d/declines"), "no fix is likely enough") {
		t.Errorf("signals of a decode that still asks for the fix: %q", byID["d/declines"].signals)
	}
	for _, id := range []string{"d/applies", "d/absent"} {
		if s := priorSignal(id); s != "" {
			t.Errorf("%s has the signal %q", id, s)
		}
	}
}
