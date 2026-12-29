// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/pkg/roundvideo"
)

// Exercise the actual button bounds, including the release after a hold.
func (h *composerHarness) deliveryMenu(t *testing.T, label string, touch bool) {
	t.Helper()
	h.frame()
	pos := center(semanticsOf(&h.router).node(t, localization.For("ru").T(label)).Desc.Bounds)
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
	e.Kind, e.Buttons = pointer.Release, 0
	h.router.Queue(e)
	h.frame()
}

func (h *composerHarness) scheduledFiles(t *testing.T, touch bool, kinds ...string) *filesBox {
	t.Helper()
	h.still = true
	h.p.composer.pickerOpen = false
	h.chat = 2
	h.frame()
	c := h.p.composer
	b := &c.files
	b.addPaths(c, boxPaths(t, kinds...), false)
	b.caption.SetText("Утро у озера")
	waitFor(t, "ready files", func() { h.frame() }, b.ready)
	h.deliveryMenu(t, "composer.send", touch)
	if !b.sendMenu.open || c.draft(h.chat).pending != nil {
		t.Fatal("file gesture sent or missed the menu")
	}
	return b
}

// What disappears once opened is not scheduled: Send offers no date for it,
// and the queue no timer.
func TestTimedFilesNotScheduled(t *testing.T) {
	h := newComposerHarness(t)
	b := h.scheduledFiles(t, false, "photo")
	l := localization.For("ru")
	later := func() int { return len(semanticsOf(&h.router).labeled(l.T("schedule.message"))) }
	if later() == 0 {
		t.Fatal("no date for a photo")
	}
	b.sendMenu = sendMenu{}
	b.files[0].ttl = 5
	h.frame()
	h.deliveryMenu(t, "composer.send", false)
	if !b.sendMenu.open || later() != 0 {
		t.Fatal("a date is offered for a photo with a timer")
	}
	clickLabel(t, &h.router, l.T("schedule.silent"), 0)
	h.frame()
	if m := h.p.composer.draft(h.chat).pending; m == nil || !m.Silent || !m.Schedule.IsZero() || m.Files.TTL(0) != 5 {
		t.Fatalf("sent %+v", m)
	}
	timed := &boxFile{File: sendfiles.File{Kind: sendfiles.KindPhoto}, ready: true}
	if !h.p.canTimeAttachment(timed) {
		t.Fatal("no timer for a photo")
	}
	h.p.queue = &scheduledView{}
	if h.p.canTimeAttachment(timed) {
		t.Fatal("a timer is offered in the queue")
	}
}

func TestScheduledFiles(t *testing.T) {
	for _, touch := range []bool{false, true} {
		h := newComposerHarness(t)
		b := h.scheduledFiles(t, touch, "photo", "photo")
		b.files[1].spoiler = true
		d := h.p.composer.draft(h.chat)
		d.reply = &model.Message{Key: model.MessageKey{MessageID: 45}}
		clickLabel(t, &h.router, localization.For("ru").T("schedule.message"), 0)
		h.frame()
		dialog := &b.sendMenu.dialog
		if !dialog.modal.Shown() || dialog.premium {
			t.Fatal("multi-file repeat must be unavailable")
		}
		if touch {
			dialog.cancel.click.Click()
			h.frame()
			h.frame()
			if !b.Shown() || dialog.modal.Shown() || len(b.files) != 2 || b.caption.Text() != "Утро у озера" || d.pending != nil || d.reply == nil {
				t.Fatal("cancel lost files or sent")
			}
			return
		}
		dialog.silent = true
		dialog.confirm.click.Click()
		h.frame()
		m := d.pending
		if m == nil || m.Files == nil || m.Text != "Утро у озера" || !m.Silent || m.Schedule.At.IsZero() || !m.Files.Group || len(m.Files.Paths) != 2 || len(m.Files.Spoilers) != 1 || m.Files.Spoilers[0] != 1 || m.ReplyTo != 45 {
			t.Fatalf("bad scheduled album: %+v", m)
		}
	}
}

