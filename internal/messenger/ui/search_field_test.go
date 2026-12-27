// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/layout"
	"gioui.org/widget"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// searchFields are the window's fields of search: each opens its place, with
// text in the field, and tells whether that text is searched still.
var searchFields = []struct {
	name string
	open func(t *testing.T, h *columnHarness) (field *widget.Editor, searched func() bool)
}{
	{"list", func(t *testing.T, h *columnHarness) (*widget.Editor, func() bool) {
		h.a.openSection(h.context(), section{kind: sectionSearch})
		h.frames(10)
		b := h.a.chats.search
		b.SetText("Анна")
		h.frames(40)
		return &b.field, func() bool { return len(h.a.chats.items) > 0 && b.Text() != "" }
	}},
	{"storage", func(t *testing.T, h *columnHarness) (*widget.Editor, func() bool) {
		h.a.openSection(h.context(), section{kind: sectionSettings})
		h.a.settings.show(settingsStorage)
		u := &h.a.settings.usage
		waitFor(t, "the usage", h.frame, func() bool { return u.snap != nil && u.filter != nil })
		u.filter.SetText("а")
		h.frames(30)
		// The field is under the cards of the usage.
		list := &h.a.settings.list
		waitFor(t, "the field in sight", h.frame, func() bool {
			for _, n := range semanticsOf(&h.router).labeled(h.a.catalog().T("chat.clear")) {
				if at := n.Desc.Bounds; at.Dy() > 20 && at.Max.Y < h.size.Y-20 {
					return true
				}
			}
			list.Position.Offset += 100
			return false
		})
		return &u.filter.field, func() bool { return u.query != "" }
	}},
	{"chat", func(t *testing.T, h *columnHarness) (*widget.Editor, func() bool) {
		h.a.open(chatPick{ID: 5})
		h.frames(10)
		p := h.a.history
		p.openChatSearch(h.context())
		s := &p.chatSearch
		s.field.SetText("Сообщение")
		h.frame()
		waitFor(t, "what the search found", h.frame, func() bool { return len(s.results) > 0 })
		return &s.field, func() bool { return s.query != "" || len(s.results) > 0 }
	}},
	{"forum", func(t *testing.T, h *columnHarness) (*widget.Editor, func() bool) {
		h.a.open(chatPick{ID: mockstore.DemoForum})
		h.frames(10)
		h.tap("Поиск сообщений")
		s := &h.a.forum.search
		s.field.SetText("Сообщение")
		waitFor(t, "what the search found", h.frame, func() bool { return len(s.found) > 0 })
		return &s.field, func() bool { return s.query != "" || len(s.found) > 0 }
	}},
	{"news", func(t *testing.T, h *columnHarness) (*widget.Editor, func() bool) {
		h.a.section = section{kind: sectionNews}
		p := &h.a.news
		waitFor(t, "the feed", h.frame, func() bool { return len(p.currentList().posts) > 0 })
		p.searchTag(h.context(), "Байкал")
		h.frames(40)
		return &p.field, func() bool { return p.query != "" }
	}},
	{"forward", func(t *testing.T, h *columnHarness) (*widget.Editor, func() bool) {
		f := h.forwardOf(5, isText)
		h.frames(20)
		f.search.SetText("а")
		h.frames(5)
		f.list.Position = layout.Position{First: 2}
		h.frame()
		all := len(h.a.history.forwardTargets(h.context(), h.a.catalog()))
		return &f.search, func() bool {
			return len(h.a.history.forwardTargets(h.context(), h.a.catalog())) <= all || f.list.Position.First != 0
		}
	}},
	{"emoji", func(t *testing.T, h *columnHarness) (*widget.Editor, func() bool) {
		h.a.open(chatPick{ID: 5})
		h.frames(10)
		c := h.a.history.composer
		c.pickerOpen, c.tab = true, model.PickerEmoji
		h.frames(20)
		c.search.SetText("кот")
		h.frames(40)
		return &c.search, func() bool { return c.query != "" }
	}},
}

// The button in a search field empties it and what it found, leaves the
// keyboard in it, and is there only while there is something to clear.
func TestSearchFieldsClear(t *testing.T) {
	for _, place := range searchFields {
		t.Run(place.name, func(t *testing.T) {
			h := newColumnHarness(t, image.Pt(1100, 760))
			label := h.a.catalog().T("chat.clear")
			field, searched := place.open(t, h)
			if !searched() || !h.shows(label) {
				t.Fatalf("searched %t, the button shows %t", searched(), h.shows(label))
			}
			h.tap(label)
			h.frames(3)
			if field.Len() != 0 || searched() {
				t.Errorf("left: %q, searched %t", field.Text(), searched())
			}
			if h.shows(label) {
				t.Error("the button stays in the empty field")
			}
			if !h.router.Source().Focused(field) {
				t.Error("the field lost the keyboard")
			}
		})
	}
}

// TestRenderSearchFields saves the search fields with text in them, the
// pointer over the button that clears it, in both themes, for looking at them.
//
//	SEARCH_FIELDS_PNG_DIR=/tmp/fields go test ./internal/messenger/ui -run RenderSearchFields
func TestRenderSearchFields(t *testing.T) { rendering(t, searchFieldsRender) }

func searchFieldsRender(t *testing.T) {
	dir := os.Getenv("SEARCH_FIELDS_PNG_DIR")
	if dir == "" {
		t.Skip("set SEARCH_FIELDS_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, screen := range []struct {
		name string
		size image.Point
		dark bool
	}{{"light", image.Pt(1100, 760), false}, {"dark", image.Pt(1100, 760), true}, {"phone", phoneSize, false}} {
		for _, place := range searchFields {
			h := newColumnHarness(t, screen.size)
			h.dark = screen.dark
			place.open(t, h)
			h.frames(30)
			hoverLabel(t, &h.router, h.a.catalog().T("chat.clear"))
			h.frames(30)
			img, err := renderSnapshot(&h.ops, h.size)
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(filepath.Join(dir, "search-field-"+place.name+"-"+screen.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
