// cmd/stttest/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// cmd/stttest runs a single STT test case from a JSON file.
//
// Usage:
//
//	go run ./cmd/stttest path/to/test.json
//
// Exit code 0 on pass, 1 on fail.
package main

import (
	"fmt"
	"os"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/speech/stt"
)

func main() {
	// Initialize the aviation database for aircraft performance lookups
	db.InitDB()

	if len(os.Args) != 2 {
		fmt.Fprintf(os.Stderr, "Usage: %s <test.json>\n", os.Args[0])
		os.Exit(1)
	}

	file := os.Args[1]
	testFile, err := stt.LoadTestFile(file)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading test file: %v\n", err)
		os.Exit(1)
	}

	aircraft := testFile.BuildAircraftMap()

	// A test with a second transcript decodes as vice does, with the retry
	// that an inconclusive first transcript calls for.
	provider := stt.NewTranscriber(nil)
	a := provider.Decode(aircraft, testFile.Transcript)
	if retry := testFile.RetryTranscript; retry != nil {
		rd, err := provider.DecodeWithRetry(aircraft, testFile.Transcript, "",
			func() (string, error) { return *retry, nil })
		if err != nil {
			fmt.Fprintf(os.Stderr, "DecodeWithRetry error: %v\n", err)
			os.Exit(1)
		}
		a = rd.Attempt
	}

	fmt.Printf("File:       %s\n", file)
	fmt.Printf("Transcript: %s\n", testFile.Transcript)
	if testFile.RetryTranscript != nil {
		fmt.Printf("Retry:      %s\n", *testFile.RetryTranscript)
	}
	if testFile.Reason != "" {
		fmt.Printf("Note:       %s\n", testFile.Reason)
	}
	fmt.Printf("Expected:   %q\n", testFile.Expected())
	fmt.Printf("Actual:     %q\n", a.Decoded)
	for _, rule := range a.Rules {
		fmt.Printf("Rule:       %s\n", rule)
	}

	if testFile.Matches(a.Decoded, aircraft) {
		fmt.Println("\nPASS")
		os.Exit(0)
	} else {
		fmt.Println("\nFAIL")
		os.Exit(1)
	}
}
