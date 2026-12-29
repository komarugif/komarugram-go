// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"reflect"
	"testing"

	"komarugram/internal/messenger/model"
)

// gifBox is the box for the caption of a saved GIF, opened over a chat with
// text in its field.
func (h *composerHarness) gifBox(t *testing.T) *filesBox {
	t.Helper()
	h.still = true
	c := h.p.composer
	h.chat = 2
	h.frame()
	page, err := c.source.(model.ComposerStore).Picker(context.Background(), model.PickerRequest{Tab: model.PickerGIF})
	if err != nil || len(page.Items) == 0 {
		t.Fatal("no saved GIFs", err)
	}
	d := c.draft(2)
	d.editor.SetText("смотри")
	c.textChanged(d)
	d.entities = []model.Entity{{Kind: model.EntityBold, Length: 6}}
	c.pickerOpen, c.tab = true, model.PickerGIF
	c.captionGIF(h.p, page.Items[0])
	h.frame()
	h.frame()
	if !c.files.Shown() || c.files.gif == nil || c.pickerOpen {
		t.Fatal("the box did not open")
	}
	return &c.files
}

// A GIF goes with the caption, which began as the field's text, and sent it
// empties the field; the box cancelled leaves the field as it was.
func TestGIFWithCaption(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	b := h.gifBox(t)
	b.cancel.click.Click()
	waitFor(t, "the box closed", h.draw, func() bool { return !b.Shown() })
	if d := c.draft(2); b.gif != nil || d.editor.Text() != "смотри" || d.pending != nil {
		t.Fatalf("cancelled: GIF %v, field %q", b.gif, d.editor.Text())
	}

	b = h.gifBox(t)
	want := *b.gif
	// A file does not join it.
	b.addPaths(c, boxPaths(t, "photo"), false)
	if len(b.files) != 0 || b.gif == nil {
		t.Fatal("a file came in the GIF's box")
	}
	b.caption.Insert("!")
	h.frame()
	b.send.click.Click()
	h.frame()
	m := c.draft(2).pending
	if m == nil || m.Item == nil || m.Item.ID != want.ID || m.Files != nil || m.Text != "смотри!" ||
		!reflect.DeepEqual(m.Entities, []model.Entity{{Kind: model.EntityBold, Length: 6}}) {
		t.Fatalf("sent %+v", m)
	}
	waitFor(t, "the field emptied", h.draw, func() bool { return c.draft(2).editor.Text() == "" && !c.draft(2).sending })
	if len(c.draft(2).entities) != 0 {
		t.Fatal("formatting left in the field")
	}
}

// A GIF a bot found goes as the bot has it, without a caption, and one sent
// from the picker leaves the field alone.
func TestGIFWithoutCaption(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	b := h.gifBox(t)
	item := *b.gif
	b.close()
	h.frame()
	c.submit(2, model.OutgoingMessage{Item: &item})
	waitFor(t, "sent", h.draw, func() bool { return !c.draft(2).sending })
	if got := c.draft(2).editor.Text(); got != "смотри" {
		t.Fatalf("field %q", got)
	}
	item.Inline = &model.InlineChoice{}
	if c.canCaptionGIF(h.p, item) {
		t.Fatal("a bot's GIF offers a caption")
	}
}
