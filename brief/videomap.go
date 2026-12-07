// brief/videomap.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package brief

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// VideoMapBlock represents an annotated video map embedded in scenario
// brief markdown using a fenced "videomap" code block.
type VideoMapBlock struct {
	File        string
	Maps        []string
	Annotations []MapAnnotation
	Extent      [2]math.Point2LL // Optional extent (upper-left, lower-right)
	Width       int              // Width as percentage (1-100), default 100
}

// AnnotationType specifies the type of map annotation.
type AnnotationType int

const (
	AnnotationLine AnnotationType = iota
	AnnotationArrow
	AnnotationPolygon
	AnnotationFix
	AnnotationPoint
	AnnotationAirspace // Per-controller airspace boundaries
)

// WaypointAnnotation holds an annotation associated with a waypoint.
type WaypointAnnotation struct {
	ClimbAltitude   int // Altitude to climb to (0 if not specified)
	DescentAltitude int // Altitude to descend to (0 if not specified)
}

// AnnotatedVertex holds a coordinate point and its optional annotation.
type AnnotatedVertex struct {
	Point      math.Point2LL
	Annotation *WaypointAnnotation // nil if there is no annotation
}

// MapAnnotation represents a drawable element on a video map.
type MapAnnotation struct {
	Type         AnnotationType    // Type of annotation (line, arrow, polygon, fix, point, airspace)
	Vertices     []AnnotatedVertex // Coordinates with optional annotations (single vertex for fix/point)
	Label        []string          // Multi-line text label
	AirspaceTCPs []string          // For AnnotationAirspace; empty = user's consolidated positions
}

// Validate runs structural checks that do not depend on caller-side state:
// file present, at least one map specified, and per-annotation vertex counts.
// Cross-reference checks (map existence in the named file, airspace TCP
// existence) are driven by callbacks at ParseMarkdown time; see HasMap and
// HasAirspaceTCP on ParseOptions.
func (m *VideoMapBlock) Validate() []string {
	var errs []string
	if m.File == "" {
		errs = append(errs, "no video map file specified")
		return errs
	}
	if len(m.Maps) == 0 {
		errs = append(errs, "no maps specified")
		return errs
	}
	for i, ann := range m.Annotations {
		prefix := fmt.Sprintf("Annotation %d: ", i)
		switch ann.Type {
		case AnnotationLine, AnnotationArrow:
			if len(ann.Vertices) < 2 {
				errs = append(errs, prefix+"line/arrow must have at least 2 points")
			}
		case AnnotationPolygon:
			if len(ann.Vertices) < 3 {
				errs = append(errs, prefix+"polygon must have at least 3 points")
			}
		case AnnotationFix:
			if len(ann.Vertices) != 1 {
				errs = append(errs, prefix+"fix annotation must have exactly 1 vertex")
			}
		case AnnotationPoint:
			if len(ann.Vertices) != 1 {
				errs = append(errs, prefix+"point annotation must have exactly 1 vertex")
			}
		}
	}
	return errs
}

