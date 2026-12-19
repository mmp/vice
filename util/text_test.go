// util/text_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package util

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestTransposeStrings(t *testing.T) {
	tests := []struct {
		name    string
		input   []string
		want    []string
		wantErr bool
	}{
		{
			name:  "simple 2x2",
			input: []string{"ab", "cd"},
			want:  []string{"ac", "bd"},
		},
		{
			name:  "3x3 matrix",
			input: []string{"abc", "def", "ghi"},
			want:  []string{"adg", "beh", "cfi"},
		},
		{
			name:  "single string",
			input: []string{"hello"},
			want:  []string{"h", "e", "l", "l", "o"},
		},
		{
			name:  "empty input",
			input: []string{},
			want:  nil,
		},
		{
			name:    "unequal lengths",
			input:   []string{"abc", "de"},
			want:    nil,
			wantErr: true,
		},
		{
			name:  "single character strings",
			input: []string{"a", "b", "c"},
			want:  []string{"abc"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := TransposeStrings(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("TransposeStrings() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("TransposeStrings() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWrapText(t *testing.T) {
	input := "this is a test_with_a_long_line of stuff"
	expected := "this is \n  a \n  test_with_a_long_line \n  of \n  stuff"
	wrap, lines := WrapText(input, 8, 2, false, false)
	if wrap != expected {
		t.Errorf("wrapping gave %q; expected %q", wrap, expected)
	}
	if lines != 5 {
		t.Errorf("wrapping returned %d lines, expected 5", lines)
	}
}

// A line that starts with a space is preformatted and stays whole unless
// wrapAll is set; the lines around it still wrap.
func TestWrapTextPreformatted(t *testing.T) {
	pre := "    This is a preformatted line that should stay intact."
	if wrap, lines := WrapText(pre, 20, 0, false, false); wrap != pre || lines != 1 {
		t.Errorf("preformatted line gave %q, %d lines; expected %q, 1 line", wrap, lines, pre)
	}

	input := "wrap this line please\n" + pre + "\nand wrap this one too"
	expected := "wrap this line \nplease\n" + pre + "\nand wrap this one \ntoo"
	if wrap, lines := WrapText(input, 20, 0, false, false); wrap != expected || lines != 5 {
		t.Errorf("mixed lines gave %q, %d lines; expected %q, 5 lines", wrap, lines, expected)
	}

	if wrap, _ := WrapText(pre, 20, 0, true, false); wrap == pre {
		t.Errorf("wrapAll left the preformatted line unwrapped: %q", wrap)
	}
}

func TestWrapNoSpace(t *testing.T) {
	// Test breaking mid-word when WrapNoSpace is true
	input := "supercalifragilisticexpialidocious"
	wrap, lines := WrapText(input, 10, 2, false, true)
	expected := "supercalif\n  ragilist\n  icexpial\n  idocious"
	if wrap != expected {
		t.Errorf("WrapNoSpace gave %q; expected %q", wrap, expected)
	}
	if lines != 4 {
		t.Errorf("WrapNoSpace returned %d lines, expected 4", lines)
	}

	// Test that without WrapNoSpace, long words overflow
	wrap2, lines2 := WrapText(input, 10, 2, false, false)
	if wrap2 != input {
		t.Errorf("Without WrapNoSpace gave %q; expected %q", wrap2, input)
	}
	if lines2 != 1 {
		t.Errorf("Without WrapNoSpace returned %d lines, expected 1", lines2)
	}
}

func TestStopShouting(t *testing.T) {
	input := "UNITED AIRLINES (North America)"
	expected := "United Airlines (North America)"
	ss := StopShouting(input)
	if ss != expected {
		t.Errorf("Got %q, expected %q", ss, expected)
	}
}

func TestHash(t *testing.T) {
	h, err := Hash(strings.NewReader("hello world"))
	if err != nil {
		t.Errorf("hash error: %v", err)
	}
	if !slices.Equal(h, []byte{0xb9, 0x4d, 0x27, 0xb9, 0x93, 0x4d, 0x3e, 0x08, 0xa5, 0x2e, 0x52, 0xd7, 0xda, 0x7d, 0xab,
		0xfa, 0xc4, 0x84, 0xef, 0xe3, 0x7a, 0x53, 0x80, 0xee, 0x90, 0x88, 0xf7, 0xac, 0xe2, 0xef, 0xcd, 0xe9}) {
		t.Errorf("hash mismatch")
	}
}

func TestCutFunc(t *testing.T) {
	tests := []struct {
		input  string
		before string
		after  string
		found  bool
	}{
		{"hello world", "hello", " world", true},
		{"abc123def", "abc", "123def", true},
		{"nospace", "nospace", "", false},
		{"", "", "", false},
		{" leading", "", " leading", true},
	}

	for _, tc := range tests {
		before, after, found := CutFunc(tc.input, func(r rune) bool { return r == ' ' || (r >= '0' && r <= '9') })
		if before != tc.before || after != tc.after || found != tc.found {
			t.Errorf("CutFunc(%q): got (%q, %q, %v), want (%q, %q, %v)",
				tc.input, before, after, found, tc.before, tc.after, tc.found)
		}
	}
}

func TestCutAtSpace(t *testing.T) {
	tests := []struct {
		input  string
		before string
		after  string
	}{
		{"hello world", "hello", " world"},
		{"N123AP +HAI", "N123AP", " +HAI"},
		{"nospace", "nospace", ""},
		{"", "", ""},
		{" leading", "", " leading"},
		{"multiple  spaces", "multiple", "  spaces"},
	}

	for _, tc := range tests {
		before, after := CutAtSpace(tc.input)
		if before != tc.before || after != tc.after {
			t.Errorf("CutAtSpace(%q): got (%q, %q), want (%q, %q)",
				tc.input, before, after, tc.before, tc.after)
		}
	}
}

func TestStripANSI(t *testing.T) {
	tests := []struct {
		input, want string
	}{
		{"plain", "plain"},
		{"\x1b[90m#*sim.Aircraft\x1b[0m {", "#*sim.Aircraft {"},
		{"\x1b[33m+\x1b[0mSquawk => \x1b[1;38;5;113m3556\x1b[0m", "+Squawk => 3556"},
		{"", ""},
	}

	for _, tc := range tests {
		if got := StripANSI(tc.input); got != tc.want {
			t.Errorf("StripANSI(%q): got %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestEditDistance(t *testing.T) {
	type test struct {
		input     string
		options   []string
		expected1 []string
		expected2 []string
	}
	options := []string{"hello", "house", "mouse", "Hallow", "blunt", "blouse", "mousse", "halo"}
	tests := []test{
		{input: "hallo", options: options, expected1: []string{"hello", "halo"}, expected2: []string{"Hallow"}},
		// "blouse" is three edits away; "mousse" is two, with the "es" swapped.
		{input: "houses", options: options, expected1: []string{"house"}, expected2: []string{"mouse", "mousse"}},
		{input: "monitor", options: options, expected1: nil, expected2: nil},
		{input: "KRZAE", options: []string{"KRAZE", "OKRAE", "LVZ", "KHZL", "KRDG", "KRIZZ"},
			expected1: []string{"KRAZE"}, expected2: []string{"OKRAE"}},
	}
	for tc := range slices.Values(tests) {
		d1, d2 := SelectInTwoEdits(tc.input, slices.Values(tc.options), nil, nil)
		if !slices.Equal(d1, tc.expected1) {
			t.Errorf("for %q 1 edit expected %v, got %v", tc.input, tc.expected1, d1)
		}
		if !slices.Equal(d2, tc.expected2) {
			t.Errorf("for %q 2 edit expected %v, got %v", tc.input, tc.expected2, d2)
		}
	}
}
