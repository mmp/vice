// cmd/sttreview/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// sttreview reviews the voice transmissions that vice users reported, in a
// mirror of the vice-archive bucket (see cdocs/archive.md). It decodes the
// transcript of each transmission that has not been reviewed with the
// current decoder, ranks them, and serves a page on this computer for
// reviewing them. The page plays a transmission's audio, shows its
// transcripts and their decodes, and saves the reviewer's answer as a
// label: the decoder output that the audio calls for, which applies to any
// speech recognition model (see label). It also copies the report and its
// audio to speech/stt/reports, because the mirror holds only recent reports.
// The labeled and flagged transmissions come from there, never from the
// mirror.
//
// A transmission is reviewed once it has a label or the reviewer dismisses
// it. The reviewer can also ignore a reporter, for example one whose
// phraseology is consistently nonstandard. Then the transmissions from that
// reporter that are not reviewed leave the list to review, now and in later
// runs. A report from before vice sent a reporter ID names only its session,
// so for such a report, sttreview ignores the session instead.
//
// The ranking lists the transmissions from the most recent build of vice
// first, because those show what the current code does wrong. A build is
// as recent as the commit time of its revision. Within each build, the
// transmissions that look wrongly decoded come first.
//
// Before it ranks the transmissions that are not reviewed, sttreview
// transcribes their audio with other speech recognition models, unless the
// transcripts are cached already or cannot change the ranking (see
// transcribeMissing). The signals that rank a transmission judge the
// current decoder's output for the shipped model's transcript: a
// phraseology rule in it that few labels use, a later repeat of it in the
// same session, other transcripts that decode differently (vice's own
// among them, if vice used an older model), a change since vice decoded
// the same transcript, checks of the transcript against the decode, and a
// kind of command that few labels have. The answer that the page starts
// with is that output.
//
// The decoder's fix prior uses the position and route of an aircraft,
// which the reports from before the prior lack. sttreview takes them from
// the nav traces of the mirror where a trace has the aircraft at the moment
// of the transmission (see fillTraceContexts). A transmission's signals say
// so if its decode differs without them, which is the fix prior's doing.
//
// A report's aircraft context holds the spoken names of fixes and aircraft
// types from the time of the transmission. sttreview replaces them with the
// names that the pronunciation files (resources/say*.json) give now, so
// that a change to those files shows in the decodes.
//
// A context also says which approach an aircraft expects. A report from
// vice 0.15.5 or earlier gives the approach's full name, and a later one
// gives its ID. sttreview gives the mirror's reports the ID when it loads
// them, so the reports that it keeps have IDs. The ID comes from the
// aircraft's nav trace if one has its moment, and otherwise from the
// context's own approaches (see convertApproachNames).
//
// With -score, sttreview instead reports, for vice's transcripts and each
// model's, how often the current decoder's output is the label's: the
// accuracy of the whole pipeline from audio to command. -score, -misses and
// -select use only the labeled transmissions, so they take no mirror.
//
// Usage, from the root of the repository:
//
//	go run ./cmd/sttreview [flags] mirror-directory
//	go run ./cmd/sttreview -score, -misses or -select [flags]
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
	"slices"
	"strings"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/parakeet"
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
)

