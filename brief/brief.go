// brief/brief.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package brief

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	goldmarkutil "github.com/yuin/goldmark/util"
)

///////////////////////////////////////////////////////////////////////////
// Goldmark extension for parsing VideoMapBlock in markdown

// getLineNumber converts a byte offset in source to a line number (1-indexed).
func getLineNumber(source []byte, offset int) int {
	return 1 + bytes.Count(source[:min(offset, len(source))], []byte{'\n'})
}

// DocMapExtension is a goldmark extension that transforms links with
// VideoMapBlock targets into custom AST nodes.
type DocMapExtension struct {
	videoMapFiles []string
}

// NewDocMapExtension creates a new DocMapExtension.
func NewDocMapExtension() *DocMapExtension {
	return &DocMapExtension{}
}

// Extend implements goldmark.Extender.
func (e *DocMapExtension) Extend(m goldmark.Markdown) {
	docMapTransformer := &docMapTransformer{videoMapFiles: &e.videoMapFiles}
	captionTransformer := &tableCaptionTransformer{}
	configTransformer := &configurationTransformer{}

	m.Parser().AddOptions(
		parser.WithASTTransformers(
			goldmarkutil.Prioritized(docMapTransformer, 100),
			goldmarkutil.Prioritized(configTransformer, 99),
			goldmarkutil.Prioritized(captionTransformer, 98),
		),
	)
}

///////////////////////////////////////////////////////////////////////////
// Table caption support

// TableCaption represents a caption for a table.
type TableCaption struct {
	ast.BaseBlock
	Caption string
}

func (n *TableCaption) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

func (n *TableCaption) Kind() ast.NodeKind {
	return kindTableCaption
}

var kindTableCaption = ast.NewNodeKind("TableCaption")

///////////////////////////////////////////////////////////////////////////
// Inline parse-error node

// ErrorNode carries a parse-time error message that is inserted into the AST
// at the point of discovery so it can be rendered inline next to the offending
// block instead of in a separate top-of-document list.
type ErrorNode struct {
	ast.BaseBlock
	Message string
}

func (n *ErrorNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

func (n *ErrorNode) Kind() ast.NodeKind {
	return kindErrorNode
}

var kindErrorNode = ast.NewNodeKind("ErrorNode")

// insertErrorsAfter inserts one ErrorNode per message as successive siblings
// after anchor, preserving message order. Returns the last node inserted (or
// anchor if msgs is empty), suitable for chaining further insertions.
func insertErrorsAfter(anchor ast.Node, msgs ...string) ast.Node {
	parent := anchor.Parent()
	if parent == nil {
		return anchor
	}
	for _, m := range msgs {
		errNode := &ErrorNode{Message: m}
		parent.InsertAfter(parent, anchor, errNode)
		anchor = errNode
	}
	return anchor
}

// tableCaptionTransformer finds paragraphs starting with ": " that immediately
// follow tables and converts them to TableCaption nodes.
type tableCaptionTransformer struct{}

// Transform implements parser.ASTTransformer.
func (t *tableCaptionTransformer) Transform(node *ast.Document, reader text.Reader, pc parser.Context) {
	// Two-pass approach: collect nodes first, then transform
	// This is necessary because goldmark's ast.Walk uses NextSibling() for iteration.
	// When ReplaceChild is called, it sets the replaced node's NextSibling to nil,
	// causing the walk to terminate prematurely and skip remaining siblings.
	type captionToTransform struct {
		para        *ast.Paragraph
		captionText string
	}
	var captionsToTransform []captionToTransform

	// First pass: collect all caption paragraphs without modifying the AST
	_ = ast.Walk(node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		// Look for table nodes
		if table, ok := n.(*extast.Table); ok {
			// Check if the next sibling is a paragraph
			nextSibling := table.NextSibling()
			if para, ok := nextSibling.(*ast.Paragraph); ok {
				// Extract paragraph text
				var text strings.Builder
				for child := para.FirstChild(); child != nil; child = child.NextSibling() {
					if textNode, ok := child.(*ast.Text); ok {
						text.Write(textNode.Segment.Value(reader.Source()))
					}
				}

				if captionText, ok := strings.CutPrefix(text.String(), ": "); ok {
					captionsToTransform = append(captionsToTransform, captionToTransform{
						para:        para,
						captionText: strings.TrimSpace(captionText),
					})
				}
			}
		}

		return ast.WalkContinue, nil
	})

	// Second pass: transform all collected captions
	for _, ct := range captionsToTransform {
		parent := ct.para.Parent()
		parent.ReplaceChild(parent, ct.para, &TableCaption{Caption: ct.captionText})
	}
}

