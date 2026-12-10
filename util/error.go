// util/error.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package util

import (
	"fmt"
	"iter"
	"os"
	"slices"
	"strings"

	"github.com/mmp/vice/log"
)

// ErrorLogger is a small utility class used to log errors when validating
// the parsed JSON scenarios. It tracks context about what is currently
// being validated and accumulates multiple errors, making it possible to
// log errors while still continuing validation. It keeps one copy of each
// error, because a check that runs over several similar values can find the
// same problem more than once.
type ErrorLogger struct {
	// Tracked via Push()/Pop() calls to remember what we're looking at if
	// an error is found.
	hierarchy []string
	// Actual error messages to report.
	errors []string
}

func (e *ErrorLogger) Push(s string) {
	if e == nil {
		return
	}
	e.hierarchy = append(e.hierarchy, s)
}

func (e *ErrorLogger) Pop() {
	if e == nil || len(e.hierarchy) == 0 {
		return
	}
	e.hierarchy = e.hierarchy[:len(e.hierarchy)-1]
}

func (e *ErrorLogger) ErrorString(s string, args ...any) {
	if e == nil {
		return
	}
	e.add(strings.Join(e.hierarchy, " / ") + ": " + fmt.Sprintf(s, args...))
}

func (e *ErrorLogger) Error(err error) {
	if e == nil {
		return
	}
	e.add(strings.Join(e.hierarchy, " / ") + ": " + err.Error())
}

// add records the error unless e already has the same one.
func (e *ErrorLogger) add(msg string) {
	if !slices.Contains(e.errors, msg) {
		e.errors = append(e.errors, msg)
	}
}

func (e *ErrorLogger) HaveErrors() bool {
	return e != nil && len(e.errors) > 0
}

// MergeFrom appends errors from other onto e, prefixing each with e's
// current hierarchy. The other ErrorLogger's hierarchy is preserved in
// the message bodies (each error is already a fully-qualified string).
func (e *ErrorLogger) MergeFrom(other *ErrorLogger) {
	if e == nil || other == nil || len(other.errors) == 0 {
		return
	}
	prefix := strings.Join(e.hierarchy, " / ")
	for _, msg := range other.errors {
		if prefix == "" {
			e.add(msg)
		} else {
			e.add(prefix + " / " + msg)
		}
	}
}

func (e *ErrorLogger) Errors() iter.Seq[string] {
	return func(yield func(s string) bool) {
		if e != nil {
			for _, err := range e.errors {
				if !yield(err) {
					return
				}
			}
		}
	}
}

func (e *ErrorLogger) PrintErrors(lg *log.Logger) {
	if e == nil {
		return
	}

	// Two loops so they aren't interleaved with logging to stdout
	if lg != nil {
		for _, err := range e.errors {
			lg.Errorf("%+v", err)
		}
	}
	for _, err := range e.errors {
		fmt.Fprintln(os.Stderr, err)
	}
}

func (e *ErrorLogger) String() string {
	if e == nil {
		return ""
	}
	return strings.Join(e.errors, "\n")
}

func (e *ErrorLogger) CheckDepth(d int) {
	if e == nil || e.CurrentDepth() == d {
		return
	}

	if r := recover(); r == nil {
		// Don't give spurious warnings when there's a panic.
		fmt.Printf("Initial ErrorLogger depth %d, final %d\n", d, e.CurrentDepth())
		fmt.Printf("Current: %s\n", strings.Join(e.hierarchy, " / "))
		for _, f := range log.Callstack(nil) {
			fmt.Printf("%15s:%d %s\n", f.File, f.Line, f.Function)
		}
		os.Exit(1)
	} else {
		panic(r)
	}
}

func (e *ErrorLogger) CurrentDepth() int {
	if e == nil {
		return 0
	}
	return len(e.hierarchy)
}
