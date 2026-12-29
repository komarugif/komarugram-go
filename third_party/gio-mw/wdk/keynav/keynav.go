// SPDX-License-Identifier: Unlicense OR MIT

// Package keynav moves the keyboard's focus over what a window shows with
// the arrows, as Tab does by itself: from a row to the next, scrolling its
// list, from a tab to the one beside it, over the items of a menu and the
// buttons of a dialog.
//
// Gio's window moves the focus with Tab alone on a desktop, and a widget
// does not know where it is in the window. So what can be clicked tells of
// itself as it is laid out (Add), and when an arrow comes, what was drawn is
// read once more by a router of this package's own (probe), which tells
// where each element is.
//
// While a search field or an open menu holds the focus, the elements do not
// take it: a cursor moves over them instead (Keys).
package keynav

import (
	"image"
	"runtime"
	"slices"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
)

// valuesKey is where a frame's Nav is in layout.Context.Values.
const valuesKey = "gio-mw/keynav"

// Nav is the keyboard's navigation of one window. The zero value is ready.
type Nav struct {
	// What the frame laid out, enabled, in the order it was drawn.
	items   []item
	keys    []*Keys
	dialogs []Dialog
	// list and in are of what is being laid out now.
	list *list
	in   *Keys
	over event.Tag // the dialog, by its holder

	// held is what had the focus in the last frame: an element, or what
	// holds it for a dialog or a Keys; heldList is the list it was in.
	held     event.Tag
	heldList event.Tag
	// moved is set when the focus was moved here rather than by Tab.
	moved bool
	// presses counts the presses of Enter since it was last let go: more
	// than one is a key held, which repeats.
	presses    int
	pressesFor event.Tag
	// frame counts the frames; nesting is set as an item opens a menu beside
	// its own by a key, for the cursor to go there.
	frame   int
	nesting bool
	// early are the keys that came for the element the focus goes to before
	// the frame in which it has it: a key held down is faster than frames.
	early []key.Event
	// pending is a move that waits for a list to be laid out further on,
	// steps how many elements on it goes.
	pending pendingMove

	// parked holds the focus while the list it was in is laid out at its
	// other end, parkedAt, where it goes to the last element or the first.
	parked     byte
	parkedAt   event.Tag
	parkedLast bool

	leave   event.Tag // lets go of the focus in the next frame, if it has it
	pressed byte      // the tag of the area over the window that sees presses
	probe   probe
}

type pendingMove struct {
	move  Move
	steps int
	keys  *Keys
}

// Move is where the focus goes.
type Move int

const (
	None Move = iota
	Up
	Down
	Left
	Right
	First
	Last
	PageUp
	PageDown
	Next
	Previous
)

// item is an element that can be clicked, or a field.
type item struct {
	tag   event.Tag
	click *widget.Clickable // nil for a field
	size  image.Point
	list  *list
	keys  *Keys
	// over is the holder of the dialog it is in, nil for none.
	over event.Tag
	// current is set for the row of what is open: Tab comes to it first.
	current bool
}

// list is a list being laid out, in another or in none.
type list struct {
	tag      event.Tag
	scroller Scroller
	axis     layout.Axis
	size     image.Point
	oneStop  bool
	parent   *list
}

// Scroller is what a list does for the focus to come into view.
type Scroller interface {
	// ScrollPixels moves the list by px at once.
	ScrollPixels(px int)
	// Jump puts it at its start, or at its end.
	Jump(end bool)
	// AtStart and AtEnd tell whether it can go no further.
	AtStart() bool
	AtEnd() bool
}

// Layout draws content, a window's, with n as its navigation. It takes the
// keys content leaves, and before content those of a field with rows under
// it: whatever reads the window's events belongs in content.
func Layout(gtx layout.Context, n *Nav, content func(gtx layout.Context)) {
	if gtx.Values == nil {
		gtx.Values = map[string]any{}
	}
	gtx.Values[valuesKey] = n
	n.begin(gtx)
	macro := op.Record(gtx.Ops)
	content(gtx)
	call := macro.Stop()
	call.Add(gtx.Ops)
	n.end(gtx, call)
}

// From is the navigation of the window gtx is of, nil for none.
func From(gtx layout.Context) *Nav {
	n, _ := gtx.Values[valuesKey].(*Nav)
	return n
}

