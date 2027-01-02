// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strconv"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/model"
)

// The counters of a chat move as Telegram's WebK has them: a badge pops in
// and shrinks away (its dialog-badge-transition), and a count that changes in
// sight rolls to the new one digit by digit (AnimatedCounter), upwards as it
// grows. What was not in sight a frame ago is just there.

const (
	badgePop  = 250 * time.Millisecond
	badgeRoll = 200 * time.Millisecond
)

var (
	// badgePopEasing goes past its end, and comes back to it.
	badgePopEasing    = token.Easing{X1: .35, Y1: .35, X2: .47, Y2: 1.34}
	badgeShrinkEasing = token.Easing{X1: .35, Y1: .35, X2: .7, Y2: 1}
	badgeRollEasing   = token.Easing{X1: .42, Y1: 0, X2: .58, Y2: 1}
)

const frameNumberKey = "komarugram/ui.frame"

// withFrameNumber tells the frame's number, which counts the window's.
func withFrameNumber(gtx layout.Context, n *uint64) {
	*n++
	if gtx.Values != nil {
		gtx.Values[frameNumberKey] = n
	}
}

// inSight keeps whether what holds it was drawn in the frame before.
type inSight struct {
	frame uint64
	known bool
}

// next takes the frame of gtx, and tells whether the one before was drawn
// too. Frames without a number follow one another.
func (s *inSight) next(gtx layout.Context) bool {
	var now uint64
	if n, ok := gtx.Values[frameNumberKey].(*uint64); ok {
		now = *n
	}
	was := s.known && now-s.frame <= 1
	s.known, s.frame = true, now
	return was
}

// badgePopping is a badge that comes and goes.
type badgePopping struct {
	on          bool
	from, shown float32
	start       time.Time
	moving      bool
}

