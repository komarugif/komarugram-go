// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/model"
)

// buttons counts the buttons labelled so.
func (h *viewerHarness) buttons(label string) int {
	h.frame()
	return len(semanticsOf(&h.router).controls(semantic.Button, label))
}

func (h *viewerHarness) press(label string) {
	h.t.Helper()
	h.frame()
	clickLabel(h.t, &h.router, label, 0)
	h.frame()
	h.frame()
}

// A phone's bar keeps what is pressed most and leaves the rest to a menu, whose
// rows do what the buttons did. Escape, which Android's Back is, and a press
// beside it close the menu, not the viewer. A wide window has all the buttons.
func TestViewerMore(t *testing.T) {
	h := newSwipeHarness(t, image.Pt(411, 860))
	h.animate = true
	v := h.viewer
	// Two buttons need no menu: the title has room enough.
	if h.buttons("Copy") != 1 || h.buttons("More") != 0 {
		t.Fatal("two buttons went into a menu")
	}
	v.popout = func(int64, model.Message, mediaList) {}
	if h.buttons("Copy") != 0 || h.buttons("Save to Pictures") != 0 {
		t.Fatal("a phone's bar has the buttons of the menu")
	}
	h.press("More")
	if h.key(key.NameEscape); v.more.open || !v.open || !v.blocksInput() {
		t.Fatalf("Escape: menu open %v, viewer open %v", v.more.open, v.open)
	}
	h.press("More")
	if h.click(60, 500); v.more.open || !v.blocksInput() || v.current != 150 {
		t.Fatalf("a press beside: menu open %v, viewer open %v, at %d", v.more.open, v.open, v.current)
	}
	h.press("More")
	if h.press("Copy"); v.more.open || v.kept == nil {
		t.Fatalf("the row: menu open %v, copied %v", v.more.open, v.kept != nil)
	}
	h.press("More")
	h.size = image.Pt(800, 600)
	h.frame()
	if h.buttons("More") != 0 || h.buttons("Copy") != 1 || v.more.open {
		t.Fatal("a wide window still has the menu")
	}
}