var (
	addr          = flag.String("addr", "127.0.0.1:8765", "`address` to serve the review page on")
	modelsFlag    = flag.String("models", "", "comma-separated Parakeet model `files` to compare with the shipped model")
	cacheFlag     = flag.String("cache", "speech/stt/review/transcripts.jsonl", "`file` of the models' transcripts")
	decodesFlag   = flag.String("decodes", "speech/stt/review/decodes.json", "`file` of the decoder's outputs, which hold while speech/stt is unchanged")
	noTranscribe  = flag.Bool("no-transcribe", false, "use only the cached transcripts")
	score         = flag.Bool("score", false, "report how often each model's transcript decodes to the labels, and exit")
	missesFlag    = flag.String("misses", "", "write a transcript test to `directory` for each label that the shipped model's transcript does not decode to, list them, and exit")
	selectFlag    = flag.Bool("select", false, "choose the transcript tests in -tests by what they cover (see selectTests), and exit")
	reselect      = flag.Bool("reselect", false, "with -select, keep only the pinned tests and pick among all candidates")
	apply         = flag.Bool("apply", false, "with -select, change -tests to match the selection")
	fixPrior      = flag.Bool("fixprior", false, "fit the decoder's fix prior to the mirror's nav traces and the traces in nav/testtraces, write speech/stt/fixprior_weights.go, and exit")
	k             = flag.Int("k", 2, "with -select, pick tests until each feature is in this many `tests`")
	testsFlag     = flag.String("tests", "speech/stt/tests", "`directory` of the transcript tests")
	dismissedFlag = flag.String("dismissed", "speech/stt/review/dismissed.json", "`file` of the dismissed transmissions")
	ignoredFlag   = flag.String("ignored", "speech/stt/review/ignored.json", "`file` of the reporter and session IDs whose transmissions are not reviewed")
	labelsFlag    = flag.String("labels", "speech/stt/labels", "`directory` of the reviewers' labels")
	reportsFlag   = flag.String("reports", "speech/stt/reports", "`directory` of the labeled and flagged transmissions, with their audio")
	flaggedFlag   = flag.String("flagged", "speech/stt/flagged", "`directory` of the transmissions flagged for investigation")
)

// shippedModel is the speech recognition model that vice ships (see
// sttModelFile in client/stt.go). Every transmission to review gets its
// transcript.
const shippedModel = "resources/models/ggml-rasr-parakeet-v1-q8_0.bin"

func main() {
	flag.Parse()
	labelsOnly := *score || *missesFlag != "" || *selectFlag
	if labelsOnly && flag.NArg() != 0 || !labelsOnly && flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: sttreview [flags] mirror-directory\n"+
			"       sttreview -score, -misses or -select [flags]")
		os.Exit(2)
	}

	var err error
	switch {
	case labelsOnly:
		err = useLabels()
	case *fixPrior:
		err = fitFixPrior([]string{filepath.Join(flag.Arg(0), "navtraces"), "nav/testtraces"},
			"speech/stt/fixprior_weights.go")
	default:
		err = serveReview(flag.Arg(0))
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "sttreview: %v\n", err)
		os.Exit(1)
	}
}

// keptReports is the labeled and flagged transmissions with their labels and
// flags, by report ID.
type keptReports struct {
	reports []*report
	labels  map[string]label
	flags   map[string]investigation
}

// loadKept loads the labeled and flagged transmissions.
func loadKept() (keptReports, error) {
	var k keptReports
	var err error
	if k.labels, err = readReportFiles(*labelsFlag, func(l label) string { return l.Report }); err != nil {
		return k, err
	}
	if k.flags, err = readReportFiles(*flaggedFlag, func(f investigation) string { return f.Report }); err != nil {
		return k, err
	}
	if k.reports, err = loadReports(*reportsFlag, nil); err != nil {
		return k, err
	}

	ids := make(map[string]bool)
	for _, r := range k.reports {
		ids[r.ID] = true
	}
	for id := range k.labels {
		if !ids[id] {
			return k, fmt.Errorf("%s has no report with audio for the label %s", *reportsFlag, id)
		}
	}
	return k, nil
}

// modelPaths returns the files of the models to run: the shipped model and
// those that -models names.
func modelPaths() []string {
	paths := []string{shippedModel}
	if *modelsFlag != "" {
		paths = append(paths, strings.Split(*modelsFlag, ",")...)
	}
	return paths
}

// useLabels does what -score, -misses, and -select ask for. They use only
// the labeled transmissions.
func useLabels() error {
	k, err := loadKept()
	if err != nil {
		return err
	}
	cache, err := loadTranscriptCache(*cacheFlag)
	if err != nil {
		return err
	}
	db.InitDB()
	updateSpokenNames(k.reports)
	stt.DisableStdoutTrace()
	parakeet.SetLogCallback(nil)

	if *selectFlag {
		return selectTests(k.reports, k.labels, cache, *testsFlag)
	}

	labeled := util.FilterSlice(k.reports, func(r *report) bool {
		_, ok := k.labels[r.ID]
		return ok
	})
	models := util.MapSlice(modelPaths(), modelName)
	if !*noTranscribe {
		if err := transcribeMissing(cache, decodeAll(labeled, nil, cache, models, nil), modelPaths(), false, nil); err != nil {
			return err
		}
	}
	if *missesFlag != "" {
		return writeMisses(labeled, k.labels, cache, *missesFlag)
	}
	printScores(labeled, k.labels, models, cache)
	return nil
}

