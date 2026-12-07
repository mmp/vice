// brief/configurations_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package brief

import (
	"strings"
	"testing"
)

// matchesAnyTCP reports whether any TCP in tcps matches the given pattern.
// Used to build the MatchesUserTCP callback in tests.
func matchesAnyTCP(tcps []string, pattern string) bool {
	for _, tcp := range tcps {
		if MatchesTCPPattern(tcp, pattern) {
			return true
		}
	}
	return false
}

// selectedConfig builds the SelectedConfig callback used by ParseOptions and
// ProcessConfigSelections from a group -> currently-selected-tag map.
func selectedConfig(selections map[string]string) func(string) string {
	return func(group string) string { return selections[group] }
}

func TestMatchesTCPPattern(t *testing.T) {
	tests := []struct {
		name    string
		tcp     string
		pattern string
		want    bool
	}{
		{name: "exact match", tcp: "2K", pattern: "2K", want: true},
		{name: "exact mismatch", tcp: "2J", pattern: "2K", want: false},
		{name: "prefix wildcard", tcp: "5S", pattern: "5*", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchesTCPPattern(tt.tcp, tt.pattern); got != tt.want {
				t.Fatalf("MatchesTCPPattern(%q, %q) = %v, want %v", tt.tcp, tt.pattern, got, tt.want)
			}
		})
	}
}

func TestProcessConfigSelections(t *testing.T) {
	t.Run("returns input unchanged with no criteria", func(t *testing.T) {
		md := "alpha\n::: if jfk:4\nbeta\n::: endif jfk:4\ngamma"
		if got := ProcessConfigSelections(md, nil, nil, nil); got != md {
			t.Fatalf("unexpected rewrite:\n%s", got)
		}
	})

	t.Run("nested failing outer block suppresses matching inner block", func(t *testing.T) {
		md := strings.Join([]string{
			"start",
			"::: if outer:on",
			"outer",
			"::: if tcp:2*",
			"inner",
			"::: endif tcp:2*",
			"::: endif outer:on",
			"end",
		}, "\n")
		userTCPs := []string{"2J"}
		got := ProcessConfigSelections(md,
			selectedConfig(map[string]string{"other": "value"}),
			nil,
			func(pat string) bool { return matchesAnyTCP(userTCPs, pat) })
		if strings.Contains(got, "outer") || strings.Contains(got, "inner") {
			t.Fatalf("expected nested content to be skipped, got:\n%s", got)
		}
		if got != "start\nend" {
			t.Fatalf("unexpected output:\n%s", got)
		}
	})

	t.Run("tcp pattern matches any covered position", func(t *testing.T) {
		md := strings.Join([]string{
			"::: if tcp:1*",
			"lga",
			"::: endif tcp:1*",
			"::: if tcp:5*",
			"liberty",
			"::: endif tcp:5*",
			"::: if tcp:9*",
			"absent",
			"::: endif tcp:9*",
		}, "\n")
		// Controller signed in as 2G but consolidated owns 1D and 5A — both
		// tcp:1* and tcp:5* must match; tcp:9* must not.
		userTCPs := []string{"2G", "1D", "5A"}
		got := ProcessConfigSelections(md, nil, nil,
			func(pat string) bool { return matchesAnyTCP(userTCPs, pat) })
		requireContains(t, got, "lga")
		requireContains(t, got, "liberty")
		if strings.Contains(got, "absent") {
			t.Fatalf("tcp:9* should not match, got:\n%s", got)
		}
	})

	t.Run("selected configs airport and tcp conditions all participate", func(t *testing.T) {
		md := strings.Join([]string{
			"::: if dep:13",
			"selected",
			"::: endif dep:13",
			"::: if KJFK",
			"airport",
			"::: endif KJFK",
			"::: if tcp:2*",
			"tcp",
			"::: endif tcp:2*",
		}, "\n")
		airports := map[string]bool{"KJFK": true}
		userTCPs := []string{"2A"}
		got := ProcessConfigSelections(md,
			selectedConfig(map[string]string{"dep": "13"}),
			func(icao string) bool { return airports[icao] },
			func(pat string) bool { return matchesAnyTCP(userTCPs, pat) })
		for _, want := range []string{"selected", "airport", "tcp"} {
			requireContains(t, got, want)
		}
	})

	t.Run("mismatched and unclosed blocks inject explicit errors", func(t *testing.T) {
		md := strings.Join([]string{
			"::: if dep:13",
			"content",
			"::: endif dep:22",
			"::: if tcp:2*",
			"tail",
		}, "\n")
		got := ProcessConfigSelections(md,
			selectedConfig(map[string]string{"dep": "13"}), nil, nil)
		requireContains(t, got, `**ERROR: line 3: mismatched endif: expected "dep:13", got "dep:22"**`)
		// dep:13 is still open after the mismatched endif, plus tcp:2* on top.
		requireContains(t, got, `**ERROR: unclosed config block: "dep:13"**`)
		requireContains(t, got, `**ERROR: unclosed config block: "tcp:2*"**`)
	})

	t.Run("mismatched endif does not pop the stack", func(t *testing.T) {
		md := strings.Join([]string{
			"::: if dep:13",
			"first",
			"::: endif dep:22", // mismatched; should not pop dep:13
			"second",           // still inside dep:13 block
			"::: endif dep:13", // properly closes dep:13
			"after",
		}, "\n")
		got := ProcessConfigSelections(md,
			selectedConfig(map[string]string{"dep": "13"}), nil, nil)
		// Mismatched endif is flagged but doesn't cascade — both first and
		// second remain visible because dep:13 stayed active.
		requireContains(t, got, "first")
		requireContains(t, got, "second")
		requireContains(t, got, "after")
		if strings.Contains(got, "unclosed config block") {
			t.Fatalf("did not expect unclosed block error, got:\n%s", got)
		}
	})
}