// Add tells of an element of size at the current position, which takes the
// focus and clicks with c, and reports whether the keyboard is on it: it has
// the focus, or the cursor of a Keys. current is for the row of a list whose
// content is open.
func Add(gtx layout.Context, c *widget.Clickable, size image.Point, current bool) bool {
	if !gtx.Enabled() {
		return false
	}
	n := From(gtx)
	if n == nil {
		return gtx.Focused(c)
	}
	n.items = append(n.items, item{tag: c, click: c, size: size, list: n.list, keys: n.in, over: n.over, current: current})
	return On(gtx, c)
}

// On reports whether the keyboard is on the element of c, as Add does, for
// one that is drawn before its size is known.
func On(gtx layout.Context, c *widget.Clickable) bool {
	if !gtx.Enabled() {
		return false
	}
	n := From(gtx)
	return gtx.Focused(c) || n != nil && n.in != nil && n.in.cursor == c && gtx.Focused(n.in.holder)
}

// AddField tells of a text field of size at the current position, which
// takes the focus with tag. The arrows come to it, and are its own there.
func AddField(gtx layout.Context, tag event.Tag, size image.Point) {
	if n := From(gtx); n != nil && gtx.Enabled() {
		n.items = append(n.items, item{tag: tag, size: size, list: n.list, keys: n.in, over: n.over})
	}
}

// List lays out a list's elements, w, as one the arrows scroll. tag is of
// the list alone. oneStop makes Tab leave the list, whose rows are for the
// arrows; otherwise Tab goes over all of them.
func List(gtx layout.Context, tag event.Tag, axis layout.Axis, s Scroller, oneStop bool, w layout.Widget) layout.Dimensions {
	n := From(gtx)
	if n == nil || !gtx.Enabled() {
		return w(gtx)
	}
	l := &list{tag: tag, scroller: s, axis: axis, oneStop: oneStop, parent: n.list}
	n.list = l
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	call := macro.Stop()
	n.list = l.parent
	l.size = dims.Size
	// The list's own area is around its elements: the probe asks it where
	// the list is. It has no filters in the window's router.
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, tag)
	pass.Pop()
	call.Add(gtx.Ops)
	return dims
}

// PlainList is List of a layout.List.
func PlainList(gtx layout.Context, l *layout.List, length int, w layout.ListElement) layout.Dimensions {
	return List(gtx, l, l.Axis, plainScroller{l, length}, false, func(gtx layout.Context) layout.Dimensions {
		return l.Layout(gtx, length, w)
	})
}

type plainScroller struct {
	l      *layout.List
	length int
}

func (s plainScroller) ScrollPixels(px int) { s.l.Position.Offset += px; s.l.Position.BeforeEnd = true }
func (s plainScroller) Jump(end bool)       { Jump(s.l, s.length, end) }
func (s plainScroller) AtStart() bool       { return AtStart(s.l) }
func (s plainScroller) AtEnd() bool         { return AtEnd(s.l) }

// AtStart and AtEnd tell whether l can be scrolled no further, by the
// position it was laid out at.
func AtStart(l *layout.List) bool { return l.Position.First == 0 && l.Position.Offset <= 0 }
func AtEnd(l *layout.List) bool   { return !l.Position.BeforeEnd }

// Jump puts l, of length elements, at its start or its end.
func Jump(l *layout.List, length int, end bool) {
	if !end {
		length = 0
	}
	l.ScrollTo(length)
}

// Dialog is what Enter does in a dialog laid out in this frame.
type Dialog struct {
	// Holder has the focus while nothing in the dialog does.
	Holder event.Tag
	// Main are the buttons of the dialog's main action: Enter clicks the
	// first of them that is laid out and enabled.
	Main []*widget.Clickable
	// Entered is an Enter in a field of the dialog, which left it for Main.
	Entered bool
	// Held takes Enter for held down since before the dialog, until it is
	// let go: for an action that nothing takes back, after a step an Enter
	// may have ended.
	Held bool
}

// Layout lays out w, what the dialog shows. Tab and the arrows go round what
// is in it, and do not leave it for what the window has beside it.
func (d Dialog) Layout(gtx layout.Context, w layout.Widget) layout.Dimensions {
	n := From(gtx)
	if n == nil || !gtx.Enabled() {
		return w(gtx)
	}
	n.dialogs = append(n.dialogs, d)
	outer, list, in := n.over, n.list, n.in
	n.over, n.list, n.in = d.Holder, nil, nil
	dims := w(gtx)
	n.over, n.list, n.in = outer, list, in
	return dims
}

// main is the button Enter clicks in d, nil for none.
func (n *Nav) main(d Dialog) *widget.Clickable {
	for _, c := range d.Main {
		if slices.ContainsFunc(n.items, func(it item) bool { return it.click == c }) {
			return c
		}
	}
	return nil
}

