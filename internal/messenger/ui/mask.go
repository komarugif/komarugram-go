// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// maskFade multiplies what the innermost layer (paint.PushOpacity) has drawn
// in area by an opacity running from alpha1 at from to alpha2 at to, both
// points in the coordinates the area is in. It is called between
// paint.PushMask and its Pop, and leaves the layer outside area as it is.
func maskFade(ops *op.Ops, area image.Rectangle, from, to f32.Point, alpha1, alpha2 float32) {
	if area.Empty() {
		return
	}
	defer clip.Rect(area).Push(ops).Pop()
	paint.LinearGradientOp{
		Stop1:  from,
		Color1: color.NRGBA{A: alphaByte(alpha1)},
		Stop2:  to,
		Color2: color.NRGBA{A: alphaByte(alpha2)},
	}.Add(ops)
	paint.PaintOp{}.Add(ops)
}

func alphaByte(a float32) uint8 {
	return uint8(max(0, min(1, a))*255 + 0.5)
}
