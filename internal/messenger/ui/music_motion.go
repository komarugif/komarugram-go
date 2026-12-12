// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/model"
)

// Use the spatial and press responses from exteraGram's Material3Tokens.
// Solve the damped oscillator for a frame interval rather than integrating
// frame by frame. A reversal keeps the velocity from the previous frame.
type playerSpring struct {
	last                       time.Time
	position, velocity, target float64
}

func (s *playerSpring) value(gtx layout.Context, on bool, fast bool) float32 {
	target := 0.0
	if on {
		target = 1
	}
	dt := gtx.Now.Sub(s.last).Seconds()
	first := s.last.IsZero()
	s.last = gtx.Now
	if first || !wdk.AnimationsEnabled(gtx) || dt < 0 {
		s.position, s.velocity, s.target = target, 0, target
		return float32(target)
	}
	stiffness, damping := 380., 0.8
	if fast {
		stiffness, damping = 800, 0.6
	}
	// Only advance time after the first frame that observes the new target.
	if s.position == s.target && s.velocity == 0 {
		if s.target == target {
			return float32(target)
		}
		dt = 0
	}
	s.target = target
	a := damping * math.Sqrt(stiffness)
	w := math.Sqrt(stiffness - a*a)
	sn, cs := math.Sincos(w * dt)
	decay := math.Exp(-a * dt)
	displacement := s.position - target
	velocity := s.velocity
	s.position = target + decay*(displacement*cs+(velocity+a*displacement)*sn/w)
	s.velocity = decay * (velocity*cs - (a*velocity+stiffness*displacement)*sn/w)
	if math.Abs(target-s.position) < 0.001 && math.Abs(s.velocity) < 0.02 {
		s.position, s.velocity = target, 0
	} else {
		gtx.Execute(op.InvalidateCmd{})
	}
	return float32(s.position)
}

func boolAmount(on bool) float32 {
	if on {
		return 1
	}
	return 0
}

// Rotate the two pause bars as they join into the play triangle.
func playGlyph(pause float32) wdk.IconWidget {
	return func(gtx layout.Context, ink token.MatColor) layout.Dimensions {
		size := gtx.Constraints.Max
		center := f32.Pt(float32(size.X)/2, float32(size.Y)/2)
		progress := min(1, max(0, pause))
		t := max(0, 2*progress-1)
		scale := float32(size.X) / 36
		defer op.Affine(f32.Affine2D{}.Rotate(center, -0.42*float32(math.Sin(math.Pi*float64(progress))))).Push(gtx.Ops).Pop()
		for i, bar := range [2][4]f32.Point{
			{f32.Pt(-9, -11), f32.Pt(-3, -11), f32.Pt(-3, 11), f32.Pt(-9, 11)},
			{f32.Pt(3, -11), f32.Pt(9, -11), f32.Pt(9, 11), f32.Pt(3, 11)},
		} {
			tri := [2][4]f32.Point{
				{f32.Pt(-8, -12), f32.Pt(2, -6), f32.Pt(2, 6), f32.Pt(-8, 12)},
				{f32.Pt(2, -6), f32.Pt(12, 0), f32.Pt(12, 0), f32.Pt(2, 6)},
			}
			var path clip.Path
			path.Begin(gtx.Ops)
			for j, point := range bar {
				dest := tri[i][j]
				pos := center.Add(point.Mul(1 - t).Add(dest.Mul(t)).Mul(scale))
				if j == 0 {
					path.MoveTo(pos)
				} else {
					path.LineTo(pos)
				}
			}
			path.Close()
			paint.FillShape(gtx.Ops, ink.AsNRGBA(), clip.Outline{Path: path.End()}.Op())
		}
		return layout.Dimensions{Size: size}
	}
}

func playerPane(gtx layout.Context, opacity float32, draw layout.Widget) {
	if opacity <= 0 {
		return
	}
	defer paint.PushOpacity(gtx.Ops, min(1, opacity)).Pop()
	offset(gtx, image.Pt(0, int(float32(gtx.Dp(16))*(1-opacity))), draw)
}

// The cover itself is the drag target. Keep the target stationary while
// translating the art, so pointer coordinates stay in the same space.
type coverGesture struct {
	key              model.MessageKey
	id               pointer.ID
	start, last      float32
	at               time.Duration
	velocity, offset float32
	active           bool
	width            int
	settle           wdk.FloatTween
}

func (p *musicWindow) updateCover(gtx layout.Context) {
	g := &p.visual.drag
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: g, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			return
		}
		e, ok := ev.(pointer.Event)
		if !ok || g.width == 0 {
			continue
		}
		if e.Kind == pointer.Press && !g.active && (e.Source != pointer.Mouse || e.Buttons == pointer.ButtonPrimary) {
			g.key, g.id, g.start, g.last, g.at = p.shown, e.PointerID, e.Position.X, e.Position.X, e.Time
			g.active = true
			g.velocity = 0
			gtx.Execute(pointer.GrabCmd{Tag: g, ID: e.PointerID})
			continue
		}
		if !g.active || e.PointerID != g.id {
			continue
		}
		switch e.Kind {
		case pointer.Drag:
			if dt := e.Time - g.at; dt > 0 {
				g.velocity = (e.Position.X - g.last) / float32(dt.Seconds())
			}
			g.last, g.at = e.Position.X, e.Time
			g.offset = min(1, max(-1, (g.last-g.start)/float32(g.width)))
		case pointer.Release, pointer.Cancel:
			g.active = false
			g.settle = wdk.FloatTween{Duration: token.DurationMedium2}
			g.settle.Animate(gtx, g.offset)
			fling := e.Time-g.at < 100*time.Millisecond && g.velocity*g.offset > 0 && math.Abs(float64(g.velocity)) > float64(gtx.Dp(600))
			if e.Kind == pointer.Release && (fling || math.Abs(float64(g.offset)) > 0.3) && g.key == p.shown {
				delta := 1
				if g.offset > 0 {
					delta = -1
				}
				p.player.skipFrom(g.key, delta)
				p.ownerChanged()
			}
		}
	}
}

func (g *coverGesture) place(gtx layout.Context, side int) op.TransformStack {
	g.width = side
	area := clip.Rect(image.Rect(0, 0, side, side)).Push(gtx.Ops)
	event.Op(gtx.Ops, g)
	area.Pop()
	if !g.active {
		g.offset = g.settle.Animate(gtx, 0)
	}
	center := f32.Pt(float32(side)/2, float32(side)/2)
	tilt := float32(0)
	if wdk.AnimationsEnabled(gtx) {
		tilt = g.offset * 0.17
	}
	transform := f32.Affine2D{}.Rotate(center, tilt).Offset(f32.Pt(g.offset*float32(side), 0))
	return op.Affine(transform).Push(gtx.Ops)
}
