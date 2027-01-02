// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"testing"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/widget"

	"komarugram/internal/messenger/model"
)

// newChatKeys is the client's window on a chat of the demo, whose message
// field has the keyboard.
func newChatKeys(t *testing.T) (*keyWindow, *chatPage, *messageDraft) {
	t.Helper()
	w := newKeyWindow(t, folderSection(0, false))
	a := w.app
	a.open(chatPick{ID: 2})
	d := a.history.composer.draft(2)
	w.until("the message field to take the keyboard", func() bool { return w.focused(&d.editor) })
	return w, a.history, d
}

// gtx is a context for what is called between frames.
func (w *keyWindow) gtx() layout.Context {
	gtx := w.context()
	gtx.Source = w.router.Source()
	return gtx
}

// tabTo presses Tab until it comes to tag, and never to one of outside.
func (w *keyWindow) tabTo(what string, tag event.Tag, outside ...event.Tag) {
	w.t.Helper()
	for range 60 {
		w.tab(key.FocusForward)
		if w.focused(tag) {
			return
		}
		for _, o := range outside {
			if w.focused(o) {
				w.t.Fatalf("on the way to %s Tab left the dialog", what)
			}
		}
	}
	w.t.Fatalf("Tab never came to %s, but to %s", what, w.where())
}

// The menu of Send takes the arrows, and the calendar it opens is used without
// the mouse: a day by the arrows, the time by typing, Enter to schedule. The
// field has the keyboard again after either.
func TestKeyboardSendLater(t *testing.T) {
	w, p, d := newChatKeys(t)
	c := p.composer
	w.write("позже")
	m := &c.sendMenu
	open := func() {
		t.Helper()
		m.show(w.gtx(), c.targetFor(p, true, true))
		w.frames(30)
		if !m.open || w.focused(&d.editor) {
			t.Fatal("the menu of Send has no keyboard")
		}
	}
	open()
	w.press(key.NameDownArrow)
	if !m.menu.keys.On(&m.later.click) {
		t.Fatal("down is not on the first item")
	}
	w.press(key.NameEscape)
	w.until("Escape to close the menu", func() bool { return !m.open && w.focused(&d.editor) })

	open()
	w.press(key.NameDownArrow)
	w.press(key.NameReturn)
	s := &m.dialog
	w.until("the calendar", func() bool { return s.modal.Entered() })
	day := s.day
	w.tabTo("the days", &s.calendar.days[day.Day()-1].click, &d.editor)
	next := &s.calendar.days[day.AddDate(0, 0, 1).Day()-1].click
	if day.AddDate(0, 0, 1).Month() != day.Month() {
		w.focus(&s.calendar.next.click)
		w.press(key.NameReturn)
	}
	w.focus(next)
	w.press(key.NameReturn)
	if s.day.Day() != day.AddDate(0, 0, 1).Day() {
		t.Fatalf("Enter on a day chose %v", s.day)
	}
	if !s.modal.Shown() || s.modal.closing {
		t.Fatal("Enter on a day closed the calendar")
	}
	w.tabTo("the hours", &s.clock.hours.editor, &d.editor)
	w.write("12")
	w.press(key.NameReturn)
	if !w.focused(&s.clock.minutes.editor) {
		t.Fatalf("Enter in the hours came to %s", w.where())
	}
	w.write("30")
	w.press(key.NameReturn)
	w.until("the message scheduled", func() bool { return d.editor.Text() == "" })
	w.until("the field to have the keyboard", func() bool { return w.focused(&d.editor) })
}

// With nothing in the calendar chosen, Enter schedules for the time it offers.
func TestKeyboardCalendarEnter(t *testing.T) {
	w, p, d := newChatKeys(t)
	w.write("позже")
	m := &p.composer.sendMenu
	m.date(w.gtx(), p.composer.targetFor(p, true, true), w.app.catalog(), false)
	w.until("the calendar", func() bool { return m.dialog.modal.Entered() })
	w.press(key.NameReturn)
	w.until("Enter to schedule the message", func() bool { return d.editor.Text() == "" })
}

