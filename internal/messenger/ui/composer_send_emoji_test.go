// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"gioui.org/io/key"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// emojiBox is the box of files with the picker open beside it.
func (h *composerHarness) emojiBox(t *testing.T) *filesBox {
	t.Helper()
	h.still = true
	c := h.p.composer
	c.pickerOpen = false
	h.chat = 2
	h.frame()
	b := &c.files
	b.addPaths(c, boxPaths(t, "photo"), false)
	waitFor(t, "ready files", h.draw, b.ready)
	b.setCaption("смотри: ", []model.Entity{{Kind: model.EntityBold, Offset: 0, Length: 6}})
	h.frame()
	b.emoji.toggle.click.Click()
	waitFor(t, "the picker", h.draw, func() bool {
		return b.emoji.drawn && b.emoji.picker.pageLoaded
	})
	return b
}

// An emoji chosen beside the box goes in its caption, a custom one with what
// it is, and the message has both that and the formatting.
func TestBoxEmojiInCaption(t *testing.T) {
	h := newComposerHarness(t)
	b := h.emojiBox(t)
	c := h.p.composer
	if rows := b.emoji.picker.pickerRows(400, 40, localization.For("ru")); len(rows) == 0 {
		t.Fatal("no emoji")
	}
	gtx := layout.Context{Now: h.now}
	b.emoji.picker.choose(gtx, model.PickerItem{ID: "emoji/x", Emoji: "🙂"})
	b.emoji.picker.choose(gtx, model.PickerItem{ID: "document/9", Emoji: "🔥", Custom: true, DocumentID: 9})
	h.frame()
	if got := b.caption.Text(); got != "смотри: 🙂🔥" || !b.emoji.shown {
		t.Fatalf("caption %q", got)
	}
	if c.draft(h.chat).editor.Text() != "" || c.draft(h.chat).pending != nil {
		t.Fatal("the emoji went elsewhere")
	}
	b.send.click.Click()
	h.frame()
	m := c.draft(h.chat).pending
	if m == nil || m.Text != "смотри: 🙂🔥" || len(m.Entities) != 2 || m.Entities[0].Kind != model.EntityBold ||
		m.Entities[1].Kind != model.EntityEmoji || m.Entities[1].DocumentID != 9 || m.Entities[1].Offset != 10 || m.Entities[1].Length != 2 {
		t.Fatalf("sent %+v", m)
	}
}

// Escape, and a click beside the box, close the picker first, then the box.
func TestBoxEmojiCloses(t *testing.T) {
	h := newComposerHarness(t)
	b := h.emojiBox(t)
	for _, away := range []func(){
		func() { h.router.Queue(key.Event{Name: key.NameEscape, State: key.Press}) },
		func() { b.modal.scrim.Click() },
	} {
		if !b.emoji.shown {
			b.emoji.toggle.click.Click()
			h.frame()
		}
		away()
		h.frame()
		h.frame()
		if b.emoji.shown || !b.Shown() || b.modal.closing {
			t.Fatal("the picker did not close alone")
		}
	}
	h.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	waitFor(t, "the box closed", h.draw, func() bool { return !b.Shown() })
}

// The picker is beside the box where both fit, and over it, clear of the
// caption, where they do not.
func TestBoxEmojiPlace(t *testing.T) {
	for _, size := range []image.Point{{1100, 720}, {680, 720}, {380, 760}} {
		h := newComposerHarness(t)
		h.size = size
		b := h.emojiBox(t)
		h.frame()
		gtx := h.uploadContext()
		gtx.Metric.PxPerDp, gtx.Metric.PxPerSp = 1, 1
		rect, shift := b.placeBoxEmoji(gtx, size)
		card := image.Rectangle{Max: image.Pt(b.modal.height.width, b.modal.height.value)}
		card = card.Add(size.Sub(card.Max).Div(2)).Add(image.Pt(shift, 0))
		if !rect.In(image.Rectangle{Max: size}) || !card.In(image.Rectangle{Max: size}) {
			t.Fatalf("%v: picker %v, box %v", size, rect, card)
		}
		if beside := size.X == 1100; beside != (shift != 0) || beside && rect.Overlaps(card) {
			t.Fatalf("%v: picker %v, box %v", size, rect, card)
		}
		if shift == 0 && (rect.Max.Y > card.Min.Y+b.captionTop || rect.Dy() < 200) {
			t.Fatalf("%v: picker %v over the caption at %d", size, rect, card.Min.Y+b.captionTop)
		}
	}
}
