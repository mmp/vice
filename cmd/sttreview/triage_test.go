// cmd/sttreview/triage_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

func TestCommandShape(t *testing.T) {
	ac := stt.Aircraft{
		Callsign:            "AAL123",
		Fixes:               map[string]string{"mysh": "MYSHN", "camrn": "CAMRN", "rn": "RN"},
		CandidateApproaches: map[string]string{"ILS Runway 22L": "I22L"},
	}
	for cmd, want := range map[string]string{
		"CMYSHN/A62":   "C<fix>/A#",
		"CCAMRN/A30+":  "C<fix>/A#+",
		"S170/UCAMRN":  "S#/U<fix>",
		"ACAMRN/CI22L": "A<fix>/C<appr>",
		"EI22L":        "E<appr>",
		"EVA25L":       "EVA#",
		"DVS":          "DVS",
		"SQ1234":       "SQ#",
		"ATIS/Q":       "ATIS/<letter>",
	} {
		if got := commandShape(cmd, ac); got != want {
			t.Errorf("%s: got %s, want %s", cmd, got, want)
		}
	}
}

func TestSave(t *testing.T) {
	r := testReport("2026-11-24/150405.000-1", "s", 0, "american one twenty three descend and maintain five thousand",
		"AAL123 D50")
	it := decodeItem(newDecoder(nil), r, false, nil, nil)
	if it.current != "AAL123 D50" {
		t.Fatalf("decoded %q", it.current)
	}
	other := decodeItem(newDecoder(nil), testReport("2026-11-24/150410.000-2", "s", 5,
		"american one twenty three descend and maintain five thousand", "AAL123 D50"), false, nil, nil)

	it.sample = true
	dir := t.TempDir()
	labelsDir := filepath.Join(dir, "labels")
	dismissedPath := filepath.Join(dir, "dismissed.json")
	s := newServer([]*item{it, other}, labelsDir, filepath.Join(dir, "flagged"), dismissedPath, make(map[string]string),
		filepath.Join(dir, "ignored.json"), make(map[string]string))
	h := s.handler()
	post := func(url string, a answer) *httptest.ResponseRecorder {
		b, _ := json.Marshal(a)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, url, bytes.NewReader(b)))
		return w
	}

	if w := post("/api/save", answer{ID: r.ID, Answer: "DAL1 D50"}); w.Code != http.StatusBadRequest {
		t.Errorf("saved an answer for an aircraft not in the context: %d", w.Code)
	}
	w := post("/api/save", answer{ID: r.ID, Answer: "AAL123  D40", Note: "minor deviation: said five thousand"})
	var res saved
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if res.Passes || res.Path != reportFilePath(labelsDir, r.ID) {
		t.Errorf("an answer the decoder does not give went to %s, passes %v", res.Path, res.Passes)
	}
	labels, err := readReportFiles(labelsDir, func(l label) string { return l.Report })
	if err != nil {
		t.Fatal(err)
	}
	if l := labels[r.ID]; len(labels) != 1 || l.Callsign != "AAL123" || l.Command != "D40" || l.Note == "" ||
		!l.Sample {
		t.Errorf("saved %+v", labels)
	}

	if w := post("/api/dismiss", answer{ID: other.report.ID}); w.Code != http.StatusOK {
		t.Fatalf("dismiss: %d %s", w.Code, w.Body)
	}
	b, err := os.ReadFile(dismissedPath)
	if err != nil || !bytes.Contains(b, []byte(other.report.ID)) {
		t.Errorf("dismissed file %s, %v", b, err)
	}
	if len(s.items) != 0 {
		t.Errorf("%d transmissions left after saving one and dismissing the other", len(s.items))
	}

	// Undo takes back the dismissal, then the save, and puts both
	// transmissions back in order.
	for range 2 {
		if w := post("/api/undo", answer{}); w.Code != http.StatusOK {
			t.Fatalf("undo: %d %s", w.Code, w.Body)
		}
	}
	if len(s.items) != 2 || s.items[0] != it || s.items[1] != other {
		t.Errorf("after undo the list is %v", s.items)
	}
	if _, err := os.Stat(res.Path); !os.IsNotExist(err) {
		t.Errorf("undo left the label %s", res.Path)
	}
	if b, err := os.ReadFile(dismissedPath); err != nil || bytes.Contains(b, []byte(other.report.ID)) {
		t.Errorf("undo left the dismissal: %s, %v", b, err)
	}
	if w := post("/api/undo", answer{}); w.Code != http.StatusBadRequest {
		t.Errorf("undo with nothing to undo: %d", w.Code)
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

// A flag needs a note, takes the transmission out of the list, and can be
// undone.
func TestFlag(t *testing.T) {
	r := testReport("2026-11-22/021356.331-1913", "s", 0, "american one twenty three expect rnav runway one", "AAL123")
	it := decodeItem(newDecoder(nil), r, false, nil, nil)
	dir := t.TempDir()
	flaggedDir := filepath.Join(dir, "flagged")
	s := newServer([]*item{it}, filepath.Join(dir, "labels"), flaggedDir, filepath.Join(dir, "dismissed.json"),
		make(map[string]string), filepath.Join(dir, "ignored.json"), make(map[string]string))
	h := s.handler()
	post := func(url string, a answer) *httptest.ResponseRecorder {
		b, _ := json.Marshal(a)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, url, bytes.NewReader(b)))
		return w
	}

	if w := post("/api/flag", answer{ID: r.ID}); w.Code != http.StatusBadRequest {
		t.Errorf("flagged with no note: %d", w.Code)
	}
	if w := post("/api/flag", answer{ID: r.ID, Note: "RNAV runway 1 is not in the context"}); w.Code != http.StatusOK {
		t.Fatalf("flag: %d %s", w.Code, w.Body)
	}
	flags, err := readReportFiles(flaggedDir, func(f investigation) string { return f.Report })
	if err != nil || len(flags) != 1 || flags[r.ID].Note == "" || len(s.items) != 0 {
		t.Fatalf("flags %v, %v; %d left in the list", flags, err, len(s.items))
	}

	if w := post("/api/undo", answer{}); w.Code != http.StatusOK || len(s.items) != 1 {
		t.Fatalf("undo: %d, %d in the list", w.Code, len(s.items))
	}
	if flags, err := readReportFiles(flaggedDir, func(f investigation) string { return f.Report }); err != nil ||
		len(flags) != 0 {
		t.Errorf("undo left flags %v, %v", flags, err)
	}
}

