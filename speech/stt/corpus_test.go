// speech/stt/corpus_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	jsonTestsDir = flag.String("tests", "tests", "`directory` of the JSON tests that TestSTTFromJSONFiles runs")
	printRules   = flag.Bool("rules", false,
		"print the phraseology rules that each JSON test's decode matched, for cmd/sttreview -select; run one test at a time")
)

// TestSTTFromJSONFiles runs all JSON test files from the -tests directory.
// Each file contains a transcript, the full aircraft context, and the expected
// command output. This allows regression testing with real-world scenarios.
// Short mode runs a tenth of them.
func TestSTTFromJSONFiles(t *testing.T) {
	testsDir := *jsonTestsDir

	// Check if tests directory exists
	if _, err := os.Stat(testsDir); os.IsNotExist(err) {
		t.Skip("tests/ directory not found")
		return
	}

	// Find all JSON files
	files, err := filepath.Glob(filepath.Join(testsDir, "*.json"))
	if err != nil {
		t.Fatalf("failed to glob test files: %v", err)
	}

	if len(files) == 0 {
		t.Skip("no JSON test files found in tests/")
		return
	}

	provider := NewTranscriber(nil)

	for i, file := range files {
		if testing.Short() && i%10 != 0 {
			continue
		}
		testName := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(testName, func(t *testing.T) {
			t.Parallel()

			testFile, err := LoadTestFile(file)
			if err != nil {
				t.Fatalf("failed to load %s: %v", file, err)
			}

			aircraft := testFile.BuildAircraftMap()

			// A test with a second transcript decodes as vice does, with
			// the retry that an inconclusive first transcript calls for.
			a := provider.Decode(aircraft, testFile.Transcript)
			if retry := testFile.RetryTranscript; retry != nil {
				rd, err := provider.DecodeWithRetry(aircraft, testFile.Transcript, "",
					func() (string, error) { return *retry, nil })
				if err != nil {
					t.Fatal(err)
				}
				a = rd.Attempt
			}
			if *printRules {
				for _, rule := range a.Rules {
					fmt.Println("rule:", rule)
				}
			}
			if !testFile.Matches(a.Decoded, aircraft) {
				t.Errorf("got %q, want %q", a.Decoded, testFile.Expected())
			}
		})
	}
}
