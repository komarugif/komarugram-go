// SPDX-License-Identifier: Unlicense OR MIT

package keynav

import (
	"slices"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
)

// Keys is a cursor the arrows move over elements that do not take the
// focus: the items of an open menu, or the rows found by a search field,
// where typing goes on. Its owner keeps it with the menu or the field.
type Keys struct {
	// Nested tells the items of a menu that open another beside it, which
	// the right arrow clicks; Back closes a menu that is one, for the left
	// arrow, and reports whether it did. Both may be nil.
	Nested func(c *widget.Clickable) bool
	Back   func() bool

	holder event.Tag
	menu   bool
	cursor *widget.Clickable
	// laid tells that the cursor's element was laid out in the last frame.
	laid bool
	// text is the field's when the cursor was put there: with another, the
	// rows are others.
	text  string
	frame int
	// first puts the cursor on the first element once there is one.
	first bool
	moves []Move
	click bool
	// submitted is Enter with the cursor nowhere, for the field's owner.
	submitted bool
}

// Field lays out w, the rows field searches. Up and Down move the cursor
// over them while field has the focus.
func (k *Keys) Field(gtx layout.Context, field *widget.Editor, w layout.Widget) layout.Dimensions {
	if text := field.Text(); text != k.text {
		k.text, k.cursor, k.laid = text, nil, false
	}
	k.holder, k.menu = field, false
	return k.layout(gtx, w)
}

// Menu lays out w, the items of an open menu, which has the keyboard while
// it is open: holder, which the menu gave the focus, or nil for k to take it
// itself. A menu that closes is not laid out with it.
func (k *Keys) Menu(gtx layout.Context, holder event.Tag, w layout.Widget) layout.Dimensions {
	n := From(gtx)
	if n == nil || !gtx.Enabled() {
		return w(gtx)
	}
	opened := k.frame != n.frame && k.frame != n.frame-1
	if opened {
		k.cursor, k.laid = nil, false
		k.first = n.nesting
		n.nesting = false
	}
	k.menu = true
	if k.holder = holder; holder == nil {
		k.holder = k
		event.Op(gtx.Ops, k)
		// The filter makes it one that can have the focus.
		for {
			if _, ok := gtx.Event(key.FocusFilter{Target: k}); !ok {
				break
			}
		}
		if opened {
			gtx.Execute(key.FocusCmd{Tag: k})
		}
	}
	return k.layout(gtx, w)
}

func (k *Keys) layout(gtx layout.Context, w layout.Widget) layout.Dimensions {
	n := From(gtx)
	if n == nil || !gtx.Enabled() {
		return w(gtx)
	}
	k.frame = n.frame
	n.keys = append(n.keys, k)
	outer := n.in
	n.in = k
	dims := w(gtx)
	n.in = outer
	return dims
}

// Entered reports whether Enter was pressed in the field for what the field
// itself does: with the cursor on an element, it clicks that. submitted is
// whether the field told of an Enter of its own (widget.SubmitEvent), as it
// does for one that came before the keys were laid out, or from the keyboard
// of a screen.
func (k *Keys) Entered(submitted bool) bool {
	own := k.submitted
	k.submitted = false
	if !submitted {
		return own
	}
	if k.cursor == nil || !k.laid {
		return true
	}
	k.click = true
	return own
}

// EnterFirst clicks the first element, once it is laid out in this frame.
func (k *Keys) EnterFirst() { k.first, k.click = true, true }

// Reset takes the cursor off the elements.
func (k *Keys) Reset() {
	k.cursor, k.laid, k.moves, k.click, k.submitted = nil, false, nil, false, false
}

// On reports whether the cursor is on c.
func (k *Keys) On(c *widget.Clickable) bool { return k.cursor != nil && k.cursor == c }

func (n *Nav) readKeys(gtx layout.Context, k *Keys) {
	filters := []event.Filter{
		key.Filter{Focus: k.holder, Name: key.NameUpArrow},
		key.Filter{Focus: k.holder, Name: key.NameDownArrow},
		key.Filter{Focus: k.holder, Name: key.NamePageUp},
		key.Filter{Focus: k.holder, Name: key.NamePageDown},
	}
	if k.menu {
		filters = append(moveFilters(k.holder, true), key.Filter{Focus: k.holder, Name: key.NameSpace})
	}
	filters = append(filters, key.Filter{Focus: k.holder, Name: key.NameReturn}, key.Filter{Focus: k.holder, Name: key.NameEnter})
	for {
		m, e := n.read(gtx, filters)
		switch {
		case m != None:
			k.moves = append(k.moves, m)
		case e.Name == "":
			return
		default:
			if n.entered(e) {
				k.click = true
			}
		}
	}
}

// applyKeys moves the cursor as the keys read asked, now that its elements
// are laid out.
func (n *Nav) applyKeys(gtx layout.Context, k *Keys) {
	at := n.itemOf(k)
	if k.first {
		if to := n.firstIn(nil, k, nil, false); to != nil {
			at = to
			k.cursor = to.click
			gtx.Execute(op.InvalidateCmd{})
		}
		k.first = false
	}
	if n.pending.move != None && n.pending.keys == k {
		at = n.advance(gtx, at, k)
	}
	for _, m := range k.moves {
		if at != nil && k.menu && m == Right && k.Nested != nil && k.Nested(at.click) {
			n.nesting = true
			n.click(gtx, at.click)
			continue
		}
		if m == Left && k.Back != nil && k.Back() {
			gtx.Execute(op.InvalidateCmd{})
			continue
		}
		n.pending = pendingMove{move: m, steps: 1, keys: k}
		at = n.advance(gtx, at, k)
	}
	k.moves = k.moves[:0]
	if k.click {
		k.click = false
		if at == nil {
			if !k.menu {
				k.submitted = true
				gtx.Execute(op.InvalidateCmd{})
			}
		} else {
			n.nesting = k.menu && k.Nested != nil && k.Nested(at.click)
			n.click(gtx, at.click)
		}
	}
	k.laid = n.itemOf(k) != nil
}

// itemOf is the element k's cursor is on, nil when it is not laid out.
func (n *Nav) itemOf(k *Keys) *item {
	if k.cursor == nil {
		return nil
	}
	i := slices.IndexFunc(n.items, func(it item) bool { return it.click == k.cursor && it.keys == k })
	if i < 0 {
		return nil
	}
	return &n.items[i]
}
