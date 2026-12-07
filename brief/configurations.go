// brief/configurations.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package brief

import (
	"fmt"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/util"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

///////////////////////////////////////////////////////////////////////////
// Configuration transformer

// configurationTransformer handles parsing of configuration blocks and sections.
type configurationTransformer struct{}

// parseConfigOptions parses configuration options from content in "name: label" format.
// Returns the parsed options and any errors encountered.
func parseConfigOptions(content string) ([]ConfigOption, []string) {
	var options []ConfigOption
	var errors []string
	seen := make(map[string]struct{})

	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			errors = append(errors, fmt.Sprintf("invalid configuration format %q, expected 'name: label'", line))
			continue
		}

		name := strings.TrimSpace(parts[0])
		label := strings.TrimSpace(parts[1])

		if name == "" {
			errors = append(errors, fmt.Sprintf("configuration has empty name: %q", line))
			continue
		}
		if label == "" {
			errors = append(errors, fmt.Sprintf("configuration has empty label: %q", line))
			continue
		}
		if strings.Contains(name, ",") {
			errors = append(errors, fmt.Sprintf("configuration name cannot contain commas: %q", name))
			continue
		}
		// ':' would break the ::: if matching downstream.
		if strings.Contains(name, ":") {
			errors = append(errors, fmt.Sprintf("configuration name cannot contain colons: %q", name))
			continue
		}
		if _, ok := seen[name]; ok {
			errors = append(errors, fmt.Sprintf("duplicate configuration name %q", name))
			continue
		}
		seen[name] = struct{}{}

		options = append(options, ConfigOption{Name: name, Label: label})
	}

	return options, errors
}

func isValidConfigConditionName(name string, definedConfigs map[string]bool) bool {
	if definedConfigs[name] {
		return true
	}

	// Airport codes, by either id. These are evaluated dynamically against
	// the scenario.
	if _, ok := db.DB.LookupICAOAirport(av.ICAOAirportCode(name)); ok {
		return true
	}
	if _, ok := db.DB.LookupFAAAirport(av.FAAAirportCode(name)); ok {
		return true
	}

	// TCP patterns. These are evaluated dynamically against the user's TCP.
	if tcp, ok := strings.CutPrefix(name, "tcp:"); ok {
		if len(tcp) >= 1 && len(tcp) <= 3 {
			return !strings.ContainsFunc(tcp, func(r rune) bool {
				return !((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '*')
			})
		}
	}

	return false
}

// validateConfigConditionSyntax checks raw markdown for malformed ::: if/endif blocks
// and references to unknown configuration names. Returns a list of error messages.
func validateConfigConditionSyntax(markdown string) []string {
	var errs []string
	lines := strings.Split(markdown, "\n")
	definedConfigs := make(map[string]bool)

	var inFence bool
	var fenceInfo string
	var currentConfigGroup string

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(trimmed, "```"); ok {
			if !inFence {
				inFence = true
				fenceInfo = strings.TrimSpace(after)
				currentConfigGroup = ""
				if rest, ok := strings.CutPrefix(fenceInfo, "configurations"); ok {
					currentConfigGroup = strings.TrimSpace(rest)
				}
			} else {
				inFence = false
				fenceInfo = ""
				currentConfigGroup = ""
			}
			continue
		}

		if inFence && currentConfigGroup != "" {
			if trimmed == "" {
				continue
			}
			parts := strings.SplitN(trimmed, ":", 2)
			if len(parts) == 2 {
				name := strings.TrimSpace(parts[0])
				if name != "" {
					definedName := name
					if currentConfigGroup != "" {
						definedName = currentConfigGroup + ":" + name
					}
					definedConfigs[definedName] = true
				}
			}
			continue
		}
	}

	type conditionFrame struct {
		condition string
		lineNum   int
	}
	var stack []conditionFrame

	for lineIdx, line := range lines {
		trimmed := strings.TrimSpace(line)

		if cond, ok := strings.CutPrefix(trimmed, "::: if"); ok {
			cond = strings.TrimSpace(cond)
			if cond == "" {
				errs = append(errs, fmt.Sprintf("line %d: empty ::: if condition", lineIdx+1))
				stack = append(stack, conditionFrame{lineNum: lineIdx + 1})
				continue
			}

			configNames := strings.Split(cond, ",")
			validNames := 0
			for _, name := range configNames {
				name = strings.TrimSpace(name)
				if name == "" {
					continue
				}
				validNames++
				if !isValidConfigConditionName(name, definedConfigs) {
					errs = append(errs, fmt.Sprintf("line %d: config section references undefined configuration %q", lineIdx+1, name))
				}
			}
			if validNames == 0 {
				errs = append(errs, fmt.Sprintf("line %d: empty ::: if condition", lineIdx+1))
			}
			stack = append(stack, conditionFrame{condition: cond, lineNum: lineIdx + 1})
		} else if cond, ok := strings.CutPrefix(trimmed, "::: endif"); ok {
			cond := strings.TrimSpace(cond)
			if len(stack) == 0 {
				errs = append(errs, fmt.Sprintf("line %d: unexpected endif %q with no matching if", lineIdx+1, cond))
				continue
			}

			top := stack[len(stack)-1]
			if top.condition != cond {
				// Mismatched endif: leave the if on the stack so subsequent
				// endifs aren't silently mismatched too.
				errs = append(errs, fmt.Sprintf("line %d: mismatched endif: expected %q, got %q", lineIdx+1, top.condition, cond))
				continue
			}
			stack = stack[:len(stack)-1]
		} else if strings.HasPrefix(trimmed, ":::") {
			errs = append(errs, fmt.Sprintf(`line %d: unknown directive %q (expected "::: if" or "::: endif")`, lineIdx+1, trimmed))
		}
	}

	for _, frame := range stack {
		errs = append(errs, fmt.Sprintf("line %d: unclosed config block: %q", frame.lineNum, frame.condition))
	}
	return errs
}

