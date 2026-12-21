// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
)

// selectionControl owns the click and animation of one selectable item.
// A category uses its whole row as the surface. Files and chats have
// another action on the row, so only the round button toggles selection.
type selectionControl struct {
	surface
	selection wdk.FloatTween
}

func (c *selectionControl) progress(gtx layout.Context, picked bool) float32 {
	c.selection.Duration = token.DurationShort3
	return c.selection.AnimateFor(gtx, wdk.AnimationCheckboxSlider, boolFloat(picked))
}

func (c *selectionControl) mark(gtx layout.Context, picked bool) layout.Dimensions {
	d := gtx.Dp(22)
	t := c.progress(gtx, picked)
	if t == 0 || t == 1 {
		return selectionMark(gtx, d, t == 1)
	}
	fade := paint.PushOpacity(gtx.Ops, 1-t)
	selectionMark(gtx, d, false)
	fade.Pop()
	center := float32(d) / 2
	defer op.Affine(f32.AffineId().Scale(f32.Pt(center, center), f32.Pt(t, t))).Push(gtx.Ops).Pop()
	return selectionMark(gtx, d, true)
}

const selectionButtonSize = 40

func (c *selectionControl) button(gtx layout.Context, title string, picked bool) layout.Dimensions {
	d := gtx.Dp(selectionButtonSize)
	size := image.Pt(d, d)
	sc := scheme(gtx)
	style := surfaceStyle{radius: d / 2, background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: title, role: semantic.CheckBox, checkable: true, selected: picked}
	return c.surface.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return c.mark(gtx, picked) })
	})
}