// The page of scheduled messages: its composer has the keyboard, Enter there
// asks for the date, and Enter answers what deleting a message asks.
func TestKeyboardScheduledPage(t *testing.T) {
	w, p, d := newChatKeys(t)
	v := &p.scheduled
	for _, text := range []string{"раз", "два"} {
		if err := w.store.Send(context.Background(), 2, model.OutgoingMessage{Text: text, RandomID: randomMessageID(), Schedule: model.Schedule{At: time.Now().Add(48 * time.Hour)}}); err != nil {
			t.Fatal(err)
		}
	}
	w.until("the scheduled messages", func() bool { return len(v.items) > 1 })
	w.tabTo("the calendar button", &v.toggle.click)
	w.press(key.NameReturn)
	w.until("the page", func() bool { return v.open() && w.focused(&d.editor) })
	w.write("ещё")
	w.press(key.NameReturn)
	m := &p.composer.sendMenu
	w.until("the date asked", func() bool { return m.dialog.modal.Entered() })
	w.press(key.NameEscape)
	w.until("the field to have the keyboard", func() bool { return !m.dialog.modal.Shown() && w.focused(&d.editor) })

	n := len(v.items)
	messages := v.page.source.History(v.chat).Messages
	v.ask(w.gtx(), actionDelete, []model.Message{messages[0]})
	w.until("the question", func() bool { return v.action.modal.Entered() })
	w.tabTo("Cancel", &v.action.cancel.click, &d.editor)
	w.press(key.NameReturn)
	w.until("Enter on Cancel to close the question", func() bool { return !v.action.modal.Shown() })
	if len(v.items) != n {
		t.Fatal("Enter on Cancel deleted the message")
	}
	v.ask(w.gtx(), actionDelete, []model.Message{messages[0]})
	w.until("the question again", func() bool { return v.action.modal.Entered() })
	w.press(key.NameReturn)
	w.until("Enter to delete the message", func() bool { return len(v.items) == n-1 })
}

// The box of files, with a GIF in it: Tab goes over the box and the emoji
// beside it and nothing else, the picker opened by a key has the keyboard, and
// what is picked goes in the caption.
func TestKeyboardCaptionEmoji(t *testing.T) {
	w, p, d := newChatKeys(t)
	c := p.composer
	page, err := c.source.(model.ComposerStore).Picker(context.Background(), model.PickerRequest{Tab: model.PickerGIF})
	if err != nil {
		t.Fatal(err)
	}
	c.tab = model.PickerGIF
	c.captionGIF(p, page.Items[0])
	b := &c.files
	w.until("the caption to have the keyboard", func() bool { return b.modal.Entered() && w.focused(&b.caption) })
	// Opened by the pointer, the picker leaves the keyboard with the caption.
	var toggle image.Rectangle
	for _, n := range semanticsOf(&w.router).controls(semantic.Button, w.app.catalog().T("composer.emoji")) {
		if at := n.Desc.Bounds; toggle.Empty() || at.Min.Y < toggle.Min.Y {
			toggle = at
		}
	}
	w.click(center(toggle))
	if !b.emoji.shown || !w.focused(&b.caption) {
		t.Fatalf("after a click: picker %v, the keyboard at %s", b.emoji.shown, w.where())
	}
	w.press(key.NameEscape)
	w.tabTo("the button of the emoji", &b.emoji.toggle.click, &d.editor)
	w.press(key.NameReturn)
	w.until("the picker's search to have the keyboard", func() bool {
		return b.emoji.drawn && b.emoji.picker.pageLoaded && w.focused(&b.emoji.picker.search)
	})
	w.frames(30)
	w.tab(key.FocusForward)
	var picked bool
	for range 40 {
		var on *widget.Clickable
		for _, s := range b.emoji.picker.itemClicks {
			if w.focused(&s.click) {
				on = &s.click
			}
		}
		if on != nil {
			w.press(key.NameRightArrow)
			w.press(key.NameReturn)
			picked = true
			break
		}
		if w.focused(&d.editor) {
			t.Fatal("Tab left the box for the page")
		}
		w.tab(key.FocusForward)
	}
	if !picked {
		t.Fatalf("Tab never came to an emoji, but to %s", w.where())
	}
	w.until("the emoji in the caption, which has the keyboard", func() bool { return b.caption.Text() != "" && w.focused(&b.caption) })
	w.press(key.NameEscape)
	if b.emoji.shown || b.modal.closing {
		t.Fatal("Escape did not close the picker alone")
	}
	w.press(key.NameReturn)
	w.until("Enter to send the GIF", func() bool { return !b.Shown() })
	w.until("the message field to have the keyboard", func() bool { return w.focused(&d.editor) })
}