// parseWaypointAnnotation parses climb/descent annotations from a waypoint string.
// Format: /c<altitude> or /d<altitude>
// Example: PUCKY/d16000 means to indicate issuing a descent to 16,000 at PUCKY
func parseWaypointAnnotation(annotationStr string) (WaypointAnnotation, error) {
	var ann WaypointAnnotation
	var haveClimb, haveDescent bool

	// Split by "/" to get individual parts
	parts := strings.Split(annotationStr, "/")

	parseAlt := func(s string) (int, error) {
		alt, err := strconv.Atoi(s)
		if err != nil {
			return 0, err
		}
		if alt < 0 {
			return 0, fmt.Errorf("altitude must be non-negative: %d", alt)
		}
		return alt, nil
	}

	for _, part := range parts {
		if len(part) < 2 {
			return ann, fmt.Errorf("malformed annotation %q (expected c<alt> or d<alt>)", part)
		}

		ty, altStr := part[0], part[1:]
		switch ty {
		case 'c', 'C':
			if haveClimb {
				return ann, fmt.Errorf("duplicate climb annotation")
			}
			alt, err := parseAlt(altStr)
			if err != nil {
				return ann, fmt.Errorf("invalid climb altitude %q: %w", altStr, err)
			}
			ann.ClimbAltitude = alt
			haveClimb = true

		case 'd', 'D':
			if haveDescent {
				return ann, fmt.Errorf("duplicate descent annotation")
			}
			alt, err := parseAlt(altStr)
			if err != nil {
				return ann, fmt.Errorf("invalid descent altitude %q: %w", altStr, err)
			}
			ann.DescentAltitude = alt
			haveDescent = true

		default:
			return ann, fmt.Errorf("unknown annotation type: %c (expected 'c' or 'd')", ty)
		}
	}

	return ann, nil
}

