// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"runtime"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// A touch has no buttons (Gio's drivers leave pointer.Event.Buttons empty
// for it) and no right click: a press of a finger is what the left button
// is for the mouse (primaryPress), and what the right one opens comes to a
// finger held in place (menuPress), as Telegram Desktop does it
// (HistoryInner::touchEvent, onTouchSelect).

const (
	// touchHold is how long a finger held in place asks for a menu:
	// QApplication's startDragTime, which Telegram Desktop waits.
	touchHold = 500 * time.Millisecond
	// touchHoldSlop is how far it may move meanwhile: Android's touch slop.
	touchHoldSlop = unit.Dp(8)
)

// primaryPress reports whether e, a press, is of the mouse's left button or
// of a finger.
func primaryPress(e pointer.Event) bool {
	return e.Source == pointer.Touch || e.Buttons == pointer.ButtonPrimary
}

// secondaryPress reports whether e, a press, is of the mouse's right button.
func secondaryPress(e pointer.Event) bool {
	return e.Source == pointer.Mouse && e.Buttons == pointer.ButtonSecondary
}

// maybeMenuPress reports whether e, a press, may come to open a menu: at
// once, or once the finger is held. For those that only note where.
func maybeMenuPress(e pointer.Event) bool {
	return e.Source == pointer.Touch || secondaryPress(e)
}

// movedOff reports whether a finger went from start too far to be held.
func movedOff(gtx layout.Context, start, at f32.Point) bool {
	d, slop := at.Sub(start), float32(gtx.Dp(touchHoldSlop))
	return d.X*d.X+d.Y*d.Y > slop*slop
}

// touchInput tells whether the last press in a window was a finger's: the
// keyboard is on the screen then, over what is read, and comes when a field
// is tapped, not by itself. The chat page, its composer and the list of chats
// of a window share one.
type touchInput struct{ finger bool }

func (t *touchInput) press(e pointer.Event) {
	if t != nil {
		t.finger = e.Source == pointer.Touch
	}
}

func (t *touchInput) byFinger() bool { return t != nil && t.finger }

// quietFocus is whether the message field, and the caption of files to send,
// take the focus without opening the
// keyboard of the screen, which covers what is read: a keyboard of keys types
// in them at once, and that of the screen comes with a tap on the field.
var quietFocus = runtime.GOOS == "android"

// fingerKeepsFocus reports whether the message field is not to take the
// focus by itself, as after a finger's press it would open the keyboard of
// the screen.
func (c *messageComposer) fingerKeepsFocus() bool {
	return !quietFocus && c.touch.byFinger()
}

// write gives the field the focus with the keyboard of the screen, for what
// is asked in order to write: a reply, an edit.
func (d *messageDraft) write(gtx layout.Context) {
	gtx.Execute(key.FocusCmd{Tag: &d.editor})
	gtx.Execute(key.SoftKeyboardCmd{Show: true})
}

// menuPress tells when what is under a pointer is asked for its menu: at a
// press of the mouse's right button, or once a finger has been held on it
// for touchHold. The finger is then the menu's alone: lifting it clicks
// nothing, and moving it scrolls nothing.
type menuPress struct {
	holding bool
	press   pointer.Event
	since   time.Time
	// input is told of the presses, where set.
	input *touchInput
}

// Update returns the press that asks for the menu, if one does; tag takes
// the pointer over what has the menu, under a pointer.PassOp, so that the
// clicks and the scroll go on to it.
func (m *menuPress) Update(gtx layout.Context, tag event.Tag) (pointer.Event, bool) {
	for {
		e, ok := m.next(gtx, tag)
		if !ok {
			break
		}
		if e.Kind == pointer.Press && secondaryPress(e) {
			return e, true
		}
	}
	return m.held(gtx, tag)
}

// held returns the press of a finger held on tag for touchHold, once.
func (m *menuPress) held(gtx layout.Context, tag event.Tag) (pointer.Event, bool) {
	if !m.holding {
		return pointer.Event{}, false
	}
	if at := m.since.Add(touchHold); gtx.Now.Before(at) {
		gtx.Execute(op.InvalidateCmd{At: at})
		return pointer.Event{}, false
	}
	m.holding = false
	gtx.Execute(pointer.GrabCmd{Tag: tag, ID: m.press.PointerID})
	return m.press, true
}

// next is the next event of tag, which it follows the finger by.
func (m *menuPress) next(gtx layout.Context, tag event.Tag) (pointer.Event, bool) {
	ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
	if !ok {
		return pointer.Event{}, false
	}
	e, ok := ev.(pointer.Event)
	if !ok {
		return pointer.Event{}, true
	}
	switch e.Kind {
	case pointer.Press:
		m.input.press(e)
		// A second finger is another gesture.
		m.holding = e.Source == pointer.Touch && !m.holding
		m.press, m.since = e, gtx.Now
	case pointer.Drag:
		if e.PointerID == m.press.PointerID && movedOff(gtx, m.press.Position, e.Position) {
			m.holding = false
		}
	case pointer.Release:
		if e.PointerID == m.press.PointerID {
			m.holding = false
		}
	case pointer.Cancel:
		m.holding = false
	}
	return e, true
}

// menuHold is the menuPress of id in holds, for the rows of a list.
func menuHold(holds *map[int64]*menuPress, id int64) *menuPress {
	m := (*holds)[id]
	if m == nil {
		if *holds == nil {
			*holds = map[int64]*menuPress{}
		}
		m = new(menuPress)
		(*holds)[id] = m
	}
	return m
}
