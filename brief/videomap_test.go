// brief/videomap_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package brief

import (
	"slices"
	"strings"
	"testing"
)

func TestParseVideoMapContent(t *testing.T) {
	t.Run("ignores config control lines and parses annotations", func(t *testing.T) {
		content := strings.Join([]string{
			"::: if dep:13",
			"map: TEST MAP",
			"::: endif dep:13",
			"file: videomaps/test.gob.zst",
			"width: 80%",
			"point: N040.00.00.000,W073.00.00.000",
			"label: FIRST",
			"point: N041.00.00.000,W074.00.00.000",
			"label: SECOND",
			"arrow: N040.00.00.000,W073.00.00.000/d4000 N040.01.00.000,W073.01.00.000",
			"label: FLOW",
		}, "\n")

		docMap, err := parseVideoMapContent(content)
		if err != nil {
			t.Fatalf("parseVideoMapContent returned error: %v", err)
		}
		if got, want := docMap.Width, 80; got != want {
			t.Fatalf("width = %d, want %d", got, want)
		}
		if len(docMap.Maps) != 1 || docMap.Maps[0] != "TEST MAP" {
			t.Fatalf("unexpected maps: %#v", docMap.Maps)
		}
		if len(docMap.Annotations) != 3 {
			t.Fatalf("got %d annotations, want 3", len(docMap.Annotations))
		}
		if docMap.Annotations[0].Type != AnnotationPoint || docMap.Annotations[1].Type != AnnotationPoint {
			t.Fatalf("expected first two annotations to be points, got %#v", docMap.Annotations[:2])
		}
		if docMap.Annotations[2].Type != AnnotationArrow {
			t.Fatalf("expected third annotation to be arrow, got %v", docMap.Annotations[2].Type)
		}
		if ann := docMap.Annotations[2].Vertices[0].Annotation; ann == nil || ann.DescentAltitude != 4000 {
			t.Fatalf("expected descent annotation at first arrow vertex, got %#v", ann)
		}
	})

	t.Run("tolerates runs of whitespace in line/arrow/polygon point lists", func(t *testing.T) {
		content := strings.Join([]string{
			"file: videomaps/test.gob.zst",
			"map: TEST",
			"line: N040.00.00.000,W073.00.00.000   N041.00.00.000,W074.00.00.000\t\tN042.00.00.000,W075.00.00.000",
		}, "\n")

		docMap, err := parseVideoMapContent(content)
		if err != nil {
			t.Fatalf("parseVideoMapContent returned error: %v", err)
		}
		if len(docMap.Annotations) != 1 {
			t.Fatalf("got %d annotations, want 1", len(docMap.Annotations))
		}
		if got := len(docMap.Annotations[0].Vertices); got != 3 {
			t.Fatalf("got %d vertices, want 3", got)
		}
	})

	t.Run("returns parsing errors for malformed inputs", func(t *testing.T) {
		tests := []struct {
			name    string
			content string
			want    string
		}{
			{
				name: "invalid width",
				content: strings.Join([]string{
					"file: videomaps/test.gob.zst",
					"map: TEST MAP",
					"width: wide",
				}, "\n"),
				want: "invalid width value",
			},
			{
				name: "invalid extent",
				content: strings.Join([]string{
					"file: videomaps/test.gob.zst",
					"map: TEST MAP",
					"extent: onlyone",
				}, "\n"),
				want: "extent must have exactly 2 points",
			},
			{
				name: "invalid location",
				content: strings.Join([]string{
					"file: videomaps/test.gob.zst",
					"map: TEST MAP",
					"point: nowhere",
				}, "\n"),
				want: "invalid location",
			},
			{
				name: "invalid waypoint annotation",
				content: strings.Join([]string{
					"file: videomaps/test.gob.zst",
					"map: TEST MAP",
					"arrow: N040.00.00.000,W073.00.00.000/x4000 N040.01.00.000,W073.01.00.000",
				}, "\n"),
				want: "unknown annotation type",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, err := parseVideoMapContent(tt.content)
				if err == nil {
					t.Fatal("expected error")
				}
				requireContains(t, err.Error(), tt.want)
			})
		}
	})
}