// parseVideoMapContent parses the videomap code block content in key:value format.
// Format:
//
//	file: videomaps/FILE.mappack
//	map: MAP_NAME1
//	map: MAP_NAME2
//	width: 50%
//	extent: LOC LOC
//
//	line: lat,lon, lat,lon, ...
//	label: LABEL LINE 1
//	label: LABEL LINE 2
//
//	arrow: LOC LOC
//	label: ARROW LABEL
//
//	polygon: LOC LOC LOC ...
//	label: POLYGON LABEL
//
//	fix: LOC
//	label: FIX LABEL
//
//	point: LOC
//	label: POINT LABEL
//
// LOC location specifications may be explicit lat/long coordinates,
// waypoint/fix names, or airport identifiers.
func parseVideoMapContent(content string) (*VideoMapBlock, error) {
	docMap := &VideoMapBlock{
		Width: 100, // Default to 100%
	}

	var currentAnnotation *MapAnnotation

	// Helper to parse a location string as lat/long, fix, or airport
	parseLocation := func(locStr string) (math.Point2LL, error) {
		// Try parsing as lat/long first
		if p, err := math.ParseLatLong([]byte(locStr)); err == nil {
			return p, nil
		}

		// Try as waypoint/fix
		if p, ok := db.DB.LookupWaypoint(locStr); ok {
			return p, nil
		}

		// Try as an airport, by either of its ids.
		if ap, ok := db.DB.LookupICAOAirport(av.ICAOAirportCode(locStr)); ok {
			return ap.Location, nil
		}
		if ap, ok := db.DB.LookupFAAAirport(av.FAAAirportCode(locStr)); ok {
			return ap.Location, nil
		}

		return math.Point2LL{}, fmt.Errorf("invalid location %q (not a valid lat/long, fix, or airport)", locStr)
	}

	// Helper to finalize and append current annotation
	flushAnnotation := func() {
		if currentAnnotation == nil {
			return
		}
		if len(currentAnnotation.Vertices) > 0 {
			docMap.Annotations = append(docMap.Annotations, *currentAnnotation)
		}
		currentAnnotation = nil
	}

	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)

		// Skip empty lines
		if line == "" {
			continue
		}

		// Skip config control directives. ProcessConfigSelections strips well-formed
		// ::: if/endif lines before we get here; anything still present (because
		// preprocessing was skipped, or because the directive is malformed) is
		// reported by validateConfigConditionSyntax at the brief level, so we just
		// avoid misparsing them as key: value.
		if strings.HasPrefix(line, ":::") {
			continue
		}

		// Parse key: value
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("malformed line: %q", line)
		}

		key, value := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])

		switch key {
		case "file":
			docMap.File = value

		case "map":
			// Multiple map: lines specify multiple maps
			docMap.Maps = append(docMap.Maps, value)

		case "width":
			// Parse width as percentage (e.g., "50%" or "50")
			widthStr := strings.TrimSuffix(value, "%")
			widthStr = strings.TrimSpace(widthStr)
			width, err := strconv.Atoi(widthStr)
			if err != nil {
				return nil, fmt.Errorf("invalid width value %q: %w", value, err)
			}
			if width < 1 || width > 100 {
				return nil, fmt.Errorf("width %d out of range (must be 1-100)", width)
			}
			docMap.Width = width

		case "extent":
			// Parse two space-separated points
			points := strings.Fields(value)
			if len(points) != 2 {
				return nil, fmt.Errorf("extent must have exactly 2 points separated by space, got %d", len(points))
			}
			pt1, err := parseLocation(points[0])
			if err != nil {
				return nil, fmt.Errorf("invalid extent first point %q: %w", points[0], err)
			}
			pt2, err := parseLocation(points[1])
			if err != nil {
				return nil, fmt.Errorf("invalid extent second point %q: %w", points[1], err)
			}
			docMap.Extent = [2]math.Point2LL{pt1, pt2}

		case "line", "arrow", "polygon":
			flushAnnotation()
			// Start a new LINE / ARROW / POLYGON annotation
			var annotationType AnnotationType
			switch key {
			case "line":
				annotationType = AnnotationLine
			case "arrow":
				annotationType = AnnotationArrow
			case "polygon":
				annotationType = AnnotationPolygon
			}
			currentAnnotation = &MapAnnotation{Type: annotationType}
			// Parse coordinates with optional climb/descent annotations
			// Format: "lat,lon/d16000 lat,lon PUCKY/c18000"
			// strings.Fields tolerates runs of whitespace so a brief author's
			// alignment spaces don't break the videomap.
			for pstr := range strings.FieldsSeq(value) {
				// Split coordinate from annotation
				coordStr, annotationStr, _ := strings.Cut(pstr, "/")

				// Parse the coordinate (supports lat/long, fix, or airport)
				p, err := parseLocation(coordStr)
				if err != nil {
					return nil, err
				}

				// Parse annotation if present
				var annotationPtr *WaypointAnnotation
				if annotationStr != "" {
					annotation, err := parseWaypointAnnotation(annotationStr)
					if err != nil {
						return nil, fmt.Errorf("invalid annotation in %q: %w", pstr, err)
					}
					annotationPtr = &annotation
				}

				// Append as AnnotatedVertex
				currentAnnotation.Vertices = append(currentAnnotation.Vertices, AnnotatedVertex{
					Point:      p,
					Annotation: annotationPtr,
				})
			}

		case "fix":
			flushAnnotation()
			// Start a new FIX annotation
			currentAnnotation = &MapAnnotation{Type: AnnotationFix}
			// Parse and resolve the fix/airport location
			p, err := parseLocation(value)
			if err != nil {
				return nil, fmt.Errorf("fix: %w", err)
			}
			// Store as a single vertex
			currentAnnotation.Vertices = []AnnotatedVertex{{Point: p}}

		case "point":
			flushAnnotation()
			// Start a new POINT annotation
			currentAnnotation = &MapAnnotation{Type: AnnotationPoint}
			// Parse the point location (supports lat/long, fix, or airport)
			p, err := parseLocation(value)
			if err != nil {
				return nil, fmt.Errorf("point: %w", err)
			}
			// Store as a single vertex
			currentAnnotation.Vertices = []AnnotatedVertex{{Point: p}}

		case "airspace":
			flushAnnotation()
			// Append an AIRSPACE annotation directly: labels aren't supported,
			// so there's no reason to keep it open as currentAnnotation. Empty
			// value = user's consolidated positions; otherwise the value names
			// a single TCP.
			ann := MapAnnotation{Type: AnnotationAirspace}
			if value != "" {
				ann.AirspaceTCPs = []string{value}
			}
			docMap.Annotations = append(docMap.Annotations, ann)

		case "label":
			if currentAnnotation == nil {
				return nil, fmt.Errorf("label: with no preceding annotation")
			}
			currentAnnotation.Label = append(currentAnnotation.Label, value)

		default:
			return nil, fmt.Errorf("unknown videomap key %q", key)
		}
	}

	// Don't forget the last annotation
	flushAnnotation()

	return docMap, nil
}