// An ignore takes out all of the reporter's transmissions, by the reporter
// ID or else the session ID, and an undo puts them back where they were.
func TestIgnore(t *testing.T) {
	transcript := "american one twenty three descend and maintain five thousand"
	var items []*item
	add := func(id, session, reporter string) {
		r := testReport(id, session, len(items), transcript, "AAL123 D50")
		r.ReporterID = reporter
		items = append(items, &item{report: r})
	}
	add("d/1", "s1", "alice")
	add("d/2", "s2", "")
	add("d/3", "s3", "alice")
	add("d/4", "s2", "")
	add("d/5", "s4", "bob")
	dir := t.TempDir()
	ignoredPath := filepath.Join(dir, "ignored.json")
	s := newServer(slices.Clone(items), filepath.Join(dir, "labels"), filepath.Join(dir, "flagged"),
		filepath.Join(dir, "dismissed.json"), make(map[string]string), ignoredPath, make(map[string]string))
	h := s.handler()
	post := func(url string, a answer) *httptest.ResponseRecorder {
		b, _ := json.Marshal(a)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, url, bytes.NewReader(b)))
		return w
	}
	left := func() []string {
		return util.MapSlice(s.items, func(it *item) string { return it.report.ID })
	}

	if w := post("/api/ignore", answer{ID: "d/3"}); w.Code != http.StatusOK {
		t.Fatalf("ignore: %d %s", w.Code, w.Body)
	}
	if w := post("/api/ignore", answer{ID: "d/4"}); w.Code != http.StatusOK {
		t.Fatalf("ignore: %d %s", w.Code, w.Body)
	}
	if got := left(); !slices.Equal(got, []string{"d/5"}) {
		t.Errorf("left %v, want d/5", got)
	}
	ignored := make(map[string]string)
	if err := readJSON(ignoredPath, &ignored); err != nil || len(ignored) != 2 || ignored["alice"] == "" ||
		ignored["s2"] == "" {
		t.Errorf("ignored file %v, %v", ignored, err)
	}

	if w := post("/api/undo", answer{}); w.Code != http.StatusOK {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	if w := post("/api/undo", answer{}); w.Code != http.StatusOK {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	if got := left(); !slices.Equal(got, []string{"d/1", "d/2", "d/3", "d/4", "d/5"}) {
		t.Errorf("undo left %v, want the original order", got)
	}
	ignored = make(map[string]string)
	if err := readJSON(ignoredPath, &ignored); err != nil || len(ignored) != 0 {
		t.Errorf("undo left the ignored file %v, %v", ignored, err)
	}
}

// The decode cache gives the same outputs on a second run without decoding,
// and a different fingerprint, from a change to the decoder, empties it.
func TestDecodeCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decodes.json")
	r := decodedReport(t, "d/1", 0, "american one twenty three descend and maintain five thousand")

	cache, err := loadDecodeCache(path, "one")
	if err != nil {
		t.Fatal(err)
	}
	first := decodeItem(newDecoder(cache), r, false, nil, nil)
	if err := cache.save(); err != nil {
		t.Fatal(err)
	}

	cache, err = loadDecodeCache(path, "one")
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := cache.lookup("d/1\x00"+viceModel, r.Transcript); !ok || a.Decoded != first.current {
		t.Errorf("cached %+v, %v; decoded %q", a, ok, first.current)
	}
	// A cached output stands in for the decoder's.
	cache.store("d/1\x00"+viceModel, r.Transcript, stt.Attempt{Transcript: r.Transcript, Decoded: "AAL123 H090"})
	if it := decodeItem(newDecoder(cache), r, false, nil, nil); it.current != "AAL123 H090" {
		t.Errorf("decoded %q, not the cached output", it.current)
	}

	// What the nav traces add to the context changes the decoder's input,
	// so an output from before does not stand in.
	traced := *r
	traced.traceContext = "0123456789abcdef"
	if it := decodeItem(newDecoder(cache), &traced, false, nil, nil); it.current != first.current {
		t.Errorf("decoded %q with a trace context, want %q", it.current, first.current)
	}

	if cache, err = loadDecodeCache(path, "two"); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.lookup("d/1\x00"+viceModel, r.Transcript); ok {
		t.Error("a cache for another fingerprint was used")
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
