// swim/xml.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package swim

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// node is an element or attribute path in the messages. Attribute names start
// with "@". Namespace prefixes are left out, since the feeds don't bind them
// consistently, and an element with an xsi:type has the type in its name.
type node struct {
	id       int32
	name     string
	parent   *node
	children map[string]*node

	// What the feed says about the path.
	record, clock, drop, once bool
	key                       int // index into tree.keyNames, or -1

	field *field // set by the encoder once the node has a value
}

func (n *node) path() string {
	if n.parent == nil || n.parent.parent == nil {
		return n.name
	}
	return n.parent.path() + "/" + n.name
}

// tag returns an element's name without the type or name that parse adds to it.
func (n *node) tag() string {
	if i := strings.IndexAny(n.name, ":["); i >= 0 {
		return n.name[:i]
	}
	return n.name
}

type tree struct {
	feed     *Feed
	nodes    []*node
	keyNames []string
}

func newTree(feed *Feed) *tree {
	t := &tree{feed: feed}
	for _, names := range feed.keys {
		for _, n := range names {
			if !slices.Contains(t.keyNames, n) {
				t.keyNames = append(t.keyNames, n)
			}
		}
	}
	t.add(nil, "")
	return t
}

func (t *tree) add(parent *node, name string) *node {
	n := &node{id: int32(len(t.nodes)), name: strings.Clone(name), parent: parent, children: make(map[string]*node)}
	t.nodes = append(t.nodes, n)
	if parent != nil {
		parent.children[n.name] = n
	}
	path := n.path()
	n.record = slices.Contains(t.feed.records, path)
	n.clock = path == t.feed.clock && path != ""
	n.drop = slices.Contains(t.feed.drop, path)
	n.once = slices.Contains(t.feed.once, path)
	n.key = slices.Index(t.keyNames, n.name)
	return n
}

func (t *tree) child(parent *node, name string) *node {
	if n, ok := parent.children[name]; ok {
		return n
	}
	return t.add(parent, name)
}

type eventKind uint8

const (
	startElement eventKind = iota
	endElement
	textValue // the text of the enclosing element, or an attribute
)

type event struct {
	node *node
	text string
	kind eventKind
}

type attribute struct{ name, value string }

// xmlParser turns messages into events. It handles the subset of XML that the
// SWIM feeds use, and is many times faster than encoding/xml, which matters
// with hundreds of gigabytes of messages each day.
type xmlParser struct {
	tree   *tree
	events []event
	attrs  []attribute
}

var errTruncated = errors.New("truncated XML")

// cut returns the part of s before sep and the part after it.
func cut(s, sep string) (string, string, error) {
	before, after, ok := strings.Cut(s, sep)
	if !ok {
		return "", "", errTruncated
	}
	return before, after, nil
}

// parse returns the events of a message. They are valid until the next call.
func (p *xmlParser) parse(s string) ([]event, error) {
	p.events = p.events[:0]
	root := p.tree.nodes[0]
	cur := root
	leaf := false // whether cur has had no child elements
	for {
		text, rest, ok := strings.Cut(s, "<")
		// White space between elements is formatting, but it is the value of
		// an element that holds nothing else.
		inLeaf := leaf && strings.HasPrefix(rest, "/")
		if text != "" && (inLeaf || strings.TrimSpace(text) != "") {
			if cur == root {
				return nil, fmt.Errorf("text %.20q outside of any element", text)
			}
			p.events = append(p.events, event{node: cur, text: unescape(text), kind: textValue})
		}
		if !ok {
			if cur != root {
				return nil, errTruncated
			}
			return p.events, nil
		}

		var err error
		switch {
		case strings.HasPrefix(rest, "?"):
			_, s, err = cut(rest, "?>")
		case strings.HasPrefix(rest, "!--"):
			_, s, err = cut(rest, "-->")
		case strings.HasPrefix(rest, "![CDATA["):
			text, s, err = cut(rest[len("![CDATA["):], "]]>")
			if cur == root {
				return nil, errors.New("CDATA outside of any element")
			}
			p.events = append(p.events, event{node: cur, text: text, kind: textValue})
		case strings.HasPrefix(rest, "/"):
			var name string
			name, s, err = cut(rest[1:], ">")
			if err == nil && (cur == root || cur.tag() != localName(strings.TrimSpace(name))) {
				return nil, fmt.Errorf("mismatched end tag %.40q", name)
			}
			p.events = append(p.events, event{node: cur, kind: endElement})
			cur, leaf = cur.parent, false
		default:
			var closed bool
			cur, s, closed, err = p.startTag(cur, rest)
			leaf = !closed
		}
		if err != nil {
			return nil, err
		}
	}
}

