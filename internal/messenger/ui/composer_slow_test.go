// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"
	"time"

	"gioui.org/io/key"

	"komarugram/internal/messenger/model"
)

func TestComposerSlowMode(t *testing.T) {
	h := newComposerHarness(t)
	h.chat, h.kind = 3, model.KindGroup
	until := h.now.Add(22 * time.Second)
	s := restrictComposer(h, model.SendPermissions{SlowModeSeconds: 30, SlowModeUntil: until})
	h.frame()
	c := h.p.composer
	d := c.draft(h.chat)
	h.click(140, float32(h.size.Y-40))
	h.router.Queue(key.EditEvent{Text: "hello"}, key.SelectionEvent{Start: 5, End: 5})
	h.frame()
	h.router.Queue(key.Event{Name: key.NameReturn, Modifiers: key.ModShift, State: key.Press})
	h.frame()
	if d.editor.Text() != "hello\n" || !c.slow.active {
		t.Fatalf("typing during wait: %q, active %v", d.editor.Text(), c.slow.active)
	}
	h.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	h.frame()
	if d.sending || d.pending != nil || d.editor.Text() != "hello\n" || c.slow.hintUntil.Before(h.now) {
		t.Fatal("Enter did not preserve the draft and explain the wait")
	}
	h.now = h.now.Add(4 * time.Second)
	h.frame()
	at := hoverLabel(t, &h.router, c.slow.text)
	h.frame()
	h.now = h.now.Add(time.Second)
	h.frame()
	if c.control.tips.shownAt.IsZero() || c.control.tips.text != c.slow.text {
		t.Fatal("hover did not show the current time", c.control.tips.text, c.slow.text)
	}
	h.click(at.X, at.Y)
	if d.sending || d.pending != nil || c.slow.hintUntil.Before(h.now) {
		t.Fatal("timer tap sent a message or missed the hint")
	}
	h.now = until.Add(-time.Millisecond)
	h.frame()
	if c.slow.seconds != 1 {
		t.Fatal("rounded down", c.slow.seconds)
	}
	h.now = until
	h.frame()
	if c.slow.active || !c.slow.hintUntil.IsZero() || c.control.tips.over != (tooltipTag{}) {
		t.Fatal("timer or hint survived expiry")
	}
	h.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	h.frame()
	waitFor(t, "send after expiry", func() { h.frame() }, func() bool { return !d.sending })
	if d.editor.Text() != "" || d.err != nil {
		t.Fatal("draft not sent", d.editor.Text(), d.err)
	}
	s.rights.SlowModeUntil = h.now.Add(time.Hour)
	h.frame()
	s.rights = model.SendPermissions{}
	h.chat = 2
	h.frame()
	if c.slow.active {
		t.Fatal("timer leaked to another chat")
	}
}

func TestComposerSlowModeExceptions(t *testing.T) {
	h := newComposerHarness(t)
	h.chat, h.kind = 3, model.KindGroup
	c := h.p.composer
	restrictComposer(h, model.SendPermissions{SlowModeSeconds: 60, SlowModeUntil: h.now.Add(time.Minute)})
	h.frame()
	d := c.draft(h.chat)
	if !c.slow.drawn {
		t.Fatal("no countdown on an empty field")
	}
	d.editing = &model.Message{Key: model.MessageKey{ChatID: h.chat, MessageID: 42}, Text: "edit", Outgoing: true}
	if c.farSlotOf(h.p, h.chat, d) != farSave {
		t.Fatal("timer replaced Save")
	}
	d.editing = nil
	c.submit(h.chat, model.OutgoingMessage{Text: "silent", Silent: true})
	if d.sending || d.pending != nil {
		t.Fatal("silent delivery bypassed wait")
	}
	c.submit(h.chat, model.OutgoingMessage{Text: "later", Schedule: model.Schedule{At: h.now.Add(2 * time.Hour)}})
	if !d.sending || d.pending == nil || d.pending.Schedule.IsZero() {
		t.Fatal("scheduling blocked")
	}
	waitFor(t, "schedule", func() { h.frame() }, func() bool { return !d.sending })
	if d.err != nil {
		t.Fatal(d.err)
	}
}

func TestComposerSlowModePending(t *testing.T) {
	h := newComposerHarness(t)
	h.chat, h.kind = 3, model.KindGroup
	c := h.p.composer
	s := restrictComposer(h, model.SendPermissions{SlowModeSeconds: 30, SlowModePending: true})
	h.frame()
	h.click(140, float32(h.size.Y-40))
	h.router.Queue(key.EditEvent{Text: "next"}, key.SelectionEvent{Start: 4, End: 4})
	h.frame()
	h.now = h.now.Add(time.Minute)
	h.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	h.frame()
	d := c.draft(h.chat)
	if !c.slow.drawn || !c.slow.active || c.slow.seconds != 0 || !c.slow.until.IsZero() || d.sending || d.pending != nil || d.editor.Text() != "next" || c.slow.hintUntil.Before(h.now) {
		t.Fatal("waiting for delivery should preserve the draft without counting down")
	}
	s.rights.SlowModePending = false
	s.rights.SlowModeUntil = h.now.Add(30 * time.Second)
	h.frame()
	if c.slow.seconds != 30 {
		t.Fatal("timer did not start on delivery", c.slow.seconds)
	}
	h.now = h.now.Add(4 * time.Second)
	h.frame()
	if c.slow.seconds != 26 {
		t.Fatal("timer restarted", c.slow.seconds)
	}
	s.rights.SlowModeUntil = time.Time{}
	s.rights.SlowModePending = true
	h.frame()
	s.rights.SlowModePending = false
	h.frame()
	if c.slow.active || d.editor.Text() != "next" {
		t.Fatal("failed delivery started a timer or lost the draft")
	}
}
