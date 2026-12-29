// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"testing"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func TestCalendarBounds(t *testing.T) {
	var c calendar
	first := time.Date(2028, 2, 28, 21, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, 1)
	gtx := layout.Context{}
	c.prev.click.Click()
	if c.Update(gtx, first, first, last) != first || c.month.Month() != time.February {
		t.Fatal("moved before allowed month")
	}
	c.days[28].click.Click()
	selected := c.Update(gtx, first, first, last)
	if selected.Day() != 29 {
		t.Fatal("missing leap day")
	}
	c.next.click.Click()
	if c.Update(gtx, selected, first, last) != selected || c.month.Month() != time.March {
		t.Fatal("month navigation changed selection")
	}
	c.days[29].click.Click()
	if c.Update(gtx, selected, first, last) != selected {
		t.Fatal("accepted day after upper bound")
	}
}

func TestTimePickerLocal(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	day := time.Date(2028, 3, 26, 12, 30, 0, 0, zone)
	var p timePicker
	p.Set(day)
	if at, ok := p.On(day); !ok || !at.Equal(day) {
		t.Fatal(at)
	}
	for _, h := range []string{"02", "24", ""} {
		fillField(&p.hours.editor, h)
		if _, ok := p.On(day); ok {
			t.Errorf("accepted hour %q", h)
		}
	}
}

func (h *composerHarness) openSendMenu(t *testing.T, touch bool) {
	t.Helper()
	h.p.composer.pickerOpen = false
	h.frame()
	c := h.p.composer
	d := c.draft(h.chat)
	fillField(&d.editor, "Встречаемся в субботу у фонтана")
	c.textChanged(d)
	h.frame()
	h.frame()
	pos := center(semanticsOf(&h.router).node(t, localization.For("ru").T("composer.send")).Desc.Bounds)
	e := pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: pos}
	if touch {
		e.Source = pointer.Touch
		e.Buttons = 0
	}
	h.router.Queue(e)
	h.frame()
	if touch {
		h.now = h.now.Add(time.Second)
		h.frame()
	}
	e.Kind = pointer.Release
	e.Buttons = 0
	h.router.Queue(e)
	h.frame()
	if !c.sendMenu.open || d.sending || d.pending != nil {
		t.Fatalf("touch=%t: did not open menu safely", touch)
	}
}

func TestComposerScheduleGesture(t *testing.T) {
	for _, touch := range []bool{false, true} {
		h := newComposerHarness(t)
		h.still = true
		h.chat = 2
		h.openSendMenu(t, touch)
		c := h.p.composer
		d := c.draft(h.chat)
		text := d.editor.Text()
		d.reply = &model.Message{Key: model.MessageKey{MessageID: 42}}
		m := &c.sendMenu
		if !m.online {
			t.Fatal("missing online option")
		}
		l := localization.For("ru")
		clickLabel(t, &h.router, l.T("schedule.message"), 0)
		h.frame()
		dialog := &m.dialog
		if !dialog.modal.Shown() {
			t.Fatal("dialog not shown")
		}
		if touch {
			dialog.cancel.click.Click()
			h.frame()
			if d.pending != nil || d.editor.Text() != text || d.reply == nil {
				t.Fatal("cancel lost the draft")
			}
			continue
		}
		clickControlLabel(t, &h.router, semantic.CheckBox, l.T("schedule.silent"), 0)
		h.frame()
		dialog.repeats.click.Click()
		h.frame()
		if !dialog.choosing {
			t.Fatal("no repeat choices")
		}
		dialog.options[2].click.Click()
		h.frame()
		dialog.confirm.click.Click()
		h.frame()
		if d.pending == nil || d.pending.Schedule.At.IsZero() || d.pending.Schedule.Repeat != 7*24*time.Hour || !d.pending.Silent || d.pending.Text != text || d.pending.ReplyTo != 42 || c.sentJump != 0 {
			t.Fatal("wrong scheduled request", d.pending)
		}
	}
}

func TestComposerScheduleSwitchChat(t *testing.T) {
	h := newComposerHarness(t)
	h.still = true
	h.kind = model.KindSaved
	h.openSendMenu(t, false)
	c := h.p.composer
	if c.sendMenu.online || !c.sendMenu.saved {
		t.Fatal("wrong reminder menu")
	}
	c.sendMenu.later.click.Click()
	h.frame()
	dialog := &c.sendMenu.dialog
	if !dialog.reminder {
		t.Fatal("expected a reminder")
	}
	dialog.day = h.now.AddDate(0, 0, -1)
	dialog.confirm.click.Click()
	h.frame()
	if !dialog.modal.Shown() || c.draft(h.chat).pending != nil {
		t.Fatal("sent a past date")
	}
	h.chat, h.kind = 12, model.KindUser
	h.frame()
	if dialog.modal.Shown() || c.canSendOnline(h.p) {
		t.Fatal("dialog followed the chat or offered a hidden last seen")
	}
}