func TestScheduledFileOptions(t *testing.T) {
	for _, online := range []bool{false, true} {
		h := newComposerHarness(t)
		b := h.scheduledFiles(t, false, "file")
		if online {
			b.sendMenu.whenOnline.click.Click()
		} else {
			b.sendMenu.silent.click.Click()
		}
		h.frame()
		m := h.p.composer.draft(h.chat).pending
		if m == nil || m.Schedule.WhenOnline != online || m.Silent == online || m.Files == nil {
			t.Fatalf("wrong file request: %+v", m)
		}
	}
}

func TestScheduledVideoConversion(t *testing.T) {
	skipFrames(t)
	path := realWebM(t, needConverter(t))
	h := newComposerHarness(t)
	h.still = true
	c := h.p.composer
	b := &c.files
	b.addPaths(c, []string{path}, false)
	waitFor(t, "ready video", func() { h.frame() }, b.ready)
	h.deliveryMenu(t, "composer.send", false)
	b.sendMenu.later.click.Click()
	h.frame()
	dialog := &b.sendMenu.dialog
	if !dialog.modal.Shown() || !dialog.premium {
		t.Fatal("missing single video schedule or repeat")
	}
	dialog.repeat = 2
	dialog.confirm.click.Click()
	h.frame()
	if !b.convert.modal.Shown() {
		t.Fatal("conversion was not offered")
	}
	b.convert.confirm.click.Click()
	h.frame()
	waitFor(t, "scheduled converted video", func() { h.frame() }, func() bool { return c.draft(h.chat).pending != nil })
	m := c.draft(h.chat).pending
	if m.Schedule.At.IsZero() || m.Schedule.Repeat != 7*24*time.Hour || m.Files == nil || m.Files.Paths[0] == path {
		t.Fatalf("bad scheduled conversion: %+v", m)
	}
	waitFor(t, "video queued", func() { h.frame() }, func() bool { return !c.draft(h.chat).sending })
	if err := c.draft(h.chat).err; err != nil {
		t.Fatal(err)
	}
}

func TestScheduledPicker(t *testing.T) {
	for _, tab := range []model.PickerTab{model.PickerStickers, model.PickerGIF} {
		h := newPickerMenuHarness(t, tab)
		c := h.p.composer
		c.chat = 2
		var item model.PickerItem
		if tab == model.PickerGIF {
			item = c.page.Items[1]
		} else {
			item = c.page.Packs[0].Items[1]
		}
		h.click(h.tile(item.ID, false), pointer.ButtonSecondary)
		h.choose(pickerSchedule)
		if !c.sendMenu.dialog.modal.Shown() || c.draft(2).pending != nil {
			t.Fatal("missing item calendar")
		}
		c.sendMenu.dialog.confirm.click.Click()
		c.updateSendMenu(layout.Context{Ops: new(op.Ops), Now: time.Now()}, h.p, c.draft(2), localization.For("ru"))
		m := c.draft(2).pending
		if m == nil || m.Item == nil || m.Item.ID != item.ID || m.Schedule.At.IsZero() {
			t.Fatalf("wrong item: %+v", m)
		}
	}
}

func (h *composerHarness) openInlineSchedule(t *testing.T) *model.InlineChoice {
	h.p.composer.pickerOpen = false
	h.still = true
	h.inlineQuery(t, "@demo_bot q")
	h.inlineMenuAt(t, "Фотография")
	c := h.p.composer
	original := c.inlineChoice(c.inline.menu.index)
	clickLabel(t, &h.router, localization.For("ru").T("schedule.message"), 0)
	h.frame()
	return original
}