// startTag parses a start tag, after its "<". It returns the element that is
// then current, the rest of the message, and whether the tag closed itself.
func (p *xmlParser) startTag(parent *node, s string) (*node, string, bool, error) {
	i := strings.IndexAny(s, " \t\r\n/>")
	if i <= 0 {
		return nil, "", false, errTruncated
	}
	name := localName(s[:i])
	s = s[i:]

	p.attrs = p.attrs[:0]
	closed := false
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		if strings.HasPrefix(s, ">") {
			s = s[1:]
			break
		} else if strings.HasPrefix(s, "/>") {
			closed = true
			s = s[2:]
			break
		}

		attr, rest, err := cut(s, "=")
		if err != nil {
			return nil, "", false, err
		}
		rest = strings.TrimLeft(rest, " \t\r\n")
		if rest == "" || (rest[0] != '"' && rest[0] != '\'') {
			return nil, "", false, fmt.Errorf("attribute %.40q has no value", attr)
		}
		var value string
		if value, s, err = cut(rest[1:], rest[:1]); err != nil {
			return nil, "", false, err
		}

		attr = strings.TrimSpace(attr)
		prefix, local, qualified := strings.Cut(attr, ":")
		switch {
		case attr == "xmlns" || prefix == "xmlns" || attr == "targetNamespace" || local == "schemaLocation":
		case qualified && local == "type":
			name += ":" + localName(value)
		case name == "nameValue" && attr == "name":
			// The name says what the value is, so it selects the path.
			name += "[" + unescape(value) + "]"
		default:
			p.attrs = append(p.attrs, attribute{name: localName(attr), value: unescape(value)})
		}
	}

	n := p.tree.child(parent, name)
	p.events = append(p.events, event{node: n, kind: startElement})
	for _, a := range p.attrs {
		p.events = append(p.events, event{node: p.attributeNode(n, a.name), text: a.value, kind: textValue})
	}
	if closed {
		p.events = append(p.events, event{node: n, kind: endElement})
		return parent, s, true, nil
	}
	return n, s, false, nil
}

func (p *xmlParser) attributeNode(n *node, name string) *node {
	var buf [64]byte
	b := append(append(buf[:0], '@'), name...)
	if c, ok := n.children[string(b)]; ok {
		return c
	}
	return p.tree.add(n, string(b))
}

func localName(s string) string {
	if _, local, ok := strings.Cut(s, ":"); ok {
		return local
	}
	return s
}

var entityReplacer = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&amp;", "&")

func unescape(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	if !strings.Contains(s, "&#") {
		return entityReplacer.Replace(s)
	}
	var sb strings.Builder
	for {
		before, after, ok := strings.Cut(s, "&#")
		sb.WriteString(entityReplacer.Replace(before))
		if !ok {
			return sb.String()
		}
		num, rest, _ := strings.Cut(after, ";")
		base := 10
		if hex, ok := strings.CutPrefix(num, "x"); ok {
			num, base = hex, 16
		}
		code, err := strconv.ParseUint(num, base, 32)
		if err != nil {
			sb.WriteString("&#")
			s = after
			continue
		}
		sb.WriteRune(rune(code))
		s = rest
	}
}

// splitRecords calls f with the events of each record in a message. The
// events before the first record are common to all of them, and are included
// in each one. The events are valid until f returns.
func (t *tree) splitRecords(events []event, scratch []event, f func([]event)) []event {
	isStart := func(e event) bool { return e.kind == startElement && e.node.record }
	first := slices.IndexFunc(events, isStart)
	if first < 0 || !onlyRecords(events[first:]) {
		f(events)
		return scratch
	}

	scratch = append(scratch[:0], events[:first]...)
	for _, e := range events[first:] {
		if isStart(e) {
			scratch = scratch[:first]
		}
		scratch = append(scratch, e)
		if e.kind == endElement && e.node.record {
			f(scratch)
			scratch = scratch[:first]
		}
	}
	return scratch
}

// onlyRecords reports whether there is nothing but records in the events, and
// the ends of the elements around them.
func onlyRecords(events []event) bool {
	inside := false
	for _, e := range events {
		if e.node.record && e.kind == startElement {
			inside = true
		} else if e.node.record && e.kind == endElement {
			inside = false
		} else if !inside && e.kind != endElement {
			return false
		}
	}
	return true
}
