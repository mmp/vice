// cmd/sttreview/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// sttreview reviews the voice transmissions that vice users reported, in a
// mirror of the vice-archive bucket (see cdocs/archive.md). It decodes the
// transcript of each transmission that has not been reviewed with the
// current decoder, ranks the ones that look wrongly decoded first, and
// serves a page on this computer for reviewing them. The page plays a
// transmission's audio, shows its transcripts and their decodes, and saves
// the reviewer's answer as a label: the decoder output that the audio calls
// for, which applies to any speech recognition model (see label).
//
// A transmission is reviewed once it has a label or the reviewer dismisses
// it. The reviewer can also ignore a reporter, for example one whose
// phraseology is consistently nonstandard. Then the transmissions from that
// reporter that are not reviewed leave the list to review, now and in later
// runs. A report from before vice sent a reporter ID names only its session,
// so for such a report, sttreview ignores the session instead.
//
// Before it ranks the transmissions that are not reviewed, sttreview
// transcribes their audio with other speech recognition models, unless the
// transcripts are cached already or cannot change the ranking (see
// transcribeMissing). The signals that rank a transmission are a later
// repeat of it in the same session, the decodes of the models'
// transcripts, a decode that differs from vice's at the time, and checks of
// the transcript against the decode. A proposals file can give a proposed
// answer, a reason, and a phraseology category for a transmission; -export
// writes what a proposer needs.
//
// With -score, sttreview instead reports, for vice's transcripts and each
// model's, how often the current decoder's output is the label's: the
// accuracy of the whole pipeline from audio to command.
//
// Usage, from the root of the repository:
//
//	go run ./cmd/sttreview [flags] mirror-directory
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/parakeet"
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
)

var (
	addr          = flag.String("addr", "127.0.0.1:8765", "`address` to serve the review page on")
	modelsFlag    = flag.String("models", "resources/models/ggml-rasr-parakeet-v1-q8_0.bin", "comma-separated Parakeet model `files` whose transcripts are compared")
	cacheFlag     = flag.String("cache", "~/.sttreview/transcripts.jsonl", "`file` of the models' transcripts")
	decodesFlag   = flag.String("decodes", "~/.sttreview/decodes.json", "`file` of the decoder's outputs, which hold while speech/stt is unchanged")
	noTranscribe  = flag.Bool("no-transcribe", false, "use only the cached transcripts")
	score         = flag.Bool("score", false, "report how often each model's transcript decodes to the labels, and exit")
	selectFlag    = flag.Bool("select", false, "choose the transcript tests in -tests by what they cover (see selectTests), and exit")
	reselect      = flag.Bool("reselect", false, "with -select, keep only the pinned tests and pick among all candidates")
	apply         = flag.Bool("apply", false, "with -select, change -tests to match the selection")
	k             = flag.Int("k", 2, "with -select, pick tests until each feature is in this many `tests`")
	testsFlag     = flag.String("tests", "speech/stt/tests", "`directory` of the transcript tests")
	proposalsFlag = flag.String("proposals", "~/.sttreview/proposals.json", "`file` of proposed answers")
	dismissedFlag = flag.String("dismissed", "~/.sttreview/dismissed.json", "`file` of the dismissed transmissions")
	ignoredFlag   = flag.String("ignored", "~/.sttreview/ignored.json", "`file` of the reporter and session IDs whose transmissions are not reviewed")
	labelsFlag    = flag.String("labels", "speech/stt/labels", "`directory` of the reviewers' labels")
	flaggedFlag   = flag.String("flagged", "speech/stt/flagged", "`directory` of the transmissions flagged for investigation")
	exportFlag    = flag.String("export", "", "write the transmissions to review as JSON lines to `file` and exit")
)

func main() {
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: sttreview [flags] mirror-directory")
		os.Exit(2)
	}
	if err := run(flag.Arg(0)); err != nil {
		fmt.Fprintf(os.Stderr, "sttreview: %v\n", err)
		os.Exit(1)
	}
}