func TestComposerScheduleOtherActions(t *testing.T) {
	for _, online := range []bool{false, true} {
		h := newComposerHarness(t)
		h.still = true
		h.chat = 5
		h.openSendMenu(t, false)
		c := h.p.composer
		key := "schedule.silent"
		if online {
			key = "schedule.online"
		}
		clickLabel(t, &h.router, localization.For("ru").T(key), 0)
		h.frame()
		m := c.draft(h.chat).pending
		if m == nil || m.Schedule.WhenOnline != online || m.Silent == online || !m.Schedule.At.IsZero() {
			t.Fatalf("wrong request for %s: %+v", key, m)
		}
	}
}

// A real mouse press and release often land in different frames. Releasing
// over or past the second digit must not collapse the initial selection.
func TestTimePickerFirstClick(t *testing.T) {
	h := newComposerHarness(t)
	h.still = true
	h.chat = 2
	h.openSendMenu(t, false)
	d := &h.p.composer.sendMenu.dialog
	h.p.composer.sendMenu.later.click.Click()
	h.frame()
	h.frame()
	for _, tc := range []struct {
		label  string
		field  *textField
		offset int
	}{{"calendar.hours", d.clock.hours, 8}, {"calendar.minutes", d.clock.minutes, 50}} {
		bounds := semanticsOf(&h.router).control(t, semantic.Editor, localization.For("ru").T(tc.label)).Desc.Bounds
		pos := center(bounds)
		pos.X = float32(bounds.Min.X + tc.offset)
		for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
			h.router.Queue(pointer.Event{Source: pointer.Mouse, Kind: kind, Buttons: pointer.ButtonPrimary, Position: pos})
			h.frame()
			h.frame()
		}
		if n := tc.field.editor.SelectionLen(); n != 2 {
			t.Errorf("%s selected %d digits, want both", tc.label, n)
		}
	}
}

// lateStore refuses the first request, as one whose date passed meanwhile.
type lateStore struct {
	*mockstore.Store
	asked chan model.OutgoingMessage
	late  bool
}

func (s *lateStore) QueueMessage(_ context.Context, _ int64, m model.OutgoingMessage) error {
	s.asked <- m
	if s.late {
		s.late = false
		return model.ErrScheduleTooSoon
	}
	return nil
}
func (s *lateStore) RetryOutgoing(model.MessageKey)  {}
func (s *lateStore) CancelOutgoing(model.MessageKey) {}

// Files whose date passed as they were converted go with another date:
// Send asks for it, and the menu opens too.
func TestComposerScheduleTooLate(t *testing.T) {
	h := newComposerHarness(t)
	h.still = true
	h.chat = 2
	c := h.p.composer
	c.pickerOpen = false
	h.frame()
	s := &lateStore{Store: h.p.source.(*mockstore.Store), asked: make(chan model.OutgoingMessage, 2), late: true}
	c.source = s
	d := c.draft(h.chat)
	c.submit(h.chat, model.OutgoingMessage{Files: &model.OutgoingFiles{Paths: []string{"a.mp4", "b.mp4"}}, Schedule: model.Schedule{At: h.now.Add(time.Hour)}})
	waitFor(t, "refusal", func() { h.frame() }, func() bool { return !d.sending && d.err != nil })
	first := <-s.asked
	if !c.canScheduleText(h.p, d) || d.repeats() {
		t.Fatal("no menu for what was refused")
	}
	c.send.click.Click()
	h.frame()
	dialog := &c.sendMenu.dialog
	if !dialog.modal.Shown() || len(s.asked) != 0 {
		t.Fatal("asked again with the same date")
	}
	h.frame()
	dialog.day = dialog.day.AddDate(0, 0, 2)
	dialog.confirm.click.Click()
	waitFor(t, "second request", func() { h.frame() }, func() bool { return !d.sending && d.pending == nil })
	second := <-s.asked
	if second.Files == nil || len(second.Files.Paths) != 2 || second.RandomID != first.RandomID || !second.Schedule.At.After(first.Schedule.At) {
		t.Fatalf("wrong request %+v", second)
	}
}
