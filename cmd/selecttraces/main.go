// cmd/selecttraces/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// selecttraces chooses the nav traces in nav/testtraces by the code that
// they run. It replays each candidate trace with the nav package built for
// coverage. A trace's features are the statement blocks of nav that it ran,
// each with the power of two of how many times it ran. selecttraces keeps
// some traces and then picks greedily: each pick is the trace with the most
// features that fewer than -k of the kept traces and earlier picks have. It
// only picks traces that replay exactly as recorded, so a pick needs no
// blessing.
//
// Usage, from the root of the repository:
//
//	go run ./cmd/selecttraces [flags] [mirror-directory]
//
// The candidates are the traces in nav/testtraces and the traces in the
// mirror of the vice-archive bucket (see cdocs/archive.md) that are not in
// nav/testtraces/synced.txt. A routine run keeps every trace in
// nav/testtraces and picks among the new ones. With -reselect, it keeps only
// the traces in nav/testtraces/pinned.txt, the ones there for a reason such
// as reproducing a bug, and picks among all of the candidates.
//
// With -apply, selecttraces copies the picks into nav/testtraces, removes
// the traces that -reselect did not keep or pick, and adds the new
// candidates to synced.txt so that later runs do not replay them again.
//
// Servers and clients that run earlier releases keep recording traces, so
// selecttraces patches each trace from the mirror to the commands that nav
// takes now before it replays it. A pick goes into nav/testtraces patched.
package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/mmp/vice/cmd/internal/coverselect"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/util"
)

const traceExt = ".jsonl.gz"

var (
	goarch   = flag.String("goarch", "amd64", "`architecture` to replay on; the corpus is blessed on amd64")
	jobs     = flag.Int("j", runtime.NumCPU(), "`number` of traces to replay at once")
	k        = flag.Int("k", 2, "pick traces until each feature is in this many `traces`")
	reselect = flag.Bool("reselect", false, "keep only the pinned traces of nav/testtraces and pick among all candidates")
	apply    = flag.Bool("apply", false, "change nav/testtraces to match the selection")
)

// candidate is a trace that selecttraces may keep or pick.
type candidate struct {
	path     string
	size     int64
	corpus   bool  // whether it is in nav/testtraces
	replays  bool  // whether it replays exactly as recorded
	features []int // what it covers; see coverage
}

func (c candidate) name() string { return filepath.Base(c.path) }

// key returns the name of the trace without its extension and .human, as
// synced.txt lists it. A trace that a server was still writing when it
// stopped never got its .human name.
func key(name string) string {
	return strings.TrimSuffix(strings.TrimSuffix(name, traceExt), ".human")
}

func main() {
	flag.Parse()
	if flag.NArg() > 1 || *k < 1 {
		fmt.Fprintln(os.Stderr, "usage: selecttraces [flags] [mirror-directory]")
		os.Exit(2)
	}
	if err := run(flag.Arg(0)); err != nil {
		fmt.Fprintf(os.Stderr, "selecttraces: %v\n", err)
		os.Exit(1)
	}
}

func run(mirror string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	corpusDir := filepath.Join(root, "nav", "testtraces")
	if _, err := os.Stat(filepath.Join(root, "nav", "trace_test.go")); err != nil {
		return fmt.Errorf("run selecttraces from the root of the repository: %w", err)
	}

	synced, err := readLines(filepath.Join(corpusDir, "synced.txt"))
	if err != nil {
		return err
	}
	pinned, err := readLines(filepath.Join(corpusDir, "pinned.txt"))
	if err != nil {
		return err
	}

	cands, err := findCandidates(corpusDir, mirror, synced)
	if err != nil {
		return err
	}
	for name := range pinned {
		if !slices.ContainsFunc(cands, func(c candidate) bool { return c.corpus && c.name() == name }) {
			return fmt.Errorf("pinned trace %s is not in nav/testtraces", name)
		}
	}

	tmp, err := os.MkdirTemp("", "selecttraces")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	if err := patchMirrorTraces(cands, filepath.Join(tmp, "patched")); err != nil {
		return err
	}

	bin := filepath.Join(tmp, "nav.test")
	build := exec.Command("go", "test", "-c", "-cover", "-covermode=count", "-coverpkg=github.com/mmp/vice/nav",
		"-o", bin, "./nav")
	build.Env = append(os.Environ(), "GOARCH="+*goarch)
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("building nav for coverage: %w", err)
	}

	cov := coverselect.NewFeatures()
	if err := replayAll(cands, bin, filepath.Join(root, "nav"), tmp, cov); err != nil {
		return err
	}

	var kept []int
	for i, c := range cands {
		if c.corpus && (!*reselect || pinned[c.name()]) {
			kept = append(kept, i)
		}
	}
	features := util.MapSlice(cands, func(c candidate) []int { return c.features })
	eligible := util.MapSlice(cands, func(c candidate) bool { return c.replays })
	// Among traces with as many needed features, prefer one in the corpus,
	// so that the corpus changes less, and then the smaller one.
	picks := coverselect.Pick(features, eligible, kept, cov.Len(), *k, func(a, b int) bool {
		if cands[a].corpus != cands[b].corpus {
			return cands[a].corpus
		}
		return cmp.Or(cmp.Compare(cands[a].size, cands[b].size), strings.Compare(cands[a].path, cands[b].path)) < 0
	})
	report(cands, features, kept, picks, pinned, cov.Len())

	if *apply {
		return applySelection(cands, kept, picks, corpusDir, synced)
	}
	return nil
}