// begin starts a frame. It takes the arrows of a field that has a list
// under it before the field does.
func (n *Nav) begin(gtx layout.Context) {
	if n.leave != nil && gtx.Focused(n.leave) {
		gtx.Execute(key.FocusCmd{})
	}
	n.leave = nil
	if k := n.activeKeys(gtx); k != nil {
		n.readKeys(gtx, k)
	}
	n.frame++
	n.items = n.items[:0]
	n.keys = n.keys[:0]
	n.dialogs = n.dialogs[:0]
	n.list, n.in, n.over = nil, nil, nil
}

// activeKeys is the Keys the keyboard is with, of those laid out: the one
// drawn last.
func (n *Nav) activeKeys(gtx layout.Context) *Keys {
	for i := len(n.keys) - 1; i >= 0; i-- {
		if k := n.keys[i]; k.holder != nil && gtx.Focused(k.holder) {
			return k
		}
	}
	return nil
}

func (n *Nav) end(gtx layout.Context, call op.CallOp) {
	if !gtx.Enabled() {
		return
	}
	defer n.watchPresses(gtx)
	n.probe.stale = true
	n.probe.call = call
	for _, d := range n.dialogs {
		if c := n.main(d); d.Entered && c != nil {
			n.click(gtx, c)
		}
	}

	if k := n.activeKeys(gtx); k != nil {
		n.hold(k.holder, nil)
		n.readKeys(gtx, k)
		n.applyKeys(gtx, k)
		return
	}
	if at := n.focused(gtx); at != nil {
		n.enter(gtx, at)
		return
	}
	if gtx.Focused(&n.parked) {
		n.unpark(gtx)
		return
	}
	for i := len(n.dialogs) - 1; i >= 0; i-- {
		d := n.dialogs[i]
		if gtx.Focused(d.Holder) {
			n.atDialog(gtx, d)
			return
		}
	}
	n.hold(nil, nil)
	if !gtx.Focused(nil) {
		return
	}
	// Nothing has the focus: an arrow starts at the main list.
	if m, _ := n.read(gtx, moveFilters(nil, false)); m == Up || m == Down {
		if to := n.entry(gtx); to != nil {
			n.focus(gtx, to)
		}
	}
}

// hold notes what has the focus in this frame.
func (n *Nav) hold(tag, list event.Tag) {
	if tag != n.pressesFor {
		n.presses, n.pressesFor = 0, tag
	}
	if tag != n.held {
		n.pending = pendingMove{}
		n.early = n.early[:0]
	}
	n.held, n.heldList = tag, list
	n.moved = false
}

// focused is the element with the focus, nil for none.
func (n *Nav) focused(gtx layout.Context) *item {
	for i := range n.items {
		if gtx.Focused(n.items[i].tag) {
			return &n.items[i]
		}
	}
	return nil
}

// enter handles the keys of the element with the focus.
func (n *Nav) enter(gtx layout.Context, at *item) {
	var in event.Tag
	if at.list != nil {
		in = at.list.tag
	}
	came := at.list != nil && at.list.oneStop && n.heldList != in && !n.moved && n.held != at.tag
	n.hold(at.tag, in)
	if at.click == nil {
		// A field has keys of its own, but for the one that leaves it.
		if at.over != nil {
			if m, _ := n.read(gtx, tabFilters(at.tag)); m != None {
				if to := n.beside(at, nil, m == Next); to != nil {
					n.focus(gtx, to)
				}
			}
		}
		return
	}
	if came && runtime.GOOS != "js" && n.atEdge(at) {
		// Tab came into a list of one stop: to the row of what is open. A
		// screen reader of a browser gives the focus to the row it reads.
		for i := range n.items {
			if it := &n.items[i]; it.current && it.list == at.list && it.tag != at.tag {
				n.focus(gtx, it)
				return
			}
		}
	}
	oneStop := at.list != nil && at.list.oneStop
	filters := moveFilters(at.tag, oneStop || at.over != nil)
	filters = append(filters, key.Filter{Focus: at.tag, Name: key.NameEscape}, key.Filter{Focus: at.tag, Name: key.NameEnter})
	for {
		m, e := n.read(gtx, filters)
		if m == None && e.Name == "" {
			break
		}
		switch {
		case e.Name == key.NameEscape:
			if e.State == key.Press {
				// Back to whatever holds the keyboard when nobody else does.
				gtx.Execute(key.FocusCmd{})
				return
			}
		case e.Name == key.NameEnter:
			if n.entered(e) {
				n.click(gtx, at.click)
			}
		case m == Next || m == Previous:
			to := n.beside(at, nil, m == Next)
			if oneStop {
				to = n.beyond(at, m == Next)
			}
			if to != nil {
				n.focus(gtx, to)
				return
			}
		case m != None:
			n.pending = pendingMove{move: m, steps: 1}
			n.advance(gtx, at, nil)
			return
		}
	}
	if n.pending.move != None {
		n.advance(gtx, at, nil)
	}
}

