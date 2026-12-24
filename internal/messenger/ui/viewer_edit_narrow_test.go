// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"gioui.org/io/input"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/photoedit"
)

// On the narrowest phones every button of the editor is in the window and none
// lies over another, and Undo, Redo and Cancel, which are elsewhere than in a wide
// window, do what they say.
func TestEditFitsPhone(t *testing.T) {
	h := newViewerEditHarness(t, anyPhoto)
	h.size = image.Pt(360, 640)
	e := h.load()
	l := localization.For("ru")
	fits := func(what string, labels ...string) {
		t.Helper()
		h.frame()
		h.frame()
		tree := semanticsOf(h.router)
		var found []input.SemanticNode
		for _, key := range append(labels, "editor.cancel", "editor.done", "editor.tip_crop", "editor.tip_paint") {
			n := tree.node(t, l.T(key))
			for _, other := range found {
				if n.Desc.Bounds.Overlaps(other.Desc.Bounds) {
					t.Errorf("%s: %q at %v lies over %q at %v", what, n.Desc.Label, n.Desc.Bounds, other.Desc.Label, other.Desc.Bounds)
				}
			}
			if !n.Desc.Bounds.In(image.Rectangle{Max: h.size}) {
				t.Errorf("%s: %q is at %v, out of the window", what, n.Desc.Label, n.Desc.Bounds)
			}
			found = append(found, n)
		}
	}
	bar := []string{"editor.tip_undo", "editor.tip_redo", "editor.tip_stickers", "editor.tip_text", "editor.tip_shapes"}
	fits("the brushes", append(bar, editToolTips[:]...)...)
	e.shapesOpen = true
	fits("the figures", append(bar, append(editShapeTips[:], "editor.tip_fill")...)...)
	e.shapesOpen = false
	e.mode = editCrop
	fits("the crop", "editor.tip_rotate", "editor.tip_flip", "editor.crop_free", "editor.crop_original", "editor.crop_square")
	e.mode = editPaint

	e.scene.Add(&photoedit.Element{Stroke: &photoedit.Stroke{Color: editPalette[2], Width: 4, Points: []photoedit.Point{{X: 1, Y: 1}}}})
	press := func(key string) {
		t.Helper()
		h.frame()
		clickControlLabel(t, h.router, semantic.Button, l.T(key), 0)
		h.frame()
		h.frame()
	}
	if press("editor.tip_undo"); len(e.scene.Elements) != 0 {
		t.Fatal("Undo left the stroke")
	}
	if press("editor.tip_redo"); len(e.scene.Elements) != 1 {
		t.Fatal("Redo did not bring the stroke back")
	}
	if press("editor.cancel"); e.send.dialog != editDialogDiscard {
		t.Fatalf("Cancel asked nothing, dialog %d", e.send.dialog)
	}
}