// readLines returns the set of lines in a file, without comments that start
// with # and without blank lines. A missing file has none.
func readLines(path string) (map[string]bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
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

// findCandidates returns the traces in the corpus and the traces in the
// mirror whose keys are not in synced, one per key.
func findCandidates(corpusDir, mirror string, synced map[string]bool) ([]candidate, error) {
	var cands []candidate
	seen := make(map[string]bool)
	add := func(path string, corpus bool) error {
		if seen[key(filepath.Base(path))] {
			return nil
		}
		seen[key(filepath.Base(path))] = true
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		cands = append(cands, candidate{path: path, size: info.Size(), corpus: corpus})
		return nil
	}

	paths, err := filepath.Glob(filepath.Join(corpusDir, "*"+traceExt))
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		if err := add(p, true); err != nil {
			return nil, err
		}
	}
	if mirror == "" {
		return cands, nil
	}

	navtraces, err := filepath.Abs(filepath.Join(mirror, "navtraces"))
	if err != nil {
		return nil, err
	}
	err = filepath.WalkDir(navtraces, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, traceExt) || synced[key(d.Name())] {
			return err
		}
		return add(path, false)
	})
	return cands, err
}

// patchMirrorTraces replaces each candidate from the mirror with a patched
// copy in dir. A trace that does not load stays as it is, and its replay
// fails.
func patchMirrorTraces(cands []candidate, dir string) error {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	for i := range cands {
		c := &cands[i]
		if c.corpus {
			continue
		}
		t, err := navtrace.Load(c.path)
		if err != nil {
			continue
		}
		patchTrace(t)
		path := filepath.Join(dir, c.name())
		if err := t.Save(path); err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		c.path, c.size = path, info.Size()
	}
	return nil
}

// patchTrace changes the trace's commands to the arguments that nav's
// methods take now, and its header's Nav to the fields that nav has now.
func patchTrace(t *navtrace.Trace) {
	// A procedure turn's maneuvers applied its completion altitude as an
	// assigned altitude, with AssignAltitude and ClearAltitudeOnFinal,
	// until nav applied it as a restriction.
	if bytes.Contains(t.Header.Nav, []byte(`"ClearAltitudeOnFinal"`)) {
		t.Header.Nav = deleteKeys(t.Header.Nav, "AssignAltitude", "ClearAltitudeOnFinal")
	}
	// The flight state holds the phase of flight since it replaced the
	// aircraft's type of flight. An earlier trace starts in the phase of
	// the type of flight that its header gives.
	if !bytes.Contains(t.Header.Nav, []byte(`"Progress"`)) {
		phase := nav.PhaseEnroute
		switch t.Header.Flight {
		case "departure":
			phase = nav.PhaseDeparture
		case "arrival":
			phase = nav.PhaseArrival
		}
		t.Header.Nav = setFlightStateProgress(t.Header.Nav, phase)
	}
	for _, r := range t.Records {
		c := r.Command
		if c == nil {
			continue
		}
		// ClimbViaSID and DescendViaSTAR take the procedure's name first
		// since the readback names it. The name does not change the flight.
		if (c.Name == "ClimbViaSID" || c.Name == "DescendViaSTAR") && len(c.Args) == 3 {
			c.Args = slices.Insert(c.Args, 0, json.RawMessage(`""`))
		}
	}
}

// setFlightStateProgress returns the JSON of a Nav with its flight state's
// Progress set to p, or the JSON unchanged if it does not decode.
func setFlightStateProgress(b json.RawMessage, p nav.FlightPhase) json.RawMessage {
	var n, fs map[string]json.RawMessage
	if json.Unmarshal(b, &n) != nil || json.Unmarshal(n["FlightState"], &fs) != nil {
		return b
	}
	progress, err := json.Marshal(p)
	if err != nil {
		return b
	}
	fs["Progress"] = progress
	if n["FlightState"], err = json.Marshal(fs); err != nil {
		return b
	}
	out, err := json.Marshal(n)
	if err != nil {
		return b
	}
	return out
}

