// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"math"
	"sync"
	"time"

	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

type walletCardHover struct {
	position, target f32.Point // -1..1 on each axis, relative to the resting card.
	inside           bool
	shine            float32
	last             time.Time
}

// Register above the buttons, letting presses and scrolls pass through.
func (h *walletCardHover) listen(gtx layout.Context, size image.Point) {
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(walletCardRadius)).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, h)
}

func (h *walletCardHover) update(gtx layout.Context, size image.Point, ready bool, frameSource input.Source) walletCardPose {
	if !ready || size.X <= 0 {
		*h = walletCardHover{}
		return walletCardPose{}
	}
	if !gtx.Source.Enabled() {
		h.inside = false
		h.target = f32.Point{}
	}
	for {
		e, ok := gtx.Event(pointer.Filter{Target: h, Kinds: pointer.Enter | pointer.Move | pointer.Drag | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		p := e.(pointer.Event)
		if p.Kind == pointer.Cancel || (p.Source == pointer.Mouse && p.Kind == pointer.Leave) {
			h.inside = false
			h.target = f32.Point{}
		} else if p.Source == pointer.Mouse {
			h.inside = true
			h.target = f32.Pt(max(-1, min(1, 2*p.Position.X/float32(size.X)-1)), max(-1, min(1, 2*p.Position.Y/float32(size.Y)-1)))
		}
	}
	var shine float32
	if h.inside {
		shine = 1
	}
	if !wdk.AnimationsEnabled(gtx) {
		// Keep hover feedback visible without tilting or scheduling frames.
		h.position, h.shine, h.last = f32.Point{}, shine, time.Time{}
	} else if h.position != h.target || h.shine != shine {
		// tg-card closes 20% of the remaining distance per 60 Hz frame.
		dt := time.Second / 60
		if !h.last.IsZero() {
			dt = gtx.Now.Sub(h.last)
		}
		step := float32(1 - math.Pow(.8, max(0, dt.Seconds())*60))
		h.position = h.position.Add(h.target.Sub(h.position).Mul(step))
		h.shine += (shine - h.shine) * step
		d := h.target.Sub(h.position)
		if max(abs32(d.X), abs32(d.Y), abs32(shine-h.shine)) < .002 {
			h.position, h.shine = h.target, shine
			h.last = time.Time{}
		} else {
			h.last = gtx.Now
			frameSource.Execute(op.InvalidateCmd{})
		}
	}
	pose := newWalletCardPose(gtx, size, h.position)
	pose.shine = h.shine
	return pose
}

// Gio paints affine layers. Project the outline in perspective, then use
// the local scale and slope at each label to place its text and hit area.
type walletCardPose struct {
	tilt, center             f32.Point
	shine                    float32
	sx, cx, sy, cy, distance float32
}

func newWalletCardPose(gtx layout.Context, size image.Point, tilt f32.Point) walletCardPose {
	if tilt == (f32.Point{}) {
		return walletCardPose{center: layout.FPt(size).Mul(.5)}
	}
	const angle = 6.5 * math.Pi / 180
	sx, cx := math.Sincos(-float64(tilt.Y) * angle)
	sy, cy := math.Sincos(float64(tilt.X) * angle)
	return walletCardPose{tilt: tilt, center: layout.FPt(size).Mul(.5), sx: float32(sx), cx: float32(cx), sy: float32(sy), cy: float32(cy), distance: float32(gtx.Dp(800))}
}

func (p walletCardPose) project(x, y float32) f32.Point {
	if p.tilt == (f32.Point{}) {
		return f32.Pt(x, y)
	}
	x, y = x-p.center.X, y-p.center.Y
	z := p.sx*y - p.cx*p.sy*x
	scale := p.distance / max(p.distance*.5, p.distance-z)
	return p.center.Add(f32.Pt(p.cy*x, p.cx*y+p.sx*p.sy*x).Mul(scale))
}

func (p walletCardPose) layer(gtx layout.Context, at image.Point, depth float32) f32.Affine2D {
	if p.tilt == (f32.Point{}) {
		return f32.AffineId().Offset(layout.FPt(at))
	}
	x, y := float32(at.X), float32(at.Y)
	o := p.project(x, y)
	dx, dy := p.project(x+1, y).Sub(o), p.project(x, y+1).Sub(o)
	o = o.Add(p.tilt.Mul(gtx.Metric.PxPerDp * depth))
	return f32.NewAffine2D(dx.X, dy.X, o.X, dx.Y, dy.Y, o.Y)
}

func (p walletCardPose) outline(gtx layout.Context, size image.Point, radius int) clip.Stack {
	if p.tilt == (f32.Point{}) {
		return clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops)
	}
	w, h := float32(size.X), float32(size.Y)
	r := min(float32(radius), w/2, h/2)
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(p.project(r, 0))
	path.LineTo(p.project(w-r, 0))
	path.QuadTo(p.project(w, 0), p.project(w, r))
	path.LineTo(p.project(w, h-r))
	path.QuadTo(p.project(w, h), p.project(w-r, h))
	path.LineTo(p.project(r, h))
	path.QuadTo(p.project(0, h), p.project(0, h-r))
	path.LineTo(p.project(0, r))
	path.QuadTo(p.project(0, 0), p.project(r, 0))
	path.Close()
	return clip.Outline{Path: path.End()}.Op().Push(gtx.Ops)
}

func (p walletCardPose) cover(size image.Point) f32.Affine2D {
	if p.tilt == (f32.Point{}) {
		return f32.Affine2D{}
	}
	w, h := float32(size.X), float32(size.Y)
	a, b, c, d := p.project(0, 0), p.project(w, 0), p.project(0, h), p.project(w, h)
	x, y := min(a.X, b.X, c.X, d.X), min(a.Y, b.Y, c.Y, d.Y)
	return f32.NewAffine2D((max(a.X, b.X, c.X, d.X)-x)/w, 0, x, 0, (max(a.Y, b.Y, c.Y, d.Y)-y)/h, y)
}

// Rotate a small reusable conic highlight behind the lettering.
const walletShineSide = 128

var walletShine = sync.OnceValue(func() paint.ImageOp {
	img := image.NewNRGBA(image.Rect(0, 0, walletShineSide, walletShineSide))
	for y := 0; y < walletShineSide; y++ {
		for x := 0; x < walletShineSide; x++ {
			dx, dy := float64(x)+.5-walletShineSide/2, float64(y)+.5-walletShineSide/2
			angle := math.Atan2(math.Abs(dx), math.Abs(dy))
			radial := min(1, math.Hypot(dx, dy)/(walletShineSide*.17))
			alpha := max(0, 1-angle/(40*math.Pi/180)) * (.2 + .8*radial)
			img.SetNRGBA(x, y, color.NRGBA{0, 180, 255, uint8(195 * alpha)})
		}
	}
	return paint.NewImageOp(img)
})

func (p walletCardPose) drawShine(gtx layout.Context, size image.Point) {
	if p.shine == 0 {
		return
	}
	defer paint.PushOpacity(gtx.Ops, p.shine).Pop()
	side := float32(math.Hypot(float64(size.X), float64(size.Y))) * 1.12 / walletShineSide
	var origin f32.Point
	transform := f32.AffineId().Offset(f32.Pt(-walletShineSide/2, -walletShineSide/2)).
		Rotate(origin, (-58+60*p.tilt.X)*math.Pi/180).
		Scale(origin, f32.Pt(side, side*1.65)).Offset(p.center)
	defer op.Affine(transform).Push(gtx.Ops).Pop()
	walletShine().Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
