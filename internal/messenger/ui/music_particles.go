// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"math/rand/v2"
	"sync"

	"gio-mw/token"
	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// Particle coordinates and velocities are fractions of the actual cover
// width. A resize changes the transform, not the age or path of a spark.
type coverParticles struct {
	random rand.PCG
	dots   [80]coverSpark
	time   float32
	ready  bool
}

type coverSpark struct {
	pos, velocity                   f32.Point
	age, life, radius, light, flash float32
}

func (s *coverParticles) unit() float32 { return float32(s.random.Uint64()>>40) / (1 << 24) }

func (s *coverParticles) spawn(dot *coverSpark, corner float32) {
	// Sample a side of the rounded square and slide the ends onto its arc.
	x, y := s.unit()-0.5, float32(-0.5)
	if inset := float32(math.Abs(float64(x))) - 0.5 + corner; inset > 0 {
		y += corner - float32(math.Sqrt(float64(max(0, corner*corner-inset*inset))))
	}
	switch s.random.Uint64() % 4 {
	case 1:
		x, y = -y, x
	case 2:
		x, y = -x, -y
	case 3:
		x, y = y, -x
	}
	dot.pos = f32.Pt(x, y)
	dot.velocity = dot.pos.Mul(0.13 + 0.14*s.unit())
	dot.life = 1.1 + 2.2*s.unit()
	dot.age, dot.flash = 0, 0
	dot.radius = 0.9
	if s.unit() < 0.2 {
		dot.radius = 1.5
	}
	dot.light = 0.55 + 0.45*s.unit()
}

// A bass attack changes velocity once. Treble flashes a subset of the
// existing particles. Both effects decay in real time, independent of FPS.
func (s *coverParticles) step(dt, corner float32, sound rhythmFrame) {
	if !s.ready {
		s.ready = true
		for i := range s.dots {
			d := &s.dots[i]
			s.spawn(d, corner)
			d.age = s.unit() * d.life
			d.pos = d.pos.Add(d.velocity.Mul(d.age * 0.52))
		}
	}
	s.time += dt
	drag := float32(math.Exp(-1.25 * float64(dt)))
	decay := float32(math.Exp(-float64(dt) / 0.14))
	for i := range s.dots {
		d := &s.dots[i]
		d.age += dt
		if d.age >= d.life {
			s.spawn(d, corner)
		}
		if sound.kick > 0 {
			d.velocity = d.velocity.Add(d.pos.Mul(sound.kick * (0.16 + 0.16*s.unit())))
		}
		d.flash *= decay
		if sound.spark > 0 && s.unit() < 0.4 {
			d.flash = max(d.flash, sound.spark)
		}
		// The perpendicular components of the flow vary smoothly across the
		// artwork. Damping keeps successive kicks from accumulating velocity.
		x := float32(math.Sin(float64(14*d.pos.Y + 1.3*s.time)))
		y := float32(math.Cos(float64(17*d.pos.X - 0.8*s.time)))
		force := d.pos.Mul(0.14).Add(f32.Pt(x, y).Mul(0.075))
		d.velocity = d.velocity.Mul(drag).Add(force.Mul(dt))
		d.pos = d.pos.Add(d.velocity.Mul(dt * 0.72))
	}
}

func (s *coverParticles) draw(gtx layout.Context, side int, stage image.Rectangle, presence, energy float32) {
	sc := scheme(gtx)
	tint := token.LerpColor(sc.Surface.OnColor, sc.Primary.Color, 0.35)
	scale := float32(side)
	fade := float32(max(1, gtx.Dp(32)))
	for i := range s.dots {
		d := &s.dots[i]
		life := d.age / d.life
		center := d.pos.Add(f32.Pt(0.5, 0.5)).Mul(scale)
		// Fade before the title and leave the header legible. Particles
		// beyond the narrow side margins get another launch at the cover.
		if center.X < float32(stage.Min.X)-fade || center.X > float32(stage.Max.X)+fade || center.Y > float32(stage.Max.Y)+fade || center.Y < float32(stage.Min.Y)-3*fade {
			d.age = d.life
			continue
		}
		edge := min(1, max(0, 0.45+(float32(stage.Max.Y)-center.Y)/fade))
		if center.Y < float32(stage.Min.Y) {
			edge *= max(0, 1+(center.Y-float32(stage.Min.Y))/(2*fade))
		}
		alpha := edge * presence * d.light * float32(math.Sin(math.Pi*float64(life))) * (0.2 + 0.19*energy + 0.68*d.flash)
		if alpha < 0.01 {
			continue
		}
		radius := d.radius * (1 + 0.5*d.flash) * float32(gtx.Dp(10)) / 10
		// Keep subpixel movement even at 100% desktop scale.
		factor := radius / 4
		transform := op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(factor, factor)).Offset(center)).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, tint.SetOpacity(token.OpacityLevel(min(1, alpha))).AsNRGBA(), clip.Ellipse(image.Rect(-4, -4, 4, 4)).Op(gtx.Ops))
		transform.Pop()
	}
}

// Reuse one soft mask for all four pools of light. Only their transforms
// change between frames, never the texture pixels.
var rhythmGlow = sync.OnceValue(func() image.Image {
	const side = 128
	mask := image.NewAlpha(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			dx, dy := (float64(x)+0.5)/64-1, (float64(y)+0.5)/64-1
			falloff := max(0, 1-dx*dx-dy*dy)
			mask.Pix[y*side+x] = uint8(255 * falloff * falloff)
		}
	}
	return mask
})

type rhythmLights struct {
	bass, mid, high, pulse, angle float32
}

func (l *rhythmLights) advance(dt float32, sound rhythmFrame) {
	smooth := func(value, goal, attack, release float32) float32 {
		tau := release
		if goal > value {
			tau = attack
		}
		return goal + (value-goal)*float32(math.Exp(-float64(dt/tau)))
	}
	l.bass = smooth(l.bass, sound.bass, 0.04, 0.22)
	l.mid = smooth(l.mid, sound.mid, 0.08, 0.30)
	l.high = smooth(l.high, sound.high, 0.05, 0.25)
	l.pulse = max(l.pulse*float32(math.Exp(-float64(dt)/0.22)), sound.kick)
	l.angle += dt * (0.14 + 0.36*l.mid + 0.48*l.pulse)
}

func (p *musicWindow) drawLights(gtx layout.Context, compact float32) {
	l := &p.visual.lights
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	w, h := float32(size.X), float32(size.Y)
	if w <= 0 || h <= 0 {
		return
	}
	// Place the pools behind the actual artwork area. Baking opacity into
	// the cached mask avoids four window-sized intermediate render targets.
	color := token.NewMatColorFromHexRGBA(0x83838821)
	if sc.Surface.Color.R > sc.Surface.OnColor.R {
		color = token.NewMatColorFromHexRGBA(0x3030360f)
	}
	src := p.images.Op(p.images.Colored(rhythmGlow(), color.AsNRGBA()))
	side := min(w, h)
	bands := [4]float32{l.bass, l.mid, l.bass, l.high}
	for i, band := range bands {
		phase := float64(l.angle*[4]float32{1, 0.75, -1.25, 0.6}[i]) + float64(i)*math.Pi/2
		sin, cos := math.Sincos(phase)
		x := w/2 + side*0.36*float32(cos)
		y := h/2 + side*(0.31*float32(sin)-0.07)
		r := side * (0.50 + 0.22*band + 0.12*l.pulse) * (1 - 0.42*compact)
		transform := op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(r/64, r/64)).Offset(f32.Pt(x-r, y-r))).Push(gtx.Ops)
		src.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		transform.Pop()
	}
}
