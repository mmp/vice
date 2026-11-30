// cmd/sttreview/select.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/mmp/vice/cmd/internal/coverselect"
	"github.com/mmp/vice/speech/stt"
)

// testCandidate is a transcript test that -select may keep or pick: one in
// speech/stt/tests, or one made from a label.
type testCandidate struct {
	name     string // the test file's name, without .json
	path     string // where the file is, in the corpus or a scratch directory
	size     int64
	corpus   bool
	pinned   bool
	passes   bool  // whether the current decoder passes it
	features []int // what it covers; see coverselect
}

// selectTests chooses the transcript tests in testsDir by what they cover:
// the statement blocks of speech/stt that a test runs, each with the power
// of two of its run count, and the phraseology rules that its decode
// matches. The candidates are the tests in testsDir and, made from each
// labeled transmission that no test names, a test with the shipped model's
// transcript and the label's answer. A routine run keeps every test in testsDir and picks
// among the labeled transmissions. With -reselect, it keeps only the tests
// that testsDir/pinned.txt lists and picks among all of the candidates. It
// only picks tests that the current decoder passes, and it picks until
// each feature is in -k tests. With -apply it writes the picks to testsDir
// and, with -reselect, removes the tests that it did not keep or pick.
func selectTests(reports []*report, labels map[string]label, cache *transcriptCache, testsDir string) error {
	pinned, err := readLines(filepath.Join(testsDir, "pinned.txt"))
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "sttselect")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	cands, err := testCandidates(reports, labels, cache, testsDir, filepath.Join(tmp, "labeled"), pinned)
	if err != nil {
		return err
	}

	bin := filepath.Join(tmp, "stt.test")
	build := exec.Command("go", "test", "-c", "-cover", "-covermode=count",
		"-coverpkg=github.com/mmp/vice/speech/stt", "-o", bin, "./speech/stt")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("building speech/stt for coverage: %w", err)
	}

	features := coverselect.NewFeatures()
	if err := runTests(cands, bin, tmp, features); err != nil {
		return err
	}

	var kept []int
	for i, c := range cands {
		if c.corpus && (!*reselect || c.pinned) {
			kept = append(kept, i)
		}
	}
	fs := make([][]int, len(cands))
	eligible := make([]bool, len(cands))
	for i, c := range cands {
		fs[i], eligible[i] = c.features, c.passes
	}
	// Among tests with as many needed features, prefer one in the corpus,
	// so that the corpus changes less, and then the smaller one.
	picks := coverselect.Pick(fs, eligible, kept, features.Len(), *k, func(a, b int) bool {
		if cands[a].corpus != cands[b].corpus {
			return cands[a].corpus
		}
		return cmp.Or(cmp.Compare(cands[a].size, cands[b].size), strings.Compare(cands[a].name, cands[b].name)) < 0
	})
	reportSelection(cands, fs, kept, picks, features.Len())

	if *apply {
		return applyTestSelection(cands, kept, picks, testsDir)
	}
	return nil
}

// testCandidates returns the tests in testsDir and, written to labeledDir,
// a test for each labeled transmission that no test in testsDir names and
// that the shipped model has transcribed.
func testCandidates(reports []*report, labels map[string]label, cache *transcriptCache, testsDir, labeledDir string,
	pinned map[string]bool) ([]testCandidate, error) {
	var cands []testCandidate
	tested := make(map[string]bool)
	paths, err := filepath.Glob(filepath.Join(testsDir, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		tf, err := stt.LoadTestFile(p)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		tested[tf.Report] = true
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(filepath.Base(p), ".json")
		cands = append(cands, testCandidate{name: name, path: p, size: info.Size(), corpus: true,
			pinned: pinned[filepath.Base(p)]})
	}
	for name := range pinned {
		if !slices.ContainsFunc(cands, func(c testCandidate) bool { return c.name+".json" == name }) {
			return nil, fmt.Errorf("pinned test %s is not in %s", name, testsDir)
		}
	}

	untranscribed := 0
	for _, r := range reports {
		l, ok := labels[r.ID]
		if !ok || tested[r.ID] {
			continue
		}
		tf := r.TestFile
		if name := modelName(shippedModel); modelName(r.Model) != name {
			t, ok := cache.lookup(r.ID, name)
			if !ok {
				untranscribed++
				continue
			}
			tf.Transcript, tf.RetryTranscript, tf.Model = t.Text, t.Retry, name
		}
		tf.Callsign, tf.Command, tf.Reason, tf.Report = l.Callsign, l.Command, l.Note, r.ID
		path, err := writeTest(labeledDir, tf)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		cands = append(cands, testCandidate{name: strings.TrimSuffix(filepath.Base(path), ".json"), path: path,
			size: info.Size()})
	}
	if untranscribed > 0 {
		fmt.Printf("%d labeled transmissions have no transcript from %s; run sttreview without -no-transcribe\n",
			untranscribed, modelName(shippedModel))
	}
	return cands, nil
}

// runTests runs each candidate in the speech/stt test binary bin, one
// process per test, and records whether it passes and what it covers.
func runTests(cands []testCandidate, bin, tmp string, features *coverselect.Features) error {
	work := make(chan int)
	errs := make(chan error, len(cands))
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Go(func() {
			for i := range work {
				if err := runTest(&cands[i], bin, filepath.Join(tmp, fmt.Sprintf("%d.cov", i)), features); err != nil {
					errs <- err
				}
			}
		})
	}
	for i := range cands {
		work <- i
		if (i+1)%500 == 0 {
			fmt.Printf("ran %d of %d tests\n", i+1, len(cands))
		}
	}
	close(work)
	wg.Wait()
	close(errs)
	return <-errs
}

