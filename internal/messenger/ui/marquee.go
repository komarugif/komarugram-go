// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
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
	// marqueeSteps is how many strips draw the fade.
	marqueeFade  = 16 // dp
	marqueeSteps = 8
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
	text := func(area image.Rectangle, opacity float32) {
		defer clip.Rect(area).Push(gtx.Ops).Pop()
		if opacity < 1 {
			defer paint.PushOpacity(gtx.Ops, opacity).Pop()
		}
		for _, left := range []int{-x, period - x} {
			if left < area.Max.X && left+dims.Size.X > area.Min.X {
				off := op.Offset(image.Pt(left, 0)).Push(gtx.Ops)
				call.Add(gtx.Ops)
				off.Pop()
			}
		}
	}
	// Gio has no mask of opacity: the edges fade in strips, each drawn a
	// little fainter than the one inside it.
	// The left edge fades as the text leaves its rest, and not once the
	// next copy comes to it: as wide as the text has run, or has left to.
	fade := min(gtx.Dp(marqueeFade), avail/4)
	left := max(0, min(fade, x, period-x))
	right := avail - fade
	text(image.Rect(left, 0, right, size.Y), 1)
	for i := range marqueeSteps {
		opacity := 1 - (float32(i)+0.5)/marqueeSteps
		if left > 0 {
			text(image.Rect(left-left*(i+1)/marqueeSteps, 0, left-left*i/marqueeSteps, size.Y), opacity)
		}
		text(image.Rect(right+fade*i/marqueeSteps, 0, right+fade*(i+1)/marqueeSteps, size.Y), opacity)
	}
	return layout.Dimensions{Size: size, Baseline: dims.Baseline}
}
