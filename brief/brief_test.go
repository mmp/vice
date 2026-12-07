// brief/brief_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package brief

import (
	"os"
	"strings"
	"testing"

	"github.com/mmp/vice/aviation/db"

	"github.com/yuin/goldmark/ast"
)

func TestMain(m *testing.M) {
	db.InitDB()
	os.Exit(m.Run())
}

func requireContains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("expected %q to contain %q", got, want)
	}
}

func findConfigNodes(root ast.Node) []*ConfigurationsNode {
	var nodes []*ConfigurationsNode
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if cfg, ok := n.(*ConfigurationsNode); ok {
				nodes = append(nodes, cfg)
			}
		}
		return ast.WalkContinue, nil
	})
	return nodes
}

func findDocMapNodes(root ast.Node) []*DocMapNode {
	var nodes []*DocMapNode
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if dm, ok := n.(*DocMapNode); ok {
				nodes = append(nodes, dm)
			}
		}
		return ast.WalkContinue, nil
	})
	return nodes
}

// allErrors returns every error reported by a parse: the preprocessor-level
// list from ParseErrors() plus the inline *ErrorNode messages embedded in the
// AST.
func allErrors(p *ParsedMarkdown) []string {
	errs := append([]string(nil), p.ParseErrors()...)
	_ = ast.Walk(p.AST(), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if en, ok := n.(*ErrorNode); ok {
				errs = append(errs, en.Message)
			}
		}
		return ast.WalkContinue, nil
	})
	return errs
}

func TestParseMarkdownTransformsNodes(t *testing.T) {
	md := strings.Join([]string{
		"```configurations dep",
		"13: Depart 13",
		"22: Depart 22",
		"```",
		"```videomap Sample Map",
		"map: TEST MAP",
		"file: videomaps/test.gob.zst",
		"arrow: N040.00.00.000,W073.00.00.000 N040.01.00.000,W073.01.00.000",
		"```",
	}, "\n")

	parsed := ParseMarkdown([]byte(md), ParseOptions{})
	if errs := allErrors(parsed); len(errs) != 0 {
		t.Fatalf("unexpected parse errors: %v", errs)
	}

	cfgNodes := findConfigNodes(parsed.AST())
	if len(cfgNodes) != 1 {
		t.Fatalf("got %d config nodes, want 1", len(cfgNodes))
	}

	docMaps := findDocMapNodes(parsed.AST())
	if len(docMaps) != 1 {
		t.Fatalf("got %d doc map nodes, want 1", len(docMaps))
	}
	if docMaps[0].Label != "Sample Map" {
		t.Fatalf("doc map label = %q, want %q", docMaps[0].Label, "Sample Map")
	}
	if docMaps[0].DocMap.File != "videomaps/test.gob.zst" {
		t.Fatalf("doc map file = %q", docMaps[0].DocMap.File)
	}
}
