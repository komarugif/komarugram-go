// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// The sparks of a countdown's ring fly off the end that burns, as those of
// Telegram for Android's TimerParticles. Android counts pixels: these are its
// numbers on a screen of 2.75 pixels to a dp.
const (
	// A spark comes every sparkEvery and lives sparkLife, up to sparkMore
	// longer, fading fast at first.
	sparkEvery = 11 * time.Millisecond
	sparkLife  = 400 * time.Millisecond
	sparkMore  = 100 * time.Millisecond
	// sparkSpeed is in dp a second, up to sparkFaster more.
	sparkSpeed, sparkFaster = 36, 8
	// sparkSpread is how far off the ring's direction one goes, either way.
	sparkSpread = 70 * math.Pi / 180
	sparkSize   = unit.Dp(1.5)
)

// spark is one of a countdown's: where it is about the ring's center, and how
// much it still shows.
type spark struct{ x, y, alpha float32 }

// sparks are those in the air with left to go, of a ring of radius. They are
// worked out from the time alone: every place the countdown shows has the
// same, and nothing is kept between the frames.
func (t secretCountdown) sparks(left time.Duration, radius, perDp float32, yield func(spark)) {
	total := time.Duration(t.ttl) * time.Second
	spent := total - left
	if spent < 0 {
		return // a deadline of a clock that is ahead
	}
	// The number of a spark is its place since the countdown began.
	for n := int64(spent / sparkEvery); n >= 0; n-- {
		age := spent - time.Duration(n)*sparkEvery
		if age > sparkLife+sparkMore {
			return
		}
		life := sparkLife + time.Duration(sparkChance(n, 0)*float64(sparkMore))
		if age >= life {
			continue
		}
		// The end of the ring when it flew off, and the way on along it.
		burnt := float64(left+age) / float64(total)
		at := -math.Pi/2 + 2*math.Pi*min(1, burnt)
		way := at + math.Pi/2 + (2*sparkChance(n, 1)-1)*sparkSpread
		far := (sparkSpeed + sparkChance(n, 2)*sparkFaster) * age.Seconds() * float64(perDp)
		rest := 1 - float32(age)/float32(life)
		yield(spark{
			x:     radius*float32(math.Cos(at)) + float32(far*math.Cos(way)),
			y:     radius*float32(math.Sin(at)) + float32(far*math.Sin(way)),
			alpha: rest * rest,
		})
	}
}

// sparkChance is a number of [0, 1) for one of the properties of spark n: the
// mixing of splitmix64.
func sparkChance(n int64, property uint64) float64 {
	z := uint64(n)*4 + property + 1
	z *= 0x9e3779b97f4a7c15
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	z = (z ^ z>>27) * 0x94d049bb133111eb
	return float64((z^z>>31)>>11) / (1 << 53)
}

// drawSparks draws them in ink around a ring of radius in the middle of d, over
// what is beside it too, and has the next frame drawn. scale is how large they
// are and how far they fly, 1 for a badge's.
func (t secretCountdown) drawSparks(gtx layout.Context, d int, radius, scale float32, left time.Duration, ink color.NRGBA) {
	if t.ttl <= 0 {
		return
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / 60)})
	center := float32(d) / 2
	px := max(1, int(math.Round(float64(gtx.Metric.PxPerDp*float32(sparkSize)*scale))))
	half := float32(px) / 2
	t.sparks(left, radius, gtx.Metric.PxPerDp*scale, func(s spark) {
		// A spark moves by parts of a pixel.
		move := op.Affine(f32.AffineId().Offset(f32.Pt(center+s.x-half, center+s.y-half))).Push(gtx.Ops)
		ink := ink
		ink.A = uint8(float32(ink.A) * s.alpha)
		paint.FillShape(gtx.Ops, ink, clip.Ellipse{Max: image.Pt(px, px)}.Op(gtx.Ops))
		move.Pop()
	})
}