// atEdge reports whether at is the first element of its list in view, or the
// last: what Tab comes to from before the list, and from after it, the window
// having scrolled it into view.
func (n *Nav) atEdge(at *item) bool {
	var first, last *item
	for _, it := range n.ordered() {
		if it.list == at.list && (it.tag == at.tag || n.inView(it, nil)) {
			if first == nil {
				first = it
			}
			last = it
		}
	}
	return first != nil && (first.tag == at.tag || last.tag == at.tag)
}

// atDialog handles the keys of a dialog in which nothing has the focus.
func (n *Nav) atDialog(gtx layout.Context, d Dialog) {
	gained := n.held != d.Holder
	n.hold(d.Holder, nil)
	if gained && d.Held {
		n.presses = 2
	}
	filters := moveFilters(d.Holder, true)
	first, last := n.ends(d.Holder)
	filters = append(filters, key.Filter{Focus: d.Holder, Name: key.NameReturn}, key.Filter{Focus: d.Holder, Name: key.NameEnter})
	for {
		m, e := n.read(gtx, filters)
		switch {
		case m == None && e.Name == "":
			return
		case e.Name == key.NameReturn || e.Name == key.NameEnter:
			if c := n.main(d); n.entered(e) && c != nil {
				n.click(gtx, c)
			}
		case first == nil:
		case m == Down || m == Right || m == First || m == Next:
			n.focus(gtx, first)
			return
		case m == Up || m == Left || m == Last || m == Previous:
			n.focus(gtx, last)
			return
		}
	}
}

// ends are the first and the last element of the dialog of holder, nil when
// it has none.
func (n *Nav) ends(holder event.Tag) (first, last *item) {
	for _, it := range n.items {
		if it.over != holder {
			continue
		}
		for _, it := range n.ordered() {
			if it.over == holder {
				if first == nil {
					first = it
				}
				last = it
			}
		}
		break
	}
	return first, last
}

// click clicks c. It is done after c was laid out: laying it out drops the
// clicks its owner has not asked for.
func (n *Nav) click(gtx layout.Context, c *widget.Clickable) {
	c.Click()
	gtx.Execute(op.InvalidateCmd{})
}

// entered takes a press or a release of Enter, and reports whether it is a
// click: Enter let go after it was pressed here, once. Enter held down
// repeats its presses, and may be held since what it opened was not there.
func (n *Nav) entered(e key.Event) bool {
	if e.State == key.Press {
		n.presses++
		return false
	}
	once := n.presses == 1
	n.presses = 0
	return once
}

// focus gives to the focus and brings it into view.
func (n *Nav) focus(gtx layout.Context, to *item) {
	gtx.Execute(key.FocusCmd{Tag: to.tag})
	if to.click != nil {
		// Its filters are there as soon as it has the focus: the router
		// drops a key nobody has asked for.
		n.early = n.early[:0]
		for {
			ev, ok := gtx.Event(moveFilters(to.tag, false)...)
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				n.early = append(n.early, e)
			}
		}
	}
	n.reveal(to)
	n.held, n.heldList, n.moved = to.tag, nil, true
	if to.list != nil {
		n.heldList = to.list.tag
	}
	gtx.Execute(op.InvalidateCmd{})
}

// park keeps the focus while l is laid out at its end or its start.
func (n *Nav) park(gtx layout.Context, l *list, last bool) {
	n.parkedAt, n.parkedLast = l.tag, last
	drain(gtx.Source, key.FocusFilter{Target: &n.parked})
	focusTarget(gtx, &n.parked)
	gtx.Execute(key.FocusCmd{Tag: &n.parked})
	gtx.Execute(op.InvalidateCmd{})
}

