// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"reflect"
	"testing"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/model"
)

// richSample has every formatting a field keeps, a link written as it is, and
// the same custom emoji twice.
func richSample() model.Message {
	// "жир ссылка t.me/a 🔥🔥 код\nцитата"
	return model.Message{Key: model.MessageKey{ChatID: 100, MessageID: 1}, ContentRevision: 1, Text: "жир ссылка t.me/a 🔥🔥 код\nцитата", Entities: []model.Entity{
		{Kind: model.EntityBold, Offset: 0, Length: 10},
		{Kind: model.EntityURL, Offset: 4, Length: 6, URL: "https://example.com/"},
		{Kind: model.EntityURL, Offset: 11, Length: 6},
		{Kind: model.EntityEmoji, Offset: 18, Length: 2, DocumentID: 9},
		{Kind: model.EntityEmoji, Offset: 20, Length: 2, DocumentID: 9},
		{Kind: model.EntityCode, Offset: 23, Length: 3},
		{Kind: model.EntityQuote, Offset: 27, Length: 6, Collapsed: true},
	}}
}

// What is selected in a message, all of it and a part, has its formatting.
func TestSelectedRich(t *testing.T) {
	m := richSample()
	r := newEntityHarness(t, m, model.KindUser).row
	r.text.anchor, r.text.caret = 0, len([]rune(m.Text))
	want := model.EditableEntities(m)
	if got := r.selectedRich(); got.Text != m.Text || !reflect.DeepEqual(got.Entities, want) {
		t.Fatalf("all: %q %+v\nwant %+v", got.Text, got.Entities, want)
	}
	if got := menuRich(m); got.Text != m.Text || !reflect.DeepEqual(got.Entities, want) {
		t.Fatalf("the menu's: %q %+v", got.Text, got.Entities)
	}
	// From the middle of the link to the first emoji.
	r.text.anchor, r.text.caret = 19, 7
	want = []model.Entity{
		{Kind: model.EntityBold, Offset: 0, Length: 3},
		{Kind: model.EntityURL, Offset: 0, Length: 3, URL: "https://example.com/"},
		{Kind: model.EntityEmoji, Offset: 11, Length: 2, DocumentID: 9},
	}
	if got := r.selectedRich(); got.Text != "лка t.me/a 🔥" || !reflect.DeepEqual(got.Entities, want) {
		t.Fatalf("a part: %q %+v", got.Text, got.Entities)
	}
	m.Entities = append(m.Entities, model.Entity{Kind: model.EntitySpoiler, Offset: 0, Length: 10})
	r = newEntityHarness(t, m, model.KindUser).row
	r.text.anchor, r.text.caret = 0, 10
	if got := r.selectedRich(); len(got.Entities) != 0 || got.Text == m.Text[:len(got.Text)] {
		t.Fatalf("under a spoiler: %q %+v", got.Text, got.Entities)
	}
}

// Text copied from a message, then from the field itself, keeps its formatting
// in the field and in the caption of files; the same field takes other text as
// it is.
func TestPasteFormatting(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	d := c.draft(1)
	press := func(name key.Name) {
		t.Helper()
		h.router.Queue(key.Event{Name: name, Modifiers: key.ModShortcut, State: key.Press})
		h.frame()
	}
	clip := func() string {
		t.Helper()
		_, text, ok := h.router.WriteClipboard()
		if !ok {
			t.Fatal("nothing copied")
		}
		return string(text)
	}
	paste := func(text string) {
		t.Helper()
		press("V")
		h.router.ClipboardRequested()
		h.router.Queue(pasteData(clipboard.TypeText, text))
		h.frame()
	}
	h.click(150, 680)
	m := richSample()
	gtx := layout.Context{Ops: new(op.Ops), Source: h.router.Source()}
	copyRich(gtx, menuRich(m), nil)
	text := clip()
	want := model.EditableEntities(m)

	paste("до ")
	if len(d.entities) != 0 {
		t.Fatalf("other text got %+v", d.entities)
	}
	// Windows writes the ends of lines its own way.
	paste(text[:len(text)-len("\nцитата")] + "\r\nцитата")
	if d.text != "до "+m.Text || !reflect.DeepEqual(cutEntities(d.entities, 3, u16Len(d.text)), want) {
		t.Fatalf("pasted %q %+v", d.text, d.entities)
	}

	press("A")
	press("X")
	if d.text != "" || len(d.entities) != 0 {
		t.Fatalf("after cutting %q %+v", d.text, d.entities)
	}
	text = clip()
	b := &c.files
	b.addPaths(c, boxPaths(t, "photo"), false)
	waitFor(t, "ready files", h.draw, b.ready)
	h.frame()
	paste(text)
	if b.captionText != "до "+m.Text || !reflect.DeepEqual(cutEntities(b.captionEntities, 3, u16Len(b.captionText)), want) {
		t.Fatalf("caption %q %+v", b.captionText, b.captionEntities)
	}
}

// A link pasted in a link takes its place; formatting around stays.
func TestAddEntities(t *testing.T) {
	url := func(at, n int, to string) model.Entity {
		return model.Entity{Kind: model.EntityURL, Offset: at, Length: n, URL: to}
	}
	bold := model.Entity{Kind: model.EntityBold, Offset: 0, Length: 9}
	got := addEntities([]model.Entity{bold, url(0, 9, "a")}, []model.Entity{url(0, 3, "b"), {Kind: model.EntityBold, Length: 3}}, 3)
	if want := []model.Entity{bold, url(0, 3, "a"), url(3, 3, "b"), url(6, 3, "a")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}