func TestScheduledInline(t *testing.T) {
	h := newComposerHarness(t)
	original := h.openInlineSchedule(t)
	c := h.p.composer
	d := &c.sendMenu.dialog
	if !d.modal.Shown() || d.premium {
		t.Fatal("no calendar or unsupported repeat")
	}
	d.confirm.click.Click()
	h.frame()
	m := c.draft(h.chat).pending
	if m == nil || m.Inline == nil || m.Inline.ResultID != original.ResultID || m.Inline.QueryID != original.QueryID || m.Schedule.At.IsZero() {
		t.Fatal("lost the inline result")
	}
}

func TestScheduledTasks(t *testing.T) {
	h := newComposerHarness(t)
	h.still = true
	c := h.p.composer
	c.form = 3
	c.title.SetText("Планы")
	c.tasks.SetText("Билеты\nОтель")
	h.frame()
	h.deliveryMenu(t, "composer.send", false)
	if !c.sendMenu.open {
		t.Fatal("missing checklist menu")
	}
	c.sendMenu.later.click.Click()
	h.frame()
	c.sendMenu.dialog.confirm.click.Click()
	h.frame()
	m := c.draft(h.chat).pending
	if m == nil || m.Schedule.At.IsZero() || len(m.Tasks) != 2 || m.Text != "Планы" {
		t.Fatalf("wrong checklist: %+v", m)
	}
}

func (h *composerHarness) scheduleForward(t *testing.T) *forwardPicker {
	t.Helper()
	h.p.composer.pickerOpen = false
	h.still = true
	h.chat = 2
	h.frame()
	p := h.p
	for _, m := range p.messages {
		if m.Kind == model.MessageText && m.Text != "" && !m.NoForwards && !m.Deleted {
			p.openForwardParts(layout.Context{Ops: new(op.Ops)}, []model.Message{m}, false)
			break
		}
	}
	f := &p.forwarding
	if f.sendMenu == nil {
		t.Fatal("missing scheduled forward")
	}
	f.chosen = []model.Chat{{ID: 1, Kind: model.KindSaved}}
	f.confirmTargets()
	h.frame()
	h.deliveryMenu(t, "history.select_forward", false)
	if !f.sendMenu.open || !f.sendMenu.saved || f.sendMenu.online {
		t.Fatal("menu should follow recipient, not source")
	}
	clickLabel(t, &h.router, localization.For("ru").T("schedule.reminder"), 0)
	h.frame()
	return f
}

func TestScheduledForward(t *testing.T) {
	h := newComposerHarness(t)
	f := h.scheduleForward(t)
	d := &f.sendMenu.dialog
	if !d.modal.Shown() || !d.reminder || d.notify != nil {
		t.Fatal("wrong destination defaults")
	}
	before := len(h.p.source.History(1).Messages)
	d.confirm.click.Click()
	h.frame()
	waitFor(t, "queued forward", func() { h.frame() }, func() bool { return !f.busy })
	q, err := h.p.source.(model.ScheduledMessagesStore).ScheduledMessages(t.Context(), 1)
	if err != nil || len(q) != 1 || q[0].Schedule.At.IsZero() || q[0].Message.ForwardPostID != f.ids[0] || len(h.p.source.History(1).Messages) != before {
		t.Fatal("forward destination, schedule or identity lost", err)
	}
}