// focusTarget makes tag one that can have the focus, and nothing else: in an
// area of no size, as without one it is of all the area around, and takes
// the presses that are for what lies there.
func focusTarget(gtx layout.Context, tag event.Tag) {
	defer clip.Rect{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
}

func (n *Nav) unpark(gtx layout.Context) {
	for i := range n.items {
		for l := n.items[i].list; l != nil; l = l.parent {
			if l.tag != n.parkedAt {
				continue
			}
			if to := n.firstIn(l, nil, n.items[i].over, n.parkedLast); to != nil {
				n.focus(gtx, to)
				return
			}
		}
	}
	gtx.Execute(key.FocusCmd{})
}

// beyond is the element after the list at is in, or before it, coming round
// at the ends, for Tab to leave the list.
func (n *Nav) beyond(at *item, forward bool) *item {
	all := slices.DeleteFunc(slices.Clone(n.ordered()), func(it *item) bool { return it.over != at.over })
	index := slices.IndexFunc(all, func(it *item) bool { return it.tag == at.tag })
	if index < 0 {
		return nil
	}
	step := 1
	if !forward {
		step = len(all) - 1
	}
	for range all {
		index = (index + step) % len(all)
		if !all[index].within(at.list) {
			return all[index]
		}
	}
	return nil
}

// within reports whether the element is in l, or in a list in it.
func (it *item) within(l *list) bool {
	for in := it.list; in != nil; in = in.parent {
		if in == l {
			return true
		}
	}
	return l == nil
}

// entry is where the arrows start when nothing has the focus: the row of
// what is open in a list of one stop, or the first element in view of the
// largest list.
func (n *Nav) entry(gtx layout.Context) *item {
	var main *list
	area := func(l *list) int { return l.size.X * l.size.Y }
	for i := range n.items {
		it := &n.items[i]
		for l := it.list; l != nil; l = l.parent {
			if l.axis != layout.Vertical {
				continue
			}
			if l.oneStop && it.current {
				return it
			}
			if main == nil || l.oneStop && !main.oneStop || l.oneStop == main.oneStop && area(l) > area(main) {
				main = l
			}
		}
	}
	// Its own rows before those of a strip in it, as the stories over the
	// chats.
	for _, it := range n.ordered() {
		if main != nil && it.list == main && it.over == nil && n.inView(it, nil) {
			return it
		}
	}
	return n.firstIn(main, nil, nil, false)
}

// watchPresses lets go of the focus when the pointer is pressed anywhere,
// so that the element Tab came to does not keep the keyboard, and its mark,
// from what is clicked.
func (n *Nav) watchPresses(gtx layout.Context) {
	at := n.focused(gtx)
	if at == nil || at.click == nil {
		return
	}
	for {
		_, ok := gtx.Event(pointer.Filter{Target: &n.pressed, Kinds: pointer.Press})
		if !ok {
			break
		}
		// In the next frame: what was pressed may have taken the focus in
		// this one, which is told only then.
		n.leave = at.tag
		gtx.Execute(op.InvalidateCmd{})
	}
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, &n.pressed)
	pass.Pop()
	area.Pop()
}

// read takes the next key of filters: the move it asks for, and the event,
// whose name is empty when there is none.
func (n *Nav) read(gtx layout.Context, filters []event.Filter) (Move, key.Event) {
	if len(n.early) > 0 {
		e := n.early[0]
		n.early = n.early[1:]
		return moveOf(e), e
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return None, key.Event{}
		}
		e, ok := ev.(key.Event)
		if !ok {
			continue
		}
		switch e.Name {
		case key.NameReturn, key.NameEnter, key.NameSpace, key.NameEscape:
			return None, e
		}
		if e.State == key.Press {
			return moveOf(e), e
		}
	}
}

func moveFilters(focus event.Tag, tab bool) []event.Filter {
	names := []key.Name{key.NameUpArrow, key.NameDownArrow, key.NameLeftArrow, key.NameRightArrow}
	if focus != nil {
		names = append(names, key.NameHome, key.NameEnd, key.NamePageUp, key.NamePageDown)
	}
	filters := make([]event.Filter, 0, len(names)+3)
	for _, name := range names {
		filters = append(filters, key.Filter{Focus: focus, Name: name})
	}
	if tab {
		filters = append(filters, tabFilters(focus)...)
	}
	return filters
}

func tabFilters(focus event.Tag) []event.Filter {
	return []event.Filter{key.Filter{Focus: focus, Name: key.NameTab, Optional: key.ModShift}}
}

func moveOf(e key.Event) Move {
	switch e.Name {
	case key.NameUpArrow:
		return Up
	case key.NameDownArrow:
		return Down
	case key.NameLeftArrow:
		return Left
	case key.NameRightArrow:
		return Right
	case key.NameHome:
		return First
	case key.NameEnd:
		return Last
	case key.NamePageUp:
		return PageUp
	case key.NamePageDown:
		return PageDown
	case key.NameTab:
		if e.Modifiers.Contain(key.ModShift) {
			return Previous
		}
		return Next
	}
	return None
}
