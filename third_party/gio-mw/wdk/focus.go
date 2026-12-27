// SPDX-License-Identifier: Unlicense OR MIT

package wdk

import (
	"image"

	"gio-mw/token"

	"gioui.org/gesture"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// FocusRingWidth is how thick the mark of the keyboard's focus is.
const FocusRingWidth = unit.Dp(2)

// FocusRing marks the element of area and radius as the one the keyboard is
// on: a line along its edge, inside it, so that neither its size changes nor
// a list or a card cuts the mark. col is the color of what the element
// shows, which reads on its background whatever that is.
func FocusRing(gtx layout.Context, area image.Rectangle, radius int, col token.MatColor) {
	width := max(gtx.Dp(FocusRingWidth), 1)
	if area.Dx() <= 2*width || area.Dy() <= 2*width {
		return
	}
	// The stroke is drawn on both sides of its path.
	box := Box{
		Shape:       UniformCornerShapes(CornerShape{Kind: CornerKindRound, Size: float32(radius)}),
		StartPoint:  area.Min,
		EndPoint:    area.Max,
		StrokeWidth: float32(width),
	}
	paint.FillShape(gtx.Ops, col.AsNRGBA(), box.Stroke(gtx))
}

// ClickArea takes the clicks beside something over the rest of a window, to
// close it: a dialog's scrim, a menu's surroundings. Unlike a
// widget.Clickable it never has the keyboard's focus, which Tab would bring
// to something that cannot show it.
type ClickArea struct {
	click gesture.Click
	asked bool
}

// Click makes the area clicked, as a program does.
func (a *ClickArea) Click() { a.asked = true }

// Clicked reports whether the area was clicked since the last call.
func (a *ClickArea) Clicked(gtx layout.Context) bool {
	clicked := a.asked
	a.asked = false
	for {
		e, ok := a.click.Update(gtx.Source)
		if !ok {
			return clicked
		}
		clicked = clicked || e.Kind == gesture.KindClick
	}
}

// Layout makes size of the current position the area.
func (a *ClickArea) Layout(gtx layout.Context, size image.Point) {
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	a.click.Add(gtx.Ops)
}
