// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
)

// semanticTree is the semantic tree a router built of its last frame:
// what a screen reader is given, and what the tests find controls by.
// Only what hangs from the root counts: a node the walk from the root
// does not reach is not in the tree a reader sees, whatever the
// router's flat list holds.
type semanticTree struct {
	root input.SemanticNode
}

// semanticsOf is the tree of the frame r saw last.
func semanticsOf(r *input.Router) semanticTree {
	return semanticTree{root: r.AppendSemantics(nil)[0]}
}

// walk visits every node from the root, a parent before its children,
// in the order they were drawn.
func (s semanticTree) walk(visit func(n input.SemanticNode, depth int)) {
	var walk func(n input.SemanticNode, depth int)
	walk = func(n input.SemanticNode, depth int) {
		visit(n, depth)
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(s.root, 0)
}

// labeled is every node labeled or described by text, of any class, in
// the order drawn. Text drawn by a label is told by a node of its own,
// besides the control around it.
func (s semanticTree) labeled(text string) []input.SemanticNode {
	var found []input.SemanticNode
	s.walk(func(n input.SemanticNode, _ int) {
		if n.Desc.Label == text || n.Desc.Description == text {
			found = append(found, n)
		}
	})
	return found
}

// controls is every node of class labeled or described by text, in the
// order drawn.
func (s semanticTree) controls(class semantic.ClassOp, text string) []input.SemanticNode {
	var found []input.SemanticNode
	for _, n := range s.labeled(text) {
		if n.Desc.Class == class {
			found = append(found, n)
		}
	}
	return found
}

// control is the first enabled node of class labeled or described by
// text, the one a reader would act on, and fails the test, with the
// tree, when there is none. What a dialog covers is disabled under it.
func (s semanticTree) control(t testing.TB, class semantic.ClassOp, text string) input.SemanticNode {
	t.Helper()
	for _, n := range s.controls(class, text) {
		if !n.Desc.Disabled {
			return n
		}
	}
	t.Fatalf("no enabled %v labeled %q in the semantic tree:\n%s", class, text, s)
	return input.SemanticNode{}
}

// node is the first node labeled or described by text, of any class, and
// fails the test, with the tree, when there is none.
func (s semanticTree) node(t testing.TB, text string) input.SemanticNode {
	t.Helper()
	found := s.labeled(text)
	if len(found) == 0 {
		t.Fatalf("nothing labeled %q in the semantic tree:\n%s", text, s)
	}
	return found[0]
}

// String is the tree as text, a node a line, indented by its depth: its
// class, label, description, state, gestures and bounds.
func (s semanticTree) String() string {
	var b strings.Builder
	s.walk(func(n input.SemanticNode, depth int) {
		d := n.Desc
		fmt.Fprintf(&b, "%s%v %q", strings.Repeat("  ", depth), d.Class, d.Label)
		if d.Description != "" {
			fmt.Fprintf(&b, " desc=%q", d.Description)
		}
		if d.Selected {
			b.WriteString(" selected")
		}
		if d.Disabled {
			b.WriteString(" disabled")
		}
		if d.Gestures != 0 {
			fmt.Fprintf(&b, " [%v]", d.Gestures)
		}
		fmt.Fprintf(&b, " %v\n", d.Bounds)
	})
	return b.String()
}

// semanticWant is a control a screen must tell a reader of: its class and
// its label (or description), and whether it takes clicks.
type semanticWant struct {
	class semantic.ClassOp
	label string
}

// requireSemantics fails the test, with the tree, for each control of
// want the tree lacks, and for each that does not take a click.
func requireSemantics(t testing.TB, s semanticTree, want ...semanticWant) {
	t.Helper()
	missing := false
	for _, w := range want {
		found := s.controls(w.class, w.label)
		clickable := false
		for _, n := range found {
			clickable = clickable || n.Desc.Gestures&input.ClickGesture != 0
		}
		switch {
		case len(found) == 0:
			t.Errorf("no %v labeled %q", w.class, w.label)
			missing = true
		case !clickable:
			t.Errorf("the %v labeled %q takes no click", w.class, w.label)
			missing = true
		}
	}
	if missing {
		t.Logf("the semantic tree:\n%s", s)
	}
}

// center is the middle of a node's bounds, where a click on it lands.
func center(b image.Rectangle) f32.Point {
	return layout.FPt(b.Min.Add(b.Size().Div(2)))
}

// queueClick queues a press and a release of the primary button at at.
// The events are taken by the frames drawn after.
func queueClick(r *input.Router, at f32.Point) {
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
}

// unnamed lists, a line each, the enabled nodes that take a gesture but
// tell no class or no name, and the controls without a name: what a
// reader meets as "button" or nothing at all. Each line ends with the
// texts drawn inside the node, to tell which element it is.
func (s semanticTree) unnamed() string {
	var texts []input.SemanticNode
	s.walk(func(n input.SemanticNode, _ int) {
		if n.Desc.Class == semantic.Unknown && n.Desc.Label != "" && n.Desc.Gestures == 0 {
			texts = append(texts, n)
		}
	})
	inside := func(r image.Rectangle) string {
		var out []string
		for _, n := range texts {
			if n.Desc.Bounds.Min.In(r) && len(out) < 3 {
				out = append(out, n.Desc.Label)
			}
		}
		return strings.Join(out, " | ")
	}
	var b strings.Builder
	s.walk(func(n input.SemanticNode, _ int) {
		d := n.Desc
		named := d.Label != "" || d.Description != ""
		if d.Disabled || (named && d.Class != semantic.Unknown) || (d.Gestures == 0 && d.Class == semantic.Unknown) {
			return
		}
		fmt.Fprintf(&b, "%v %q [%v] %v ~ %s\n", d.Class, d.Label, d.Gestures, d.Bounds, inside(d.Bounds))
	})
	return b.String()
}