// Transform implements parser.ASTTransformer.
func (t *configurationTransformer) Transform(node *ast.Document, reader text.Reader, pc parser.Context) {
	source := reader.Source()
	// Two-pass approach for configuration blocks
	// This is necessary because goldmark's ast.Walk uses NextSibling() for iteration.
	// When ReplaceChild is called, it sets the replaced node's NextSibling to nil,
	// causing the walk to terminate prematurely and skip remaining siblings.
	type configBlockToTransform struct {
		codeBlock *ast.FencedCodeBlock
		name      string
		lineNum   int
	}
	var configBlocks []configBlockToTransform

	// First walk, first pass: collect every configurations code block (including
	// malformed ones with an invalid or missing group name) without modifying
	// the AST. Name-validity checks happen in the second pass, where it is safe
	// to insert ErrorNodes adjacent to the offending block.
	_ = ast.Walk(node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		codeBlock, ok := n.(*ast.FencedCodeBlock)
		if !ok || codeBlock.Info == nil {
			return ast.WalkContinue, nil
		}

		// Check if this is a configurations block
		info := string(codeBlock.Info.Value(source))
		configName, ok := strings.CutPrefix(info, "configurations")
		if !ok {
			return ast.WalkContinue, nil
		}
		configName = strings.TrimSpace(configName)

		// Get line number for error reporting
		var lineNum int
		if codeBlock.Lines().Len() > 0 {
			lineNum = getLineNumber(source, codeBlock.Lines().At(0).Start)
		}

		configBlocks = append(configBlocks, configBlockToTransform{
			codeBlock: codeBlock,
			name:      configName,
			lineNum:   lineNum,
		})

		return ast.WalkContinue, nil
	})

	// Second pass: validate + transform each block, attaching ErrorNodes inline.
	seenNames := make(map[string]int) // name -> line of first definition
	for _, block := range configBlocks {
		// Validate that "tcp" is not used as a config group name.
		if block.name == "tcp" {
			insertErrorsAfter(block.codeBlock,
				fmt.Sprintf("line %d: configuration group name \"tcp\" is reserved for TCP-based config blocks", block.lineNum))
			continue
		}

		// Require a non-empty group identifier. Without one the block's option
		// names are not prefixed (e.g. `::: if 13` instead of `::: if dep:13`),
		// and validateConfigConditionSyntax only collects defined names from
		// named blocks — leaving any `::: if` referencing an unnamed block's
		// option to fail as "undefined."
		if block.name == "" {
			insertErrorsAfter(block.codeBlock,
				fmt.Sprintf("line %d: configurations block requires a group name (e.g. ```configurations:dep)", block.lineNum))
			continue
		}

		content := block.codeBlock.Lines().Value(source)
		options, errs := parseConfigOptions(string(content))

		optionErrMsgs := make([]string, len(errs))
		for i, err := range errs {
			optionErrMsgs[i] = fmt.Sprintf("line %d: %s", block.lineNum, err)
		}

		if len(options) == 0 {
			emptyMsg := fmt.Sprintf("line %d: configurations block is empty or has no valid options", block.lineNum)
			insertErrorsAfter(block.codeBlock, append(optionErrMsgs, emptyMsg)...)
			continue
		}

		if firstLine, dup := seenNames[block.name]; dup {
			dupMsg := fmt.Sprintf("line %d: duplicate configurations block %q (first defined at line %d)", block.lineNum, block.name, firstLine)
			insertErrorsAfter(block.codeBlock, append(optionErrMsgs, dupMsg)...)
			continue
		}
		seenNames[block.name] = block.lineNum

		configNode := NewConfigurationsNode(block.name, options)
		parent := block.codeBlock.Parent()
		if parent == nil {
			continue
		}
		configNode.SetBlankPreviousLines(block.codeBlock.HasBlankPreviousLines())
		parent.ReplaceChild(parent, block.codeBlock, configNode)

		// Per-option parse errors are reported next to the rendered radio
		// buttons (some options survived if we got here).
		insertErrorsAfter(configNode, optionErrMsgs...)
	}
}