func run(mirror string) error {
	reports, err := loadReports(filepath.Join(mirror, "stt"))
	if err != nil {
		return err
	}
	cache, err := loadTranscriptCache(expandHome(*cacheFlag))
	if err != nil {
		return err
	}
	proposals := make(map[string]proposal)
	if err := readJSON(expandHome(*proposalsFlag), &proposals); err != nil {
		return err
	}
	dismissed := make(map[string]string)
	if err := readJSON(expandHome(*dismissedFlag), &dismissed); err != nil {
		return err
	}
	ignored := make(map[string]string)
	if err := readJSON(expandHome(*ignoredFlag), &ignored); err != nil {
		return err
	}
	labels, err := readReportFiles(*labelsFlag, func(l label) string { return l.Report })
	if err != nil {
		return err
	}
	flags, err := readReportFiles(*flaggedFlag, func(f investigation) string { return f.Report })
	if err != nil {
		return err
	}
	reviewed := make(map[string]bool)
	for id := range labels {
		reviewed[id] = true
	}
	for id := range flags {
		reviewed[id] = true
	}
	for id := range dismissed {
		reviewed[id] = true
	}

	modelPaths := strings.Split(*modelsFlag, ",")
	models := util.MapSlice(modelPaths, modelName)
	db.InitDB()
	stt.DisableStdoutTrace()
	parakeet.SetLogCallback(nil)

	if *selectFlag {
		return selectTests(reports, labels, *testsFlag)
	}

	if *score {
		labeled := util.FilterSlice(reports, func(r *report) bool {
			_, ok := labels[r.ID]
			return ok
		})
		if !*noTranscribe {
			if err := transcribeMissing(cache, decodeAll(labeled, nil, cache, models, nil), modelPaths, false, nil); err != nil {
				return err
			}
		}
		printScores(labeled, labels, models, cache)
		return nil
	}

	queue := util.FilterSlice(reports, func(r *report) bool { return reviewed[r.ID] || ignored[r.reporter()] == "" })
	unreviewed := util.FilterSlice(queue, func(r *report) bool { return !reviewed[r.ID] })
	fmt.Printf("%d transmissions: %d labeled, %d flagged, %d dismissed, %d ignored, %d not reviewed\n",
		len(reports), len(labels), len(flags), len(dismissed), len(reports)-len(queue), len(unreviewed))
	fingerprint, err := decoderFingerprint()
	if err != nil {
		return fmt.Errorf("run sttreview from the root of the repository: %w", err)
	}
	decodes, err := loadDecodeCache(expandHome(*decodesFlag), fingerprint)
	if err != nil {
		return err
	}
	fmt.Printf("Decoding %d transmissions\n", len(queue))
	decoded := decodeAll(queue, reviewed, cache, models, decodes)
	if !*noTranscribe {
		toReview := util.FilterSlice(decoded, func(it *item) bool { return !reviewed[it.report.ID] })
		if err := transcribeMissing(cache, toReview, modelPaths, true, decodes); err != nil {
			return err
		}
	}
	if err := decodes.save(); err != nil {
		return err
	}
	items := rank(decoded, reviewed, proposals)
	samples := len(util.FilterSlice(items, func(it *item) bool { return it.sample }))
	fmt.Printf("%d to review: %d flagged or proposed, %d random\n", len(items), len(items)-samples, samples)

	if *exportFlag != "" {
		return export(*exportFlag, items)
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("%w (another program is serving on %s; -addr picks another address)", err, *addr)
	}
	fmt.Printf("Review at http://%s/\n", ln.Addr())
	s := newServer(items, *labelsFlag, *flaggedFlag, expandHome(*dismissedFlag), dismissed,
		expandHome(*ignoredFlag), ignored)
	return http.Serve(ln, s.handler())
}

// exportedItem is what a proposer needs to know about a transmission.
type exportedItem struct {
	ID         string                  `json:"id"`
	Transcript string                  `json:"transcript"`
	Vice       string                  `json:"vice"`    // vice's decode at the time
	Current    string                  `json:"current"` // the current decoder's
	Models     []modelDecode           `json:"models"`
	Repeat     *repeatView             `json:"repeat,omitempty"`
	Signals    []string                `json:"signals"`
	Aircraft   map[string]stt.Aircraft `json:"aircraft"`
}

func export(path string, items []*item) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	// A random transmission needs no proposal.
	for _, it := range util.FilterSlice(items, func(it *item) bool { return !it.sample }) {
		e := exportedItem{
			ID:         it.report.ID,
			Transcript: it.report.Transcript,
			Vice:       it.report.Expected(),
			Current:    it.current,
			Models:     it.models,
			Repeat:     it.repeatView(),
			Signals:    it.signals,
			Aircraft:   it.report.STTAircraft,
		}
		if err := enc.Encode(e); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}

// readJSON reads the JSON file at path into v. A missing file leaves v as
// it is.
func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func expandHome(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}