///////////////////////////////////////////////////////////////////////////
// Cached Parsed Markdown

// ParsedMarkdown holds a parsed markdown AST and any errors collected
// during parsing and validation.
type ParsedMarkdown struct {
	source        []byte
	ast           ast.Node
	parseErrors   []string
	videoMapFiles []string
}

// ParseOptions configures the validation and filtering passes ParseMarkdown
// runs. Every field is optional; a nil callback disables the corresponding
// check or match. Selection state, airport activity, and TCP coverage are all
// supplied as caller-defined callbacks so the brief package never needs to
// know how the client tracks them.
type ParseOptions struct {
	// SelectedConfig returns the currently-selected option tag for the given
	// configurations group (e.g. "13" for group "dep"). An empty return value
	// means no option is selected, which never matches a `::: if dep:tag`
	// condition. nil treats no group as selected.
	SelectedConfig func(group string) string

	// IsActiveAirport reports whether the given ICAO is an airport with
	// non-VFR traffic in the current scenario. Used to match `::: if KJFK`
	// blocks. nil treats no airports as active.
	IsActiveAirport func(icao string) bool

	// MatchesUserTCP reports whether any TCP the user covers matches the
	// supplied pattern (e.g. "1*", "2A"). Used to match `::: if tcp:1*`
	// blocks. nil treats no patterns as matching.
	MatchesUserTCP func(tcpPattern string) bool
}

// ParseMarkdown parses markdown content, runs the line-based ::: if/endif
// preprocessor with the supplied selection state, and parses the result with
// goldmark. Block-scoped errors are embedded as *ErrorNode siblings of the
// offending block in the returned AST so they can be rendered inline.
// Preprocessor-level errors (those produced before goldmark sees the source,
// where no AST node exists yet) are returned by ParseErrors().
func ParseMarkdown(content []byte, o ParseOptions) *ParsedMarkdown {
	var parseErrors []string

	// Config condition syntax (independent of goldmark). Validate on the raw
	// content before preprocessing strips lines.
	parseErrors = append(parseErrors, validateConfigConditionSyntax(string(content))...)

	// Preprocess based on selections.
	content = []byte(ProcessConfigSelections(string(content), o.SelectedConfig, o.IsActiveAirport, o.MatchesUserTCP))

	ext := NewDocMapExtension()
	md := goldmark.New(goldmark.WithExtensions(ext, extension.Table))
	parsed := md.Parser().Parse(text.NewReader(content))

	// Walk the parsed AST to flag any fenced code blocks that aren't `videomap`
	// or `configurations`. Successful matches were already replaced by custom
	// AST nodes upstream; an offending FencedCodeBlock here gets an ErrorNode
	// inserted next to it so the user sees the warning inline.
	type unknownBlock struct {
		cb       *ast.FencedCodeBlock
		language string
		line     int
	}
	var unknownBlocks []unknownBlock
	_ = ast.Walk(parsed, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		cb, ok := n.(*ast.FencedCodeBlock)
		if !ok {
			return ast.WalkContinue, nil
		}
		language := string(cb.Language(content))
		if language == "videomap" || language == "configurations" {
			return ast.WalkContinue, nil
		}
		var line int
		if cb.Lines().Len() > 0 {
			line = getLineNumber(content, cb.Lines().At(0).Start)
		}
		unknownBlocks = append(unknownBlocks, unknownBlock{cb: cb, language: language, line: line})
		return ast.WalkContinue, nil
	})
	for _, ub := range unknownBlocks {
		insertErrorsAfter(ub.cb,
			fmt.Sprintf(`line %d: unknown fenced code block %q (expected "videomap" or "configurations")`,
				ub.line, ub.language))
	}

	return &ParsedMarkdown{
		source:        content,
		ast:           parsed,
		parseErrors:   parseErrors,
		videoMapFiles: ext.videoMapFiles,
	}
}

// Source returns the (possibly preprocessed) markdown content the AST was
// built from.
func (p *ParsedMarkdown) Source() []byte {
	return p.source
}

// AST returns the parsed AST.
func (p *ParsedMarkdown) AST() ast.Node {
	return p.ast
}

// ParseErrors returns preprocessor-level errors that have no AST representation
// (malformed ::: if/endif structure, undefined config references, etc.).
// Block-scoped errors are embedded in the AST as *ErrorNode siblings of the
// offending block; walk the AST to surface those.
func (p *ParsedMarkdown) ParseErrors() []string {
	return p.parseErrors
}

// VideoMapFiles returns the distinct video map file paths referenced by
// videomap blocks in the (selection-filtered) brief, in source order.
func (p *ParsedMarkdown) VideoMapFiles() []string {
	return p.videoMapFiles
}
