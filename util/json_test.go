// util/json_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package util

import (
	"maps"
	"slices"
	"testing"
)

func TestFindDuplicateJSONKeys(t *testing.T) {
	tests := []struct {
		name     string
		json     string
		expected []DuplicateJSONKey
	}{
		{
			name:     "no duplicates",
			json:     `{"a": 1, "b": 2, "c": 3}`,
			expected: nil,
		},
		{
			name: "simple duplicate at root",
			json: `{"a": 1, "b": 2, "a": 3}`,
			expected: []DuplicateJSONKey{
				{Path: "", Key: "a"},
			},
		},
		{
			name: "duplicate in nested object",
			json: `{"outer": {"inner": 1, "inner": 2}}`,
			expected: []DuplicateJSONKey{
				{Path: "outer", Key: "inner"},
			},
		},
		{
			name: "multiple duplicates at different levels",
			json: `{"a": 1, "a": 2, "nested": {"b": 1, "b": 2}}`,
			expected: []DuplicateJSONKey{
				{Path: "", Key: "a"},
				{Path: "nested", Key: "b"},
			},
		},
		{
			name:     "array with objects no duplicates",
			json:     `{"items": [{"x": 1}, {"x": 2}]}`,
			expected: nil,
		},
		{
			name: "duplicate inside array element",
			json: `{"items": [{"x": 1, "x": 2}]}`,
			expected: []DuplicateJSONKey{
				{Path: "items", Key: "x"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := FindDuplicateJSONKeys([]byte(tt.json))

			if len(result) != len(tt.expected) {
				t.Errorf("expected %d duplicates, got %d", len(tt.expected), len(result))
				return
			}

			for i, exp := range tt.expected {
				if result[i].Path != exp.Path || result[i].Key != exp.Key {
					t.Errorf("duplicate %d: expected {Path: %q, Key: %q}, got {Path: %q, Key: %q}",
						i, exp.Path, exp.Key, result[i].Path, result[i].Key)
				}
			}
		})
	}
}

func TestSingleOrArrayJSON(t *testing.T) {
	type test struct {
		json   string
		expect []int
		err    bool
	}
	for _, c := range []test{
		{json: "null", expect: []int{}},
		{json: "1234", expect: []int{1234}},
		{json: "[ 1, 4, 9]", expect: []int{1, 4, 9}},
		{json: "hai", err: true},
		{json: `{ "foo": 12 }`, err: true},
	} {
		var s SingleOrArray[int]
		err := s.UnmarshalJSON([]byte(c.json))
		if err != nil && c.err == false {
			t.Errorf("Unexpected error %q -> %v", c.json, err)
		} else if err == nil && c.err == true {
			t.Errorf("Expected error for %q but got none", c.json)
		}

		if slices.Compare(s, c.expect) != 0 {
			t.Errorf("Decode mismatch: %q gave %v expected %v", c.json, s, c.expect)
		}
	}
}

func TestOneOfJSON(t *testing.T) {
	type test struct {
		json string
		str  string
		m    map[string]string
		err  bool
	}
	for _, c := range []test{
		{json: `"hello"`, str: "hello"},
		{json: `{ "a": "1", "b": "2" }`, m: map[string]string{"a": "1", "b": "2"}},
		{json: "1234", err: true},
	} {
		var o OneOf[string, map[string]string]
		err := o.UnmarshalJSON([]byte(c.json))

		if err != nil && c.err == false {
			t.Errorf("Unexpected error %q -> %v", c.json, err)
		} else if err == nil && c.err == true {
			t.Errorf("Expected error for %q but got none", c.json)
		}

		if o.A != nil && *o.A != c.str {
			t.Errorf("String decode mismatch: %q gave %q expected %q", c.json, *o.A, c.str)
		}
		if o.B != nil && !maps.Equal(*o.B, c.m) {
			t.Errorf("Map decode mismatch: %q gave %v expected %v", c.json, *o.B, c.m)
		}
	}
}
