// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"sync"
	"time"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/model"
)

// A zero outline is the regular full-size circle. In a shaped recording
// Telegram reserves a little space even during the circular parts.
type roundOutline [4]float64

// outlineAt evaluates the event log at the displayed frame. Replaying the
// bounded log also handles seeks and changes in mid-transition. Posters
// have no clock and use the events through PTS zero.
func outlineAt(media *model.MessageMedia, at time.Duration, scale uint32) roundOutline {
	if media == nil || len(media.RoundShapes) == 0 {
		return roundOutline{}
	}
	now := math.Round(at.Seconds() * float64(scale))
	from, target := roundOutline{1}, roundOutline{1}
	var start float64
	instant := true
	evaluate := func(ticks float64) roundOutline {
		if instant || scale == 0 || ticks-start >= float64(scale) {
			return target
		}
		// Telegram's shape spring has a 460 ms period and 0.64 damping.
		const omega = 2 * math.Pi / .46
		const decay = .64 * omega
		damped := math.Sqrt(omega*omega - decay*decay)
		t := (ticks - start) / float64(scale)
		residual := math.Exp(-decay*t) * (math.Cos(damped*t) + decay/damped*math.Sin(damped*t))
		out := target
		for i := range out {
			out[i] += (from[i] - target[i]) * residual
		}
		return out
	}
	for _, e := range media.RoundShapes {
		tick := float64(e.PTS)
		if tick > now {
			break
		}
		if int(e.Shape) >= len(target) {
			continue
		}
		from = evaluate(tick)
		start, instant = tick, e.Instant
		target = roundOutline{}
		target[e.Shape] = 1
	}
	return evaluate(now)
}

// roundCurves is how many curves an outline is. Knots every ten degrees
// fall where the hexagon's arcs meet its sides, and keep every shape within
// a sixth of a pixel of Telegram's on a picture of 480.
const roundCurves = 36

// roundCurve is a quadratic Bézier curve of each shape around the origin,
// from the end of the one before.
type roundCurve [4]struct{ ctrl, to f32.Point }

// roundRadius is the radius of a shape of Telegram 7.6, whose circle has 1,
// at an angle clockwise from the top, as the player's seek position.
func roundRadius(shape model.RoundShape, angle float64) float64 {
	switch shape {
	case model.RoundHeart:
		var r float64
		for k, c := range [...]float64{.9771, -.0183, -.0692, -.0838, -.0051, -.0208, -.0020, -.0116, .0001, -.0057, .0002, -.0032, -.0004} {
			r += c * math.Cos(float64(k)*angle)
		}
		return r
	case model.RoundHexagon:
		const corner, apothem = .3515, .9581
		const half = math.Pi / 6
		center := (apothem - corner) / math.Cos(half)
		delta := math.Abs(math.Remainder(angle, 2*half))
		if delta < math.Atan2(corner*math.Sin(half), center+corner*math.Cos(half)) {
			across := center * math.Sin(delta)
			return center*math.Cos(delta) + math.Sqrt(corner*corner-across*across)
		}
		return apothem / math.Cos(half-delta)
	case model.RoundSquircle:
		const power = 3.48
		x, y := math.Sincos(angle)
		return .93 * math.Pow(math.Pow(math.Abs(x), power)+math.Pow(math.Abs(y), power), -1/power)
	}
	return 1
}

// roundTable holds the curves of the shapes. The radii of a transition are
// a weighted mean of the shapes', and so are the points of its curves: no
// outline is computed again for a frame.
var roundTable = sync.OnceValue(func() *[roundCurves]roundCurve {
	table := new([roundCurves]roundCurve)
	for i := range table {
		for shape := range table[i] {
			at := func(knot float64) f32.Point {
				angle := knot * 2 * math.Pi / roundCurves
				x, y := math.Sincos(angle)
				r := roundRadius(model.RoundShape(shape), angle)
				return f32.Pt(float32(r*x), float32(-r*y))
			}
			from, middle, to := at(float64(i)), at(float64(i)+.5), at(float64(i)+1)
			c := &table[i][shape]
			c.ctrl, c.to = middle.Mul(2).Sub(from.Add(to).Mul(.5)), to
		}
	}
	return table
})

