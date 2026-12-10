// util/error_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package util

import (
	"errors"
	"slices"
	"testing"
)

func TestErrorLoggerDropsDuplicates(t *testing.T) {
	var e ErrorLogger
	e.Push("Arrival")
	e.ErrorString("fix %q unknown", "ABCDE")
	e.ErrorString("fix %q unknown", "ABCDE")
	e.Error(errors.New(`fix "ABCDE" unknown`))
	e.Push("Airport KJFK")
	e.ErrorString("fix %q unknown", "ABCDE")
	e.Pop()
	e.Pop()

	var other ErrorLogger
	other.ErrorString("bad runway")
	e.Push("Group")
	e.MergeFrom(&other)
	e.MergeFrom(&other)
	e.Pop()

	want := []string{
		`Arrival: fix "ABCDE" unknown`,
		`Arrival / Airport KJFK: fix "ABCDE" unknown`,
		`Group / : bad runway`,
	}
	if got := slices.Collect(e.Errors()); !slices.Equal(got, want) {
		t.Errorf("errors = %q, want %q", got, want)
	}
}