func TestParseMarkdownVideoMapValidation(t *testing.T) {
	t.Run("valid brief de-duplicates referenced files", func(t *testing.T) {
		content := []byte(strings.Join([]string{
			"```configurations dep",
			"13: Depart 13",
			"```",
			"::: if dep:13",
			"shown",
			"::: endif dep:13",
			"```videomap One",
			"map: MAP-A",
			"file: videomaps/test.gob.zst",
			"arrow: N040.00.00.000,W073.00.00.000 N040.01.00.000,W073.01.00.000",
			"```",
			"```videomap Two",
			"map: MAP-B",
			"file: videomaps/test.gob.zst",
			"point: N040.02.00.000,W073.02.00.000",
			"label: POINT",
			"```",
		}, "\n"))

		parsed := ParseMarkdown(content, ParseOptions{})
		if errs := allErrors(parsed); len(errs) > 0 {
			t.Fatalf("unexpected parse errors: %v", errs)
		}
		if files := parsed.VideoMapFiles(); len(files) != 1 {
			t.Fatalf("expected single de-duplicated file entry, got %v", files)
		}
	})

	t.Run("zero-manifest validation still catches config syntax but skips map validation", func(t *testing.T) {
		content := []byte(strings.Join([]string{
			"::: if UNKNOWN",
			"bad",
			"::: endif UNKNOWN",
			"```videomap MissingMapsOkayHere",
			"map: NOT-CHECKED",
			"file: videomaps/missing.gob.zst",
			"point: N040.00.00.000,W073.00.00.000",
			"label: HERE",
			"```",
		}, "\n"))

		parsed := ParseMarkdown(content, ParseOptions{})
		if !slices.Contains(parsed.VideoMapFiles(), "videomaps/missing.gob.zst") {
			t.Fatalf("expected referenced file to be collected even without manifests, got %v", parsed.VideoMapFiles())
		}
		errs := strings.Join(allErrors(parsed), "\n")
		requireContains(t, errs, `undefined configuration "UNKNOWN"`)
		if strings.Contains(errs, "video map file") {
			t.Fatalf("expected map validation to be skipped, got: %s", errs)
		}
	})

	t.Run("reports annotation validation errors", func(t *testing.T) {
		content := []byte(strings.Join([]string{
			"```videomap Broken",
			"map: SOME-MAP",
			"file: videomaps/test.gob.zst",
			"line: N040.00.00.000,W073.00.00.000",
			"```",
		}, "\n"))

		parsed := ParseMarkdown(content, ParseOptions{})
		errs := strings.Join(allErrors(parsed), "\n")
		requireContains(t, errs, `line/arrow must have at least 2 points`)
	})
}

func TestParseVideoMapContentAirspace(t *testing.T) {
	t.Run("bare airspace draws all consolidated positions", func(t *testing.T) {
		content := strings.Join([]string{
			"map: TEST MAP",
			"file: videomaps/test.gob.zst",
			"airspace:",
		}, "\n")

		docMap, err := parseVideoMapContent(content)
		if err != nil {
			t.Fatalf("parseVideoMapContent returned error: %v", err)
		}
		if len(docMap.Annotations) != 1 {
			t.Fatalf("got %d annotations, want 1", len(docMap.Annotations))
		}
		ann := docMap.Annotations[0]
		if ann.Type != AnnotationAirspace {
			t.Fatalf("annotation type = %v, want AnnotationAirspace", ann.Type)
		}
		if len(ann.AirspaceTCPs) != 0 {
			t.Fatalf("expected empty AirspaceTCPs, got %v", ann.AirspaceTCPs)
		}
	})

	t.Run("airspace with TCP", func(t *testing.T) {
		content := strings.Join([]string{
			"map: TEST MAP",
			"file: videomaps/test.gob.zst",
			"airspace: 2J",
		}, "\n")

		docMap, err := parseVideoMapContent(content)
		if err != nil {
			t.Fatalf("parseVideoMapContent returned error: %v", err)
		}
		if len(docMap.Annotations) != 1 {
			t.Fatalf("got %d annotations, want 1", len(docMap.Annotations))
		}
		ann := docMap.Annotations[0]
		if ann.Type != AnnotationAirspace {
			t.Fatalf("annotation type = %v, want AnnotationAirspace", ann.Type)
		}
		if len(ann.AirspaceTCPs) != 1 || ann.AirspaceTCPs[0] != "2J" {
			t.Fatalf("AirspaceTCPs = %v, want [2J]", ann.AirspaceTCPs)
		}
	})

	t.Run("multiple airspace lines preserve order alongside other annotations", func(t *testing.T) {
		content := strings.Join([]string{
			"map: TEST MAP",
			"file: videomaps/test.gob.zst",
			"airspace: 2J",
			"point: N040.00.00.000,W073.00.00.000",
			"label: HERE",
			"airspace: 4J",
		}, "\n")

		docMap, err := parseVideoMapContent(content)
		if err != nil {
			t.Fatalf("parseVideoMapContent returned error: %v", err)
		}
		if len(docMap.Annotations) != 3 {
			t.Fatalf("got %d annotations, want 3", len(docMap.Annotations))
		}
		types := []AnnotationType{docMap.Annotations[0].Type, docMap.Annotations[1].Type, docMap.Annotations[2].Type}
		want := []AnnotationType{AnnotationAirspace, AnnotationPoint, AnnotationAirspace}
		for i := range types {
			if types[i] != want[i] {
				t.Fatalf("annotation %d type = %v, want %v", i, types[i], want[i])
			}
		}
		if docMap.Annotations[0].AirspaceTCPs[0] != "2J" {
			t.Fatalf("first airspace TCP = %q, want 2J", docMap.Annotations[0].AirspaceTCPs[0])
		}
		if docMap.Annotations[2].AirspaceTCPs[0] != "4J" {
			t.Fatalf("third airspace TCP = %q, want 4J", docMap.Annotations[2].AirspaceTCPs[0])
		}
	})
}