// weights are the shares of the shapes in an outline of half a side.
func (w roundOutline) weights(half float32) [4]float32 {
	if w == (roundOutline{}) {
		return [4]float32{half}
	}
	var out [4]float32
	for i := range w {
		out[i] = float32(w[i]) * half / 1.075
	}
	return out
}

// radius is shared by hit testing and the draggable progress knob.
func (w roundOutline) radius(half, fraction float32) float32 {
	angle := float64(fraction) * 2 * math.Pi
	var r float64
	for shape, weight := range w.weights(half) {
		if weight != 0 {
			r += float64(weight) * roundRadius(model.RoundShape(shape), angle)
		}
	}
	x, y := math.Sincos(angle)
	return float32(min(r, float64(half)/max(math.Abs(x), math.Abs(y))))
}

func (w roundOutline) point(center f32.Point, half, inset, fraction float32) f32.Point {
	x, y := math.Sincos(float64(fraction) * 2 * math.Pi)
	return center.Add(f32.Pt(float32(x), -float32(y)).Mul(max(0, w.radius(half, fraction)-inset)))
}

// path is the outline in bounds, inset from its edge, from the top clockwise
// over fraction of the turn. It is made of curves, as Gio's own circle, not
// of short lines: for each piece of a path Gio adds or takes away what is
// under it, down to the path's bottom, and a small error of each piece stays.
// At the steep sides of a polygon of 360 many pieces share a column of
// pixels, and the errors showed as streaks below the shape.
func (w roundOutline) path(ops *op.Ops, bounds image.Rectangle, inset, fraction float32) clip.PathSpec {
	center := f32.Pt(float32(bounds.Min.X+bounds.Max.X)/2, float32(bounds.Min.Y+bounds.Max.Y)/2)
	half := float32(min(bounds.Dx(), bounds.Dy())) / 2
	weights := w.weights(half)
	// Moving every point towards the center is taking a circle away.
	weights[model.RoundCircle] -= inset
	mix := func(of func(shape int) f32.Point) f32.Point {
		var p f32.Point
		for shape, weight := range weights {
			if weight != 0 {
				p = p.Add(of(shape).Mul(weight))
			}
		}
		// The spring of a transition overshoots: the outline stays in bounds.
		return f32.Pt(min(max(p.X, -half), half), min(max(p.Y, -half), half))
	}
	table := roundTable()
	from := mix(func(shape int) f32.Point { return table[roundCurves-1][shape].to })
	var path clip.Path
	path.Begin(ops)
	path.MoveTo(center.Add(from))
	end := min(max(fraction, 0), 1) * roundCurves
	for i := range table {
		if float32(i) >= end {
			break
		}
		ctrl := mix(func(shape int) f32.Point { return table[i][shape].ctrl })
		to := mix(func(shape int) f32.Point { return table[i][shape].to })
		if end < float32(i+1) {
			ctrl, to = cutCurve(from, ctrl, to, float64(end)*2*math.Pi/roundCurves)
		}
		path.QuadTo(center.Add(ctrl), center.Add(to))
		from = to
	}
	if fraction >= 1 {
		path.Close()
	}
	return path.End()
}

// cutCurve is the part of the curve up to where it crosses the ray from the
// origin at an angle clockwise from the top, which lies between its ends.
func cutCurve(from, ctrl, to f32.Point, angle float64) (f32.Point, f32.Point) {
	x, y := math.Sincos(angle)
	side := func(p f32.Point) float64 { return -float64(p.X)*y - float64(p.Y)*x }
	a, b, c := side(from), side(ctrl), side(to)
	// The root of (1-t)²a + 2t(1-t)b + t²c in [0, 1]: a and c differ in sign.
	down := a - b + math.Copysign(math.Sqrt(max(0, b*b-a*c)), a)
	if down == 0 {
		return from, from
	}
	t := float32(min(max(a/down, 0), 1))
	lerp := func(p, q f32.Point) f32.Point { return p.Add(q.Sub(p).Mul(t)) }
	mid := lerp(from, ctrl)
	return mid, lerp(mid, lerp(ctrl, to))
}

func (w roundOutline) mask(ops *op.Ops, bounds image.Rectangle) clip.Op {
	if w == (roundOutline{}) {
		return clip.Ellipse(bounds).Op(ops)
	}
	return clip.Outline{Path: w.path(ops, bounds, 0, 1)}.Op()
}