// serveReview ranks the transmissions of the mirror that are not reviewed
// and serves the review page.
func serveReview(mirror string) error {
	k, err := loadKept()
	if err != nil {
		return err
	}
	reviewed := make(map[string]bool)
	for _, r := range k.reports {
		reviewed[r.ID] = true
	}
	fresh, err := loadReports(filepath.Join(mirror, "stt"), reviewed)
	if err != nil {
		return err
	}
	if len(fresh) == 0 {
		return fmt.Errorf("%s: no transmissions with audio that are not labeled or flagged", mirror)
	}
	traced, err := fillTraceContexts(fresh, filepath.Join(mirror, "navtraces"))
	if err != nil {
		return err
	}
	convertApproachNames(fresh)
	fmt.Printf("The nav traces give the position and route of aircraft in %d of %d transmissions of the mirror\n",
		traced, len(fresh))

	reports := slices.Concat(k.reports, fresh)
	if unknown := fillBuildTimes(reports); len(unknown) > 0 {
		fmt.Printf("git does not know the revisions %s, so their transmissions rank as the oldest (git fetch can add them)\n",
			strings.Join(unknown, ", "))
	}
	db.InitDB()
	updateSpokenNames(reports)
	cache, err := loadTranscriptCache(*cacheFlag)
	if err != nil {
		return err
	}
	dismissed := make(map[string]string)
	if err := readJSON(*dismissedFlag, &dismissed); err != nil {
		return err
	}
	ignored := make(map[string]string)
	if err := readJSON(*ignoredFlag, &ignored); err != nil {
		return err
	}
	for id := range dismissed {
		reviewed[id] = true
	}
	models := util.MapSlice(modelPaths(), modelName)
	stt.DisableStdoutTrace()
	parakeet.SetLogCallback(nil)

	queue := util.FilterSlice(reports, func(r *report) bool { return reviewed[r.ID] || ignored[r.reporter()] == "" })
	unreviewed := util.FilterSlice(queue, func(r *report) bool { return !reviewed[r.ID] })
	fmt.Printf("%d transmissions: %d labeled, %d flagged, %d dismissed, %d ignored, %d not reviewed\n",
		len(reports), len(k.labels), len(k.flags), len(queue)-len(unreviewed)-len(k.reports), len(reports)-len(queue),
		len(unreviewed))
	fingerprint, err := decoderFingerprint()
	if err != nil {
		return fmt.Errorf("run sttreview from the root of the repository: %w", err)
	}
	decodes, err := loadDecodeCache(*decodesFlag, fingerprint)
	if err != nil {
		return err
	}
	fmt.Printf("Decoding %d transmissions\n", len(queue))
	decoded := decodeAll(queue, reviewed, cache, models, decodes)
	if !*noTranscribe {
		toReview := util.FilterSlice(decoded, func(it *item) bool { return !reviewed[it.report.ID] })
		if err := transcribeMissing(cache, toReview, modelPaths(), true, decodes); err != nil {
			return err
		}
	}
	labelRules := countLabelRules(k.labels, k.reports, cache, decodes)
	if err := decodes.save(); err != nil {
		return err
	}
	items := rank(decoded, reviewed, countLabelShapes(k.labels, k.reports), labelRules)
	flagged := len(util.FilterSlice(items, func(it *item) bool { return it.score > 0 }))
	samples := len(util.FilterSlice(items, func(it *item) bool { return it.sample }))
	fmt.Printf("%d to review: %d flagged, %d random\n", len(items), flagged, samples)
	located := util.FilterSlice(items, func(it *item) bool { return it.fixContext })
	fmt.Printf("The decoder has the addressed aircraft's position and route in %d of them: the fix prior decides %d decodes\n",
		len(located), len(util.FilterSlice(located, (*item).fixPriorDecides)))

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("%w (another program is serving on %s; -addr picks another address)", err, *addr)
	}
	fmt.Printf("Review at http://%s/\n", ln.Addr())
	s := newServer(items, *reportsFlag, *labelsFlag, *flaggedFlag, *dismissedFlag, dismissed, *ignoredFlag, ignored)
	return http.Serve(ln, s.handler())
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
