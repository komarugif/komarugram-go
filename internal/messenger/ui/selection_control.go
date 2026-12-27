// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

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
	return c.selection.AnimateFor(gtx, wdk.AnimationSelection, boolFloat(picked))
}

func (c *selectionControl) mark(gtx layout.Context, picked bool) layout.Dimensions {
	d := gtx.Dp(22)
	return selectionMarkAt(gtx, d, c.progress(gtx, picked))
}

// selectionMarkAt is selectionMark on its way between not picked, 0, and
// picked, 1.
func selectionMarkAt(gtx layout.Context, d int, t float32) layout.Dimensions {
	markChange(gtx, d, t, func(gtx layout.Context, picked bool) { selectionMark(gtx, d, picked) })
	return layout.Dimensions{Size: image.Pt(d, d)}
}

// markChange draws a round mark d wide on its way between not picked, 0, and
// picked, 1: the empty one fades as the one with the check grows over it.
func markChange(gtx layout.Context, d int, t float32, mark func(gtx layout.Context, picked bool)) {
	if t <= 0 || t >= 1 {
		mark(gtx, t >= 1)
		return
	}
	fade := paint.PushOpacity(gtx.Ops, 1-t)
	mark(gtx, false)
	fade.Pop()
	center := float32(d) / 2
	defer op.Affine(f32.AffineId().Scale(f32.Pt(center, center), f32.Pt(t, t))).Push(gtx.Ops).Pop()
	mark(gtx, true)
}

// selectionFading is the time a selection fades in or out in, evenly: the
// standard easing shows most of it in the first frames, as a jump.
const selectionFading = token.DurationShort4

// messageFading is the same for a message of a chat, twice as fast.
const messageFading = token.DurationShort2

var selectionEasing = token.Easing{X1: 0, Y1: 0, X2: 1, Y2: 1}

// selectionFade is how much of its selection a row shows: the tint over it
// comes and goes. A row not in sight a frame ago has it at once.
type selectionFade struct {
	seen  inSight
	shown wdk.FloatTween
	// value is what the last step told.
	value float32
}

func (f *selectionFade) step(gtx layout.Context, selected bool, fading time.Duration) float32 {
	if !f.seen.next(gtx) {
		f.shown = wdk.FloatTween{}
	}
	f.shown.Duration, f.shown.Easing = fading, &selectionEasing
	f.value = f.shown.AnimateFor(gtx, wdk.AnimationSelection, boolFloat(selected))
	return f.value
}

// selectionTint is the color under a selected row, shown so much.
func selectionTint(gtx layout.Context, shown float32, size image.Point) {
	if shown > 0 {
		fillRect(gtx, scheme(gtx).Primary.Color.SetOpacity(token.OpacityLevel(.13*shown)), size)
	}
}

// tileSelection is the mark of a tile, which it has while anything around it
// is selected: the mark fades in and out, and its check comes and goes.
type tileSelection struct {
	seen          inSight
	shown, picked wdk.FloatTween
	// was is whether the tile was picked while the mark was there: with the
	// selection cleared, the mark leaves as it was.
	was bool
	// value is how much of the mark the last step showed.
	value float32
}

// step tells how much of the mark shows, and of its check.
func (s *tileSelection) step(gtx layout.Context, selecting, picked bool) (shown, check float32) {
	if !s.seen.next(gtx) {
		s.shown, s.picked = wdk.FloatTween{}, wdk.FloatTween{}
	}
	s.shown.Duration, s.shown.Easing, s.picked.Duration = selectionFading, &selectionEasing, token.DurationShort3
	shown = s.shown.AnimateFor(gtx, wdk.AnimationSelection, boolFloat(selecting))
	s.value = shown
	switch {
	case selecting:
		s.was = picked
	case shown == 0:
		// Gone: the next selection starts with no check.
		s.was, s.picked = false, wdk.FloatTween{}
	}
	return shown, s.picked.AnimateFor(gtx, wdk.AnimationSelection, boolFloat(s.was))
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