// GetInitialConfigSelections parses the brief to discover its configurations
// blocks and returns a map from each group name to its default (first) option
// name.
func GetInitialConfigSelections(markdown string) map[string]string {
	if markdown == "" {
		return nil
	}

	parsed := ParseMarkdown([]byte(markdown), ParseOptions{})
	if parsed == nil {
		return nil
	}

	configs := make(map[string]string)
	_ = ast.Walk(parsed.AST(), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if configNode, ok := n.(*ConfigurationsNode); ok {
				if len(configNode.Options) > 0 {
					configs[configNode.Name] = configNode.Options[0].Name
				}
			}
		}
		return ast.WalkContinue, nil
	})

	return configs
}

///////////////////////////////////////////////////////////////////////////
// Text preprocessing for config selection

// MatchesTCPPattern reports whether a controller TCP matches a pattern.
// Patterns may end in '*' for a prefix wildcard ("5*" matches "5A", "5B",
// etc.); otherwise the pattern matches the TCP exactly. Exported so callers
// can implement ParseOptions.MatchesUserTCP with consistent semantics.
func MatchesTCPPattern(tcp, pattern string) bool {
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(tcp, prefix)
	}
	return tcp == pattern
}

// ProcessConfigSelections preprocesses markdown by removing the contents of
// `::: if NAME[,NAME...]` blocks whose condition does not match. Match logic
// (OR across the comma-separated names):
//   - NAME is `group:tag` and `selectedConfig(group) == tag`
//   - NAME is an ICAO code for which `isActiveAirport(NAME)` returns true
//   - NAME is `tcp:PATTERN` and `matchesUserTCP(PATTERN)` returns true
//
// Any callback may be nil; nil treats that branch as a non-match. When all
// callbacks are nil, the input is returned unchanged.
func ProcessConfigSelections(markdown string, selectedConfig func(group string) string,
	isActiveAirport func(string) bool, matchesUserTCP func(string) bool) string {
	if selectedConfig == nil && isActiveAirport == nil && matchesUserTCP == nil {
		return markdown
	}

	lines := strings.Split(markdown, "\n")
	var result []string

	// Config blocks are hierarchical: if an outer block's condition fails,
	// everything inside is skipped, including any nested config blocks.
	// skipDepth tracks how many levels deep we are inside failing blocks; a
	// value of 0 means emission is enabled.
	skipDepth := 0

	// Stack of condition strings from ::: if lines, for validating matching ::: endif
	var condStack []string

	for lineIdx, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Check for config section start: ::: if NAME or ::: if NAME1,NAME2,...
		if trimmed == "::: if" || strings.HasPrefix(trimmed, "::: if ") {
			condText := strings.TrimSpace(strings.TrimPrefix(trimmed, "::: if"))

			condStack = append(condStack, condText)

			if skipDepth > 0 {
				// Already inside a failing block; skip this nested block too
				skipDepth++
				continue
			}

			matches := func(name string) bool {
				if name = strings.TrimSpace(name); name == "" {
					return false
				}
				if pattern, ok := strings.CutPrefix(name, "tcp:"); ok {
					return matchesUserTCP != nil && matchesUserTCP(pattern)
				}
				if group, tag, ok := strings.Cut(name, ":"); ok {
					return selectedConfig != nil && selectedConfig(group) == tag
				}
				return isActiveAirport != nil && isActiveAirport(name)
			}
			if !util.SeqContainsFunc(strings.SplitSeq(condText, ","), matches) {
				skipDepth = 1
			}
			// Don't emit the ::: if line itself
		} else if trimmed == "::: endif" || strings.HasPrefix(trimmed, "::: endif ") {
			endifCond := strings.TrimSpace(strings.TrimPrefix(trimmed, "::: endif"))

			// Validate that the endif matches the innermost open if. On a
			// mismatch, leave the if on the stack and don't change skip/active
			// depth, so subsequent endifs match what the user wrote without
			// cascading errors from a silent pop.
			if len(condStack) == 0 {
				result = append(result, fmt.Sprintf("**ERROR: line %d: unexpected endif %q with no matching if**", lineIdx+1, endifCond))
			} else if top := condStack[len(condStack)-1]; top != endifCond {
				result = append(result, fmt.Sprintf("**ERROR: line %d: mismatched endif: expected %q, got %q**", lineIdx+1, top, endifCond))
			} else {
				condStack = condStack[:len(condStack)-1]
				if skipDepth > 0 {
					skipDepth--
				}
			}
			// Don't emit the ::: endif line itself
		} else if strings.HasPrefix(trimmed, ":::") {
			result = append(result, fmt.Sprintf(`**ERROR: line %d: unknown directive %q (expected "::: if" or "::: endif")**`, lineIdx+1, trimmed))
		} else if skipDepth == 0 {
			result = append(result, line)
		}
	}

	for _, cond := range condStack {
		result = append(result, fmt.Sprintf("**ERROR: unclosed config block: %q**", cond))
	}

	return strings.Join(result, "\n")
}

///////////////////////////////////////////////////////////////////////////
// Configuration nodes

// ConfigOption represents a single configuration option with internal name and display label.
type ConfigOption struct {
	Name  string // Option tag (the part after "group:" in `::: if group:tag`)
	Label string // Display label shown in UI
}

// ConfigurationsNode represents a list of configuration options.
// Rendered as radio buttons. Names must be unique within a brief.
type ConfigurationsNode struct {
	ast.BaseBlock
	Name    string         // Name identifier for this configuration block
	Options []ConfigOption // Configuration options
}

// NewConfigurationsNode creates a new ConfigurationsNode.
func NewConfigurationsNode(name string, options []ConfigOption) *ConfigurationsNode {
	return &ConfigurationsNode{
		Name:    name,
		Options: options,
	}
}

func (n *ConfigurationsNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

func (n *ConfigurationsNode) Kind() ast.NodeKind {
	return kindConfigurationsNode
}

var kindConfigurationsNode = ast.NewNodeKind("ConfigurationsNode")
