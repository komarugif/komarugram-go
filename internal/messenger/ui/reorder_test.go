// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/op"
)

// TestChipDragPinsTheImmovableLinks is the drag of the links' chips: a chip
// let go past one that cannot move — a link not activated — settles before
// it, not after: the flow behind the chips, the done button among it, does
// not jump around the list as a chip is dragged over the inactive links.
func TestChipDragPinsTheImmovableLinks(t *testing.T) {
	const height = 32
	var router input.Router
	d := &chipDrag{}
	ops := new(op.Ops)
	// The chips are laid out in one line, 50 px wide, 60 px apart: the
	// drag takes a chip across the others by the pointer alone.
	frame := func(ids []string, active int) []string {
		settleBubble()
		ops.Reset()
		gtx := sharedContext(ops, image.Pt(400, 100))
		gtx.Source = router.Source()
		_, dropped := d.update(gtx, ids, active)
		if dropped != nil {
			ids = dropped
		}
		d.beginDraw()
		x := 0
		for i, id := range d.shown(ids) {
			rect := image.Rect(x, 0, x+50, height)
			if d.dragging == "" {
				d.place(id, rect)
			}
			d.area(gtx, id, rect, active > 1 && i < active)
			x += 60
		}
		router.Frame(ops)
		return ids
	}
	drag := func(ids []string, active int, from float32, moves ...float32) []string {
		t.Helper()
		ids = frame(ids, active) // the places the press is taken on
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(from, 10)})
		ids = frame(ids, active)
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(from+6, 10)})
		ids = frame(ids, active) // the drag takes the chip
		for _, x := range moves {
			router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, 10)})
			ids = frame(ids, active)
		}
		to := moves[len(moves)-1]
		router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(to, 10)})
		ids = frame(ids, active)
		return ids
	}

	// The chip dragged past the inactive one settles between the movable
	// chips, before the inactive one; the flow after the chips — the
	// done button — does not jump to another line.
	ids := drag([]string{"a", "b", "off"}, 2, 10, 75, 200)
	if !slices.Equal(ids, []string{"b", "a", "off"}) {
		t.Fatalf("the chip let go past the inactive one: %v", ids)
	}

	// The lone active link of the demo: dragged however far past the
	// inactive one, it stays before it.
	ids = drag([]string{"a", "off"}, 1, 10, 200)
	if !slices.Equal(ids, []string{"a", "off"}) {
		t.Fatalf("the lone active link moved past the inactive one: %v", ids)
	}

	// A drag back puts the chip where it was let go among the movable
	// ones only.
	ids = drag([]string{"a", "b", "off"}, 2, 70, 10)
	if !slices.Equal(ids, []string{"b", "a", "off"}) {
		t.Fatalf("the chip dragged over another movable one: %v", ids)
	}
}