func TestValidateConfigConditionSyntax(t *testing.T) {
	t.Run("validates syntax and unknown names", func(t *testing.T) {
		md := strings.Join([]string{
			"::: if dep:13",
			"good",
			"::: endif dep:13",
			"::: if UNKNOWN",
			"bad",
			"::: endif UNKNOWN",
			"::: endif stray",
			"::: if ",
		}, "\n")
		errs := validateConfigConditionSyntax(md)
		joined := strings.Join(errs, "\n")
		requireContains(t, joined, `undefined configuration "dep:13"`)
		requireContains(t, joined, `undefined configuration "UNKNOWN"`)
		requireContains(t, joined, `unexpected endif "stray"`)
		requireContains(t, joined, `empty ::: if condition`)
	})

	t.Run("flags unknown ::: directives", func(t *testing.T) {
		md := strings.Join([]string{
			"::: dif foo",
			"content",
			":::bogus",
		}, "\n")
		errs := validateConfigConditionSyntax(md)
		joined := strings.Join(errs, "\n")
		requireContains(t, joined, `line 1: unknown directive "::: dif foo"`)
		requireContains(t, joined, `line 3: unknown directive ":::bogus"`)
	})

	t.Run("permits forward references airports and tcp patterns", func(t *testing.T) {
		md := strings.Join([]string{
			"::: if dep:13,KJFK,tcp:2*",
			"ok",
			"::: endif dep:13,KJFK,tcp:2*",
			"```configurations dep",
			"13: South Flow",
			"```",
		}, "\n")
		if errs := validateConfigConditionSyntax(md); len(errs) != 0 {
			t.Fatalf("expected no errors, got %v", errs)
		}
	})
}

func TestGetInitialConfigSelectionsAndParseMarkdown(t *testing.T) {
	md := strings.Join([]string{
		"# Brief",
		"```configurations dep",
		"13: Depart 13",
		"22: Depart 22",
		"```",
		"```configurations arr",
		"4: Land 4",
		"31: Land 31",
		"```",
		"```configurations tcp",
		"x: bad",
		"```",
		"```configurations oops",
		"broken line",
		"13: valid after broken",
		"```",
	}, "\n")

	selections := GetInitialConfigSelections(md)
	if selections == nil {
		t.Fatal("expected initial selections")
	}
	if got := selections["dep"]; got != "13" {
		t.Fatalf("dep selection = %q, want %q", got, "13")
	}
	if got := selections["arr"]; got != "4" {
		t.Fatalf("arr selection = %q, want %q", got, "4")
	}
	if got := selections["oops"]; got != "13" {
		t.Fatalf("oops selection = %q, want %q", got, "13")
	}

	parsed := ParseMarkdown([]byte(md), ParseOptions{})
	errors := strings.Join(allErrors(parsed), "\n")
	requireContains(t, errors, `configuration group name "tcp" is reserved`)
	requireContains(t, errors, `invalid configuration format "broken line"`)

	nodes := findConfigNodes(parsed.AST())
	if len(nodes) != 3 {
		t.Fatalf("found %d config nodes, want 3", len(nodes))
	}
	if nodes[0].Options[0].Name != "13" {
		t.Fatalf("first dep option = %q", nodes[0].Options[0].Name)
	}
	if nodes[2].Options[0].Name != "13" {
		t.Fatalf("first oops option = %q", nodes[2].Options[0].Name)
	}
}

func TestUnnamedConfigurationsBlockRejected(t *testing.T) {
	md := strings.Join([]string{
		"```configurations",
		"13: Some option",
		"22: Other option",
		"```",
	}, "\n")

	parsed := ParseMarkdown([]byte(md), ParseOptions{})
	errors := strings.Join(allErrors(parsed), "\n")
	requireContains(t, errors, `configurations block requires a group name`)

	if nodes := findConfigNodes(parsed.AST()); len(nodes) != 0 {
		t.Fatalf("expected no config nodes for unnamed block, got %d", len(nodes))
	}
}

func TestDuplicateConfigurationsName(t *testing.T) {
	md := strings.Join([]string{
		"# Section A",
		"```configurations dep",
		"13: First Depart 13",
		"```",
		"# Section B",
		"```configurations dep",
		"22: Second Depart 22",
		"```",
	}, "\n")

	parsed := ParseMarkdown([]byte(md), ParseOptions{})
	errors := strings.Join(allErrors(parsed), "\n")
	requireContains(t, errors, `duplicate configurations block "dep"`)

	nodes := findConfigNodes(parsed.AST())
	if len(nodes) != 1 {
		t.Fatalf("expected only the first duplicate to materialize, got %d nodes", len(nodes))
	}
	if nodes[0].Options[0].Name != "13" {
		t.Fatalf("retained node option = %q, want %q", nodes[0].Options[0].Name, "13")
	}
}
