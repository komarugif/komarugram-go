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

const roundSteps = 360

// Angles run clockwise from the top, like the player's seek position.
// Sample the Telegram 7.6 polar curves once for all windows and sizes.
type roundSample struct {
	direction f32.Point
	radius    roundOutline
	limit     float64
}

var roundSamples = sync.OnceValue(func() *[roundSteps]roundSample {
	table := new([roundSteps]roundSample)
	heart := [...]float64{.9771, -.0183, -.0692, -.0838, -.0051, -.0208, -.0020, -.0116, .0001, -.0057, .0002, -.0032, -.0004}
	const power = 3.48
	const corner, apothem = .3515, .9581
	const half = math.Pi / 6
	center := (apothem - corner) / math.Cos(half)
	tangent := math.Atan2(corner*math.Sin(half), center+corner*math.Cos(half))
	for i := range table {
		p := &table[i]
		angle := float64(i) * 2 * math.Pi / roundSteps
		x, y := math.Sincos(angle)
		p.direction = f32.Pt(float32(x), float32(-y))
		x, y = math.Abs(x), math.Abs(y)
		p.limit = 1 / max(x, y)
		p.radius[model.RoundCircle] = 1
		for k, c := range heart {
			p.radius[model.RoundHeart] += c * math.Cos(float64(k)*angle)
		}
		p.radius[model.RoundSquircle] = .93 * math.Pow(math.Pow(x, power)+math.Pow(y, power), -1/power)
		delta := math.Abs(math.Remainder(angle, 2*half))
		if delta < tangent {
			across := center * math.Sin(delta)
			p.radius[model.RoundHexagon] = center*math.Cos(delta) + math.Sqrt(corner*corner-across*across)
		} else {
			p.radius[model.RoundHexagon] = apothem / math.Cos(half-delta)
		}
	}
	return table
})

func (w roundOutline) sample(i int) float32 {
	p := &roundSamples()[i%roundSteps]
	var r float64
	for j, weight := range w {
		r += weight * p.radius[j]
	}
	return float32(min(r/1.075, p.limit))
}

// radius is shared by hit testing and the draggable progress knob.
func (w roundOutline) radius(half, fraction float32) float32 {
	if w == (roundOutline{}) {
		return half
	}
	pos := fraction * roundSteps
	i := int(pos)
	return half * (w.sample(i) + (w.sample(i+1)-w.sample(i))*(pos-float32(i)))
}

func (w roundOutline) point(center f32.Point, half, inset, fraction float32) f32.Point {
	x, y := math.Sincos(float64(fraction) * 2 * math.Pi)
	return center.Add(f32.Pt(float32(x), -float32(y)).Mul(max(0, w.radius(half, fraction)-inset)))
}

func (w roundOutline) path(ops *op.Ops, bounds image.Rectangle, inset, fraction float32) clip.PathSpec {
	center := f32.Pt(float32(bounds.Min.X+bounds.Max.X)/2, float32(bounds.Min.Y+bounds.Max.Y)/2)
	half := float32(min(bounds.Dx(), bounds.Dy())) / 2
	var path clip.Path
	path.Begin(ops)
	end := min(fraction, 1) * roundSteps
	samples := roundSamples()
	for i := 0; i <= int(end) && i < roundSteps; i++ {
		pt := center.Add(samples[i].direction.Mul(max(0, half*w.sample(i)-inset)))
		if i == 0 {
			path.MoveTo(pt)
		} else {
			path.LineTo(pt)
		}
	}
	if fraction >= 1 {
		path.Close()
	} else if end > float32(int(end)) {
		path.LineTo(w.point(center, half, inset, fraction))
	}
	return path.End()
}

func (w roundOutline) mask(ops *op.Ops, bounds image.Rectangle) clip.Op {
	if w == (roundOutline{}) {
		return clip.Ellipse(bounds).Op(ops)
	}
	return clip.Outline{Path: w.path(ops, bounds, 0, 1)}.Op()
}