// docMapTransformer transforms code blocks with language "videomap" into DocMapNode.
type docMapTransformer struct {
	videoMapFiles *[]string
}

// Transform implements parser.ASTTransformer.
func (t *docMapTransformer) Transform(node *ast.Document, reader text.Reader, pc parser.Context) {
	source := reader.Source()

	// Two-pass approach: collect nodes first, then transform
	// This is necessary because goldmark's ast.Walk uses NextSibling() for iteration.
	// When ReplaceChild is called, it sets the replaced node's NextSibling to nil,
	// causing the walk to terminate prematurely and skip remaining siblings.
	type videomapBlock struct {
		codeBlock *ast.FencedCodeBlock
		title     string
		lineNum   int
	}
	var blocksToTransform []videomapBlock

	// First pass: collect all videomap code blocks without modifying the AST
	_ = ast.Walk(node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		codeBlock, ok := n.(*ast.FencedCodeBlock)
		if !ok || codeBlock.Info == nil {
			return ast.WalkContinue, nil
		}

		// Check if language is "videomap"
		language := string(codeBlock.Language(source))
		if language != "videomap" {
			return ast.WalkContinue, nil
		}

		// Get line number for error reporting
		var lineNum int
		if codeBlock.Lines().Len() > 0 {
			lineNum = getLineNumber(source, codeBlock.Lines().At(0).Start)
		}

		// Extract the title from the info string (everything after "videomap")
		infoBytes := codeBlock.Info.Value(source)
		info := string(infoBytes)
		title := ""
		if len(info) > len("videomap") {
			title = strings.TrimSpace(info[len("videomap"):])
		}

		blocksToTransform = append(blocksToTransform, videomapBlock{
			codeBlock: codeBlock,
			title:     title,
			lineNum:   lineNum,
		})

		return ast.WalkContinue, nil
	})

	// Second pass: transform all collected blocks
	for _, block := range blocksToTransform {
		// Parse the code block content as key:value format
		content := block.codeBlock.Lines().Value(source)

		errPrefix := fmt.Sprintf("line %d: videomap block %q: ", block.lineNum, block.title)

		docMap, err := parseVideoMapContent(string(content))
		if err != nil {
			// Leave the FencedCodeBlock in place so the broken source still
			// renders; flag the failure inline after it.
			insertErrorsAfter(block.codeBlock, errPrefix+err.Error())
			continue
		}

		if file := docMap.File; file != "" && !slices.Contains(*t.videoMapFiles, file) {
			*t.videoMapFiles = append(*t.videoMapFiles, file)
		}

		// Replace the code block with the DocMapNode
		parent := block.codeBlock.Parent()
		if parent == nil {
			continue
		}
		docMapNode := &DocMapNode{DocMap: docMap, Label: block.title}
		docMapNode.SetBlankPreviousLines(block.codeBlock.HasBlankPreviousLines())
		parent.ReplaceChild(parent, block.codeBlock, docMapNode)

		// Validation errors are reported next to the rendered map.
		validateErrs := docMap.Validate()
		msgs := make([]string, len(validateErrs))
		for i, verr := range validateErrs {
			msgs[i] = errPrefix + verr
		}
		insertErrorsAfter(docMapNode, msgs...)
	}
}

// DocMapNode is a custom AST node representing a VideoMapBlock.
// It's a block-level node that replaces inline link syntax.
type DocMapNode struct {
	ast.BaseBlock
	DocMap *VideoMapBlock
	Label  string
}

func (n *DocMapNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

func (n *DocMapNode) Kind() ast.NodeKind {
	return kindDocMapNode
}

var kindDocMapNode = ast.NewNodeKind("DocMapNode")