func runTest(c *testCandidate, bin, profile string, features *coverselect.Features) error {
	dir, err := filepath.Abs(filepath.Dir(c.path))
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "-test.run", "^TestSTTFromJSONFiles$/^"+regexp.QuoteMeta(c.name)+"$", "-test.v",
		"-test.coverprofile", profile, "-tests", dir, "-rules")
	cmd.Dir = "speech/stt"
	out, err := cmd.Output()
	if err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			return err
		}
	}
	c.passes = err == nil

	if c.features, err = features.ReadProfile(profile); err != nil {
		return err
	}
	if len(c.features) == 0 {
		return fmt.Errorf("%s: TestSTTFromJSONFiles did not run it", c.path)
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		if rule, ok := strings.CutPrefix(sc.Text(), "rule: "); ok {
			c.features = append(c.features, features.ID("rule:"+rule))
		}
	}
	return sc.Err()
}

func reportSelection(cands []testCandidate, features [][]int, kept, picks []int, n int) {
	var corpus, failing, labeled, labeledPass, pinned int
	for _, c := range cands {
		switch {
		case c.corpus:
			corpus++
			if c.pinned {
				pinned++
			}
			if !c.passes {
				failing++
			}
		case c.passes:
			labeled++
			labeledPass++
		default:
			labeled++
		}
	}
	fmt.Printf("%d tests, %d of them pinned and %d failing; %d new labeled transmissions, %d of them decoded right\n",
		corpus, pinned, failing, labeled, labeledPass)

	all := make([]int, len(cands))
	for i := range all {
		all[i] = i
	}
	selected := slices.Concat(kept, picks)
	var size int64
	var fromCorpus int
	for _, i := range selected {
		size += cands[i].size
		if cands[i].corpus {
			fromCorpus++
		}
	}
	fmt.Printf("The candidates have %d features; %d of them are in at least %d candidates\n", n,
		coverselect.AtLeast(features, all, n, *k), *k)
	fmt.Printf("Kept %d tests and picked %d, %d of them new; the selection is %d tests, %.1f MB\n",
		len(kept), len(picks), len(selected)-fromCorpus, len(selected), float64(size)/(1<<20))
	fmt.Printf("The selection has %d features, %d of them in at least %d tests\n",
		coverselect.AtLeast(features, selected, n, 1), coverselect.AtLeast(features, selected, n, *k), *k)
	if *reselect {
		fmt.Printf("It drops %d tests\n", corpus-fromCorpus)
	}
}

// applyTestSelection writes the picked tests made from labels to testsDir
// and removes the tests in testsDir that the selection does not have.
func applyTestSelection(cands []testCandidate, kept, picks []int, testsDir string) error {
	selected := make(map[int]bool)
	for _, i := range slices.Concat(kept, picks) {
		selected[i] = true
	}
	for i, c := range cands {
		switch {
		case c.corpus && !selected[i]:
			if err := os.Remove(c.path); err != nil {
				return err
			}
		case !c.corpus && selected[i]:
			tf, err := stt.LoadTestFile(c.path)
			if err != nil {
				return err
			}
			if _, err := writeTest(testsDir, tf); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeTest writes a test file in dir, named after its transcript, and
// returns its path.
func writeTest(dir string, tf stt.TestFile) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(tf, "", "  ")
	if err != nil {
		return "", err
	}
	b = append(b, '\n')

	base := stt.SanitizeTestFilename(tf.Transcript)
	for n := 1; ; n++ {
		name := base + ".json"
		if n > 1 {
			name = fmt.Sprintf("%s_%d.json", base, n)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		} else if err != nil {
			return "", err
		}
		if _, err := f.Write(b); err != nil {
			f.Close()
			return "", err
		}
		return path, f.Close()
	}
}

// readLines returns the set of lines in a file, without comments that start
// with # and without blank lines. A missing file has none.
func readLines(path string) (map[string]bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]bool{}, nil
	} else if err != nil {
		return nil, err
	}
	lines := make(map[string]bool)
	for line := range strings.Lines(string(b)) {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.TrimSpace(line); line != "" {
			lines[line] = true
		}
	}
	return lines, nil
}
