// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// A marquee's text rests at its start for marqueePause, then runs left at
// marqueeSpeed until its next copy, marqueeGap after it, stands where it
// began, and rests again.
const (
	marqueePause = 2 * time.Second
	marqueeSpeed = 30 // dp a second
	marqueeGap   = 48 // dp
	// marqueeFade is how wide the text fades out at an edge it is cut at:
	// the right one, and the left one while it runs.
	marqueeFade = 16 // dp
)

// marquee is a line of text that runs across its width when it does not fit
// in it, as the title of the song in the music player does. Text that fits,
// or animations turned off, draw as a label of one line, cut with an
// ellipsis.
type marquee struct {
	text  string
	width int
	// start is when the text began to rest at its start, for the first
	// time since it or the width changed.
	start time.Time
}

func (m *marquee) Layout(gtx layout.Context, txt string, style token.Typestyle, color token.MatColor) layout.Dimensions {
	avail := gtx.Constraints.Max.X
	measure := gtx
	measure.Constraints = layout.Constraints{Max: image.Pt(1<<24, gtx.Constraints.Max.Y)}
	rec := op.Record(gtx.Ops)
	dims := label(measure, txt, style, color, 1)
	call := rec.Stop()
	if dims.Size.X <= avail || gtx.Now.IsZero() || !wdk.AnimationsEnabled(gtx) {
		m.start = time.Time{}
		return label(gtx, txt, style, color, 1)
	}
	if m.start.IsZero() || txt != m.text || avail != m.width {
		m.text, m.width, m.start = txt, avail, gtx.Now
	}
	period := dims.Size.X + gtx.Dp(marqueeGap)
	speed := float64(gtx.Dp(marqueeSpeed))
	run := time.Duration(float64(period) / speed * float64(time.Second))
	at := gtx.Now.Sub(m.start) % (marqueePause + run)
	x := 0
	if at < marqueePause {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(marqueePause - at)})
	} else {
		x = int((at - marqueePause).Seconds() * speed)
		gtx.Execute(op.InvalidateCmd{})
	}
	size := image.Pt(avail, dims.Size.Y)
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	// The text is drawn once into a layer, and the layer's edges are
	// masked out with gradients of opacity.
	layer := paint.PushOpacity(gtx.Ops, 1)
	for _, left := range []int{-x, period - x} {
		if left < size.X && left+dims.Size.X > 0 {
			off := op.Offset(image.Pt(left, 0)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
		}
	}
	// The left edge fades as the text leaves its rest, and not once the
	// next copy comes to it: as wide as the text has run, or has left to.
	fade := min(gtx.Dp(marqueeFade), avail/4)
	left := max(0, min(fade, x, period-x))
	right := avail - fade
	mask := paint.PushMask(gtx.Ops)
	maskFade(gtx.Ops, image.Rect(0, 0, left, size.Y), f32.Pt(0, 0), f32.Pt(float32(left), 0), 0, 1)
	maskFade(gtx.Ops, image.Rect(right, 0, avail, size.Y), f32.Pt(float32(right), 0), f32.Pt(float32(avail), 0), 1, 0)
	mask.Pop()
	layer.Pop()
	return layout.Dimensions{Size: size, Baseline: dims.Baseline}
}