func TestScheduledRecording(t *testing.T) {
	for _, video := range []bool{false, true} {
		h := newComposerHarness(t)
		h.still = true
		c := h.p.composer
		if video {
			path := filepath.Join(t.TempDir(), "round.mp4")
			c.control.capture = func(ctx context.Context, _ string, commands <-chan roundvideo.Command, update func(roundvideo.Frame)) (roundvideo.Result, error) {
				update(roundvideo.Frame{Duration: time.Second})
				select {
				case <-ctx.Done():
					return roundvideo.Result{}, ctx.Err()
				case <-commands:
					return roundvideo.Result{Path: path, Thumbnail: []byte("jpg"), Duration: time.Second}, os.WriteFile(path, []byte("mp4"), 0600)
				}
			}
			c.startRound()
		} else {
			c.voice.encode = func(_ context.Context, _ string, _ []int16, path string) error {
				return os.WriteFile(path, []byte("OggS"), 0600)
			}
			c.control.phase = recordActive
			c.recording = &voiceRecording{rec: &fakeRecorder{}, chat: c.chat}
		}
		frame := func() { h.frame() }
		waitFor(t, "capture", frame, func() bool { return c.control.phase == recordActive })
		h.deliveryMenu(t, "composer.send", video)
		r := c.recording
		waitFor(t, "stopped recording", frame, func() bool {
			return c.recording == nil || c.control.phase == recordReview && r.menu != nil && r.menu.open
		})
		if c.recording == nil || c.draft(h.chat).pending != nil {
			t.Fatal("menu sent recording")
		}
		r.menu.later.click.Click()
		h.frame()
		r.menu.dialog.cancel.click.Click()
		h.frame()
		h.frame()
		if c.recording != r || c.control.phase != recordReview || c.draft(h.chat).pending != nil {
			t.Fatal("cancel lost or sent recording")
		}
		h.deliveryMenu(t, "composer.send", false)
		r.menu.later.click.Click()
		h.frame()
		r.menu.dialog.confirm.click.Click()
		h.frame()
		msg := c.draft(h.chat).pending
		if msg == nil || msg.Schedule.At.IsZero() || (msg.Round != nil) != video || (msg.Voice != nil) == video || c.control.departure.chat != 0 {
			t.Fatalf("video=%v wrong recording %+v", video, msg)
		}
		waitFor(t, "sending recording", frame, func() bool { return !c.draft(h.chat).sending })
		if err := c.draft(h.chat).err; err != nil {
			t.Fatal(err)
		}
	}
}

func TestScheduledFilesSwitchChat(t *testing.T) {
	h := newComposerHarness(t)
	b := h.scheduledFiles(t, false, "photo")
	b.sendMenu.later.click.Click()
	h.frame()
	b.sendMenu.dialog.confirm.click.Click()
	h.chat = 5
	h.frame()
	if b.Shown() || b.sendMenu.dialog.modal.Shown() || h.p.composer.draft(2).pending != nil || h.p.composer.draft(5).pending != nil {
		t.Fatal("file dialog crossed chats")
	}
}

func TestScheduledStickerConfirmation(t *testing.T) {
	h := newComposerHarness(t)
	h.still = true
	c := h.p.composer
	c.confirmations = func() (bool, bool) { return true, true }
	page, err := c.source.(model.ComposerStore).Picker(t.Context(), model.PickerRequest{Tab: model.PickerStickers})
	if err != nil {
		t.Fatal(err)
	}
	item := page.Recent[0]
	c.chooseIn(layout.Context{Ops: new(op.Ops)}, model.PickerStickers, item)
	h.frame()
	h.deliveryMenu(t, "confirm.send", false)
	s := &c.sendConfirm
	if !s.sendMenu.open || c.draft(h.chat).pending != nil {
		t.Fatal("no menu over confirmation")
	}
	s.sendMenu.later.click.Click()
	h.frame()
	s.sendMenu.dialog.confirm.click.Click()
	h.frame()
	m := c.draft(h.chat).pending
	if m == nil || m.Schedule.At.IsZero() || m.Item == nil || m.Item.ID != item.ID {
		t.Fatalf("bad confirmed sticker: %+v", m)
	}
}

func TestScheduledInlineOptions(t *testing.T) {
	for _, online := range []bool{false, true} {
		h := newComposerHarness(t)
		h.chat = 2
		h.still = true
		h.frame()
		h.inlineQuery(t, "@demo_bot q")
		h.inlineMenuAt(t, "Фотография")
		action := "schedule.silent"
		if online {
			action = "schedule.online"
		}
		clickLabel(t, &h.router, localization.For("ru").T(action), 0)
		h.frame()
		m := h.p.composer.draft(h.chat).pending
		if m == nil || m.Inline == nil || m.Schedule.WhenOnline != online || m.Silent == online {
			t.Fatalf("wrong inline result: %+v", m)
		}
	}
}