// deleteKeys returns the JSON with the given keys removed from every object
// in it, or the JSON unchanged if it does not decode.
func deleteKeys(b json.RawMessage, keys ...string) json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return b
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for _, k := range keys {
				delete(v, k)
			}
			for _, e := range v {
				walk(e)
			}
		case []any:
			for _, e := range v {
				walk(e)
			}
		}
	}
	walk(v)
	out, err := json.Marshal(v)
	if err != nil {
		return b
	}
	return out
}

// replayAll replays each candidate in the nav test binary bin, one process
// per trace, and records whether it replays exactly and what it covers.
func replayAll(cands []candidate, bin, navDir, tmp string, cov *coverselect.Features) error {
	work := make(chan int)
	errs := make(chan error, len(cands))
	var wg sync.WaitGroup
	for range *jobs {
		wg.Go(func() {
			for i := range work {
				if err := replay(&cands[i], bin, navDir, filepath.Join(tmp, fmt.Sprintf("%d.cov", i)), cov); err != nil {
					errs <- err
				}
			}
		})
	}
	for i := range cands {
		work <- i
		if (i+1)%500 == 0 {
			fmt.Fprintf(os.Stderr, "replayed %d of %d traces\n", i+1, len(cands))
		}
	}
	close(work)
	wg.Wait()
	close(errs)
	return <-errs
}

func replay(c *candidate, bin, navDir, profile string, cov *coverselect.Features) error {
	name := strings.TrimSuffix(c.name(), traceExt)
	cmd := exec.Command(bin, "-test.run", "^TestTraces$/^"+regexp.QuoteMeta(name)+"$",
		"-test.coverprofile", profile, "-traces", filepath.Dir(c.path))
	cmd.Dir = navDir
	if err := cmd.Run(); err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); ok {
			// The trace diverged or could not be replayed.
			return nil
		}
		return err
	}
	c.replays = true

	var err error
	if c.features, err = cov.ReadProfile(profile); err != nil {
		return err
	}
	if len(c.features) == 0 {
		return fmt.Errorf("%s: TestTraces did not replay it", c.path)
	}
	return nil
}

func report(cands []candidate, features [][]int, kept, picks []int, pinned map[string]bool, n int) {
	var corpus, mirror, mirrorReplays int
	for _, c := range cands {
		switch {
		case c.corpus:
			corpus++
			if !c.replays {
				fmt.Printf("  does not replay exactly: %s\n", c.name())
			}
		case c.replays:
			mirror++
			mirrorReplays++
		default:
			mirror++
		}
	}
	fmt.Printf("%d traces in nav/testtraces, %d of them pinned; %d new in the mirror, of which %d replay exactly\n",
		corpus, len(pinned), mirror, mirrorReplays)

	selected := slices.Concat(kept, picks)
	var size int64
	var fromCorpus int
	for _, i := range selected {
		size += cands[i].size
		if cands[i].corpus {
			fromCorpus++
		}
	}
	all := make([]int, len(cands))
	for i := range all {
		all[i] = i
	}

	fmt.Printf("The candidates have %d features; %d of them are in at least %d candidates\n", n,
		coverselect.AtLeast(features, all, n, *k), *k)
	fmt.Printf("Kept %d traces and picked %d, %d of them new; the selection is %d traces, %.1f MB\n",
		len(kept), len(picks), len(kept)+len(picks)-fromCorpus, len(kept)+len(picks), float64(size)/(1<<20))
	fmt.Printf("The selection has %d features, %d of them in at least %d traces\n",
		coverselect.AtLeast(features, selected, n, 1), coverselect.AtLeast(features, selected, n, *k), *k)
	if *reselect {
		fmt.Printf("It drops %d traces from nav/testtraces\n", corpus-fromCorpus)
	}
}

// applySelection copies the new picks into the corpus, removes the corpus
// traces that the selection does not have, and adds the keys of the traces
// from the mirror to synced.txt.
func applySelection(cands []candidate, kept, picks []int, corpusDir string, synced map[string]bool) error {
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
			if err := copyFile(c.path, filepath.Join(corpusDir, c.name())); err != nil {
				return err
			}
		}
		if !c.corpus {
			synced[key(c.name())] = true
		}
	}

	var sb strings.Builder
	for _, line := range slices.Sorted(maps.Keys(synced)) {
		sb.WriteString(line)
		sb.WriteByte('\n')
	}
	return os.WriteFile(filepath.Join(corpusDir, "synced.txt"), []byte(sb.String()), 0o644)
}

func copyFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}
