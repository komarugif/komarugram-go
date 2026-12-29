// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"
	"time"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// What the composer sends on the page of scheduled messages asks for a date,
// however it is sent, and never goes to the chat at once.
func TestScheduledPageAsksDate(t *testing.T) {
	h := newComposerHarness(t)
	v := scheduledHarness(t, h, "queue")
	c := h.p.composer
	s := h.p.source.(*mockstore.Store)
	c.confirmations = func() (bool, bool) { return true, true }
	sent := len(s.History(h.chat).Messages)
	d := c.draft(h.chat)
	dialog := &c.sendMenu.dialog
	write := func(text string) {
		fillField(&d.editor, text)
		c.textChanged(d)
		h.frame()
	}

	write("later")
	c.send.click.Click()
	h.frame()
	h.frame()
	if !dialog.modal.Shown() || d.sending {
		t.Fatal("no date asked")
	}
	dialog.cancel.click.Click()
	waitFor(t, "the dialog closed", func() { h.frame() }, func() bool { return !dialog.modal.Shown() })
	if d.editor.Text() != "later" || len(v.items) != 4 {
		t.Fatal("cancelling lost the text")
	}
	c.submitTextWith(model.Schedule{}, true)
	h.frame()
	if !dialog.modal.Shown() || !dialog.silent {
		t.Fatal("silent sending forgot the date or the silence")
	}
	dialog.confirm.click.Click()
	waitFor(t, "the text scheduled", func() { h.frame() }, func() bool { return len(v.items) == 5 })
	if d.editor.Text() != "" {
		t.Fatal("the text stayed in the field")
	}
	waitFor(t, "the dialog closed", func() { h.frame() }, func() bool { return !dialog.modal.Shown() })

	sticker := model.PickerItem{ID: "sticker", Media: model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "sticker"}}}
	c.chooseIn(layout.Context{Now: h.now}, model.PickerStickers, sticker)
	h.frame()
	if !dialog.modal.Shown() || c.sendConfirm.modal.Shown() {
		t.Fatal("a sticker did not ask for the date alone")
	}
	dialog.confirm.click.Click()
	waitFor(t, "the sticker scheduled", func() { h.frame() }, func() bool { return len(v.items) == 6 })
	if len(s.History(h.chat).Messages) != sent {
		t.Fatal("sent to the chat")
	}
	h.p.closeEdits()
	h.frame()
	if c.queue != nil || v.page.composer != nil {
		t.Fatal("the chat's composer still schedules")
	}
}

func TestScheduledPageFilesAskDate(t *testing.T) {
	h := newComposerHarness(t)
	v := scheduledHarness(t, h, "queue")
	c := h.p.composer
	b := &c.files
	b.addPaths(c, boxPaths(t, "photo"), false)
	waitFor(t, "ready files", func() { h.frame() }, b.ready)
	b.send.click.Click()
	h.frame()
	if !b.sendMenu.dialog.modal.Shown() || !b.modal.Shown() {
		t.Fatal("files went without a date")
	}
	b.sendMenu.dialog.cancel.click.Click()
	waitFor(t, "the dialog closed", func() { h.frame() }, func() bool { return !b.sendMenu.dialog.modal.Shown() })
	if len(b.files) != 1 {
		t.Fatal("cancelling lost the files")
	}
	c.sendFiles(localization.For("ru")) // Enter in the caption.
	h.frame()
	if !b.sendMenu.dialog.modal.Shown() {
		t.Fatal("Enter went without a date")
	}
	b.sendMenu.dialog.confirm.click.Click()
	waitFor(t, "the file scheduled", func() { h.frame() }, func() bool { return len(v.items) == 5 })
}

// An edit ends with the page, and with the message: the field of the chat
// has what it had.
func TestScheduledEditEnds(t *testing.T) {
	h := newComposerHarness(t)
	v := scheduledHarness(t, h, "queue-edit")
	c := h.p.composer
	d := c.draft(h.chat)
	if d.editing == nil {
		t.Fatal("not editing")
	}
	s := h.p.source.(*mockstore.Store)
	if err := s.EditScheduledMessage(t.Context(), h.chat, 2, model.ScheduledEdit{Schedule: model.Schedule{At: h.now.AddDate(0, 0, 9)}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the message moved", func() { h.frame() }, func() bool { return v.items[0].ID != 2 })
	h.frame()
	if d.editing == nil || d.editing.Scheduled.ID != 2 {
		t.Fatal("another date ended the edit")
	}
	if err := s.DeleteScheduledMessages(t.Context(), h.chat, []model.ScheduledID{2}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the edit of a deleted message to end", func() { h.frame() }, func() bool { return d.editing == nil })
	c.startEdit(layout.Context{Now: h.now}, h.chat, v.page.messages[0], h.kind)
	h.p.closeEdits()
	h.frame()
	if d.editing != nil || d.editor.Text() != "" {
		t.Fatal("the edit went on in the chat")
	}
}

// A voice message recorded on the page waits for its date.
func TestScheduledPageRecordingWaits(t *testing.T) {
	h := newComposerHarness(t)
	scheduledHarness(t, h, "queue")
	c := h.p.composer
	c.recording = &voiceRecording{chat: h.chat, ready: &voiceResult{chat: h.chat, path: "voice.ogg", note: model.VoiceNote{Duration: 3 * time.Second}}}
	c.control.phase = recordReview
	h.frame()
	c.send.click.Click()
	h.frame()
	if r := c.recording; r == nil || !r.menu.dialog.modal.Shown() || c.draft(h.chat).sending {
		t.Fatal("the recording went without a date")
	}
}