// step tells how large the badge is, of its size, and how opaque; snap has it
// there, or not, at once.
func (b *badgePopping) step(gtx layout.Context, on, snap bool) (scale, opacity float32) {
	snap = snap || !wdk.AnimationEnabled(gtx, wdk.AnimationCounter)
	if snap {
		b.on, b.shown, b.moving = on, boolFloat(on), false
	} else if on != b.on {
		b.on, b.from, b.start, b.moving = on, b.shown, gtx.Now, true
	}
	if b.moving {
		t := float64(gtx.Now.Sub(b.start)) / float64(badgePop)
		easing := &badgeShrinkEasing
		if on {
			easing = &badgePopEasing
		}
		b.shown = b.from + (boolFloat(on)-b.from)*float32(easing.Ease(t))
		if b.moving = t < 1; b.moving {
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if !on {
		return b.shown, min(b.shown, 1)
	}
	return b.shown, 1
}

// draw draws what is of size at right, its top right corner, as large as step
// told.
func (b *badgePopping) draw(gtx layout.Context, right, size image.Point, scale, opacity float32, call op.CallOp) {
	if scale <= 0 {
		return
	}
	defer op.Offset(image.Pt(right.X-size.X, right.Y)).Push(gtx.Ops).Pop()
	if scale != 1 {
		center := layout.FPt(size).Mul(.5)
		defer op.Affine(f32.AffineId().Scale(center, f32.Pt(scale, scale))).Push(gtx.Ops).Pop()
	}
	if opacity < 1 {
		defer paint.PushOpacity(gtx.Ops, opacity).Pop()
	}
	call.Add(gtx.Ops)
}

// rollingCount is the count of a badge, which rolls to a new one.
type rollingCount struct {
	count int
	was   string
	grows bool
	start time.Time
}

func badgeText(count int) string {
	if count > 999 {
		return "999+"
	}
	return strconv.Itoa(count)
}

// layout draws a badge of count, as drawBadge does, on its way from the last
// count; snap has it there at once.
func (r *rollingCount) layout(gtx layout.Context, count int, snap bool, background, foreground token.MatColor) image.Point {
	text := badgeText(count)
	if snap || r.count == 0 || !wdk.AnimationEnabled(gtx, wdk.AnimationCounter) {
		r.count, r.was = count, ""
	} else if count != r.count {
		if old := badgeText(r.count); old != text {
			r.was, r.grows, r.start = old, count > r.count, gtx.Now
		}
		r.count = count
	}
	t := float32(1)
	if r.was != "" {
		t = float32(badgeRollEasing.Ease(float64(gtx.Now.Sub(r.start)) / float64(badgeRoll)))
	}
	if t >= 1 {
		r.was = ""
		return drawBadge(gtx, image.Point{}, count, background, foreground)
	}
	gtx.Execute(op.InvalidateCmd{})

	type digit struct {
		size image.Point
		call op.CallOp
	}
	digits := func(text string) (out []digit) {
		for _, c := range text {
			macro := op.Record(gtx.Ops)
			dgtx := gtx
			dgtx.Constraints.Min = image.Point{}
			dims := label(dgtx, string(c), token.TypestyleLabelSmallEmphasized, foreground, 1)
			out = append(out, digit{dims.Size, macro.Stop()})
		}
		return out
	}
	from, to := digits(r.was), digits(text)
	n := max(len(from), len(to))
	widths := make([]float32, n)
	wide := float32(0)
	for i := range widths {
		var a, b digit
		if i < len(from) {
			a = from[i]
		}
		if i < len(to) {
			b = to[i]
		}
		widths[i] = float32(a.size.X) + float32(b.size.X-a.size.X)*t
		wide += widths[i]
	}
	height := gtx.Dp(markBadge)
	size := image.Pt(max(height, int(wide+.5)+gtx.Dp(10)), height)
	defer clip.UniformRRect(image.Rectangle{Max: size}, height/2).Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, background.AsNRGBA())
	// The new digits come from below as the count grows.
	way := float32(height)
	if !r.grows {
		way = -way
	}
	draw := func(d digit, x, width, shift, opacity float32) {
		at := f32.Pt(x+(width-float32(d.size.X))/2, float32((height-d.size.Y)/2)+shift)
		defer op.Affine(f32.AffineId().Offset(at)).Push(gtx.Ops).Pop()
		defer paint.PushOpacity(gtx.Ops, opacity).Pop()
		d.call.Add(gtx.Ops)
	}
	old, now := []rune(r.was), []rune(text)
	x := (float32(size.X) - wide) / 2
	for i, width := range widths {
		if i < len(old) && i < len(now) && old[i] == now[i] {
			draw(to[i], x, width, 0, 1)
		} else {
			if i < len(from) {
				draw(from[i], x, width, -way*t, 1-t)
			}
			if i < len(to) {
				draw(to[i], x, width, way*(1-t), t)
			}
		}
		x += width
	}
	return size
}

// rowMarks is what the row of a chat, or of a topic, has at its end: what is
// unread in it, or the pin of one with nothing unread, and the badge of an
// unread mention or reaction.
type rowMarks struct {
	unread                 int
	reminder               bool
	background, foreground token.MatColor
	pinned                 bool
	pin                    token.MatColor
	mark                   model.UnreadMark
	marked, markMuted      bool
	// gap is the room between the two.
	gap int
}

// rowBadges are the badges of a row on their way.
type rowBadges struct {
	seen              inSight
	unread, pin, mark badgePopping
	count             rollingCount
	kind              model.UnreadMark
	// markAt is how far from the end the mark is, on its way there as the
	// counter beside it comes or goes.
	markAt wdk.FloatTween
	markTo int
}

// layout draws m with its top right corner at right, and returns the room it
// takes of the row. What leaves the row takes none: it is in the call, to be
// drawn over what takes its room.
func (b *rowBadges) layout(gtx layout.Context, right image.Point, m rowMarks) (taken int, leaving op.CallOp) {
	snap := !b.seen.next(gtx)
	type drawing struct {
		b              *badgePopping
		at, size       image.Point
		scale, opacity float32
		call           op.CallOp
	}
	var drawn [3]drawing
	add := func(i int, p *badgePopping, on bool, at int, draw func(layout.Context) image.Point) image.Point {
		scale, opacity := p.step(gtx, on, snap)
		if scale <= 0 && !on {
			return image.Point{}
		}
		macro := op.Record(gtx.Ops)
		size := draw(gtx)
		drawn[i] = drawing{p, image.Pt(right.X-at, right.Y), size, scale, opacity, macro.Stop()}
		return size
	}
	// A badge comes with its count, not with a roll from the one it left by.
	still := snap || m.unread <= 0 || !b.unread.on
	count := m.unread
	if count <= 0 {
		count = max(b.count.count, 1)
	}
	if size := add(0, &b.unread, m.unread > 0, 0, func(gtx layout.Context) image.Point {
		return b.count.layout(gtx, count, still, m.background, m.foreground)
	}); m.unread > 0 {
		taken = size.X
	}
	pinned := (m.pinned || m.reminder) && m.unread <= 0
	if size := add(1, &b.pin, pinned, 0, func(gtx layout.Context) image.Point {
		if m.reminder {
			px := gtx.Dp(14)
			fillRounded(gtx, m.background, image.Pt(px, px), px/2)
			return image.Pt(px, px)
		}
		px := gtx.Dp(16)
		return drawPin(gtx, px, m.pin).Size
	}); pinned {
		taken = size.X
	}
	if m.marked {
		at := taken
		if at > 0 {
			at += m.gap
		}
		if m.mark != b.kind {
			// Another badge, which comes anew.
			b.kind, b.mark = m.mark, badgePopping{}
		}
		if snap || b.mark.shown <= 0 {
			b.markAt = wdk.FloatTween{}
		}
		b.markTo = at
	}
	at := int(b.markAt.AnimateFor(gtx, wdk.AnimationCounter, float32(b.markTo)) + .5)
	if size := add(2, &b.mark, m.marked, at, func(gtx layout.Context) image.Point {
		d := drawMarkBadge(gtx, image.Pt(gtx.Dp(markBadge), 0), b.kind, m.markMuted)
		return image.Pt(d, d)
	}); m.marked {
		taken = b.markTo + size.X
	}
	for _, d := range drawn {
		if d.b != nil && d.b.on {
			d.b.draw(gtx, d.at, d.size, d.scale, d.opacity, d.call)
		}
	}
	macro := op.Record(gtx.Ops)
	for _, d := range drawn {
		if d.b != nil && !d.b.on {
			d.b.draw(gtx, d.at, d.size, d.scale, d.opacity, d.call)
		}
	}
	return taken, macro.Stop()
}
