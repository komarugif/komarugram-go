// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// The ghost of Ghost Mode, which Material's icons lack, drawn on their grid of
// 24 with their strokes of 2: a dome over straight sides, three scallops for
// the hem, and two eyes. On, it is filled, as Material tells what is on.

// ellipseK is where the control points of a quarter of an ellipse lie.
const ellipseK = 0.5523

// iconGhost is the ghost as an outline: Ghost Mode is off.
func iconGhost(gtx layout.Context, c token.MatColor) layout.Dimensions {
	return drawGhost(gtx, c, false)
}

// iconGhostOn is the ghost filled: Ghost Mode is on.
func iconGhostOn(gtx layout.Context, c token.MatColor) layout.Dimensions {
	return drawGhost(gtx, c, true)
}

func drawGhost(gtx layout.Context, c token.MatColor, filled bool) layout.Dimensions {
	side := gtx.Constraints.Min.X
	if side == 0 {
		side = gtx.Dp(24)
	}
	side = min(side, gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
	u := float32(side) / 24

	var path clip.Path
	path.Begin(gtx.Ops)
	ghostBody(&path, u, 0)
	if !filled {
		ghostBody(&path, u, 2)
	}
	for _, x := range [2]float32{9.1, 14.9} {
		// A hole in the filled one, a dot within the outline: the way round
		// tells which.
		ghostEye(&path, u, x, 10.6, 1.35, 1.75, !filled)
	}
	paint.FillShape(gtx.Ops, c.AsNRGBA(), clip.Outline{Path: path.End()}.Op())
	return layout.Dimensions{Size: image.Pt(side, side)}
}

// ghostBody adds the body to path, inset from its edge; one inset goes the
// other way round, and is cut out of the one around it.
func ghostBody(path *clip.Path, u, inset float32) {
	const (
		top, shoulder, hem = 2.5, 10.75, 19.0
		scallop            = 2.5
	)
	left, right := 4+inset, 20-inset
	radius := (right - left) / 2
	pt := func(x, y float32) f32.Point { return f32.Pt(x*u, y*u) }
	// The dome from the left side over to the right one, down it, and the
	// hem back.
	type cubic [3]f32.Point
	start := pt(left, shoulder)
	rise := shoulder - top - inset
	curves := []cubic{
		{pt(left, shoulder-rise*ellipseK), pt(12-radius*ellipseK, top+inset), pt(12, top+inset)},
		{pt(12+radius*ellipseK, top+inset), pt(right, shoulder-rise*ellipseK), pt(right, shoulder)},
	}
	line := func(to f32.Point) {
		from := start
		if len(curves) > 0 {
			from = curves[len(curves)-1][2]
		}
		third := to.Sub(from).Mul(1. / 3)
		curves = append(curves, cubic{from.Add(third), to.Sub(third), to})
	}
	base := float32(hem) - inset
	line(pt(right, base))
	// The hem within has its folds where the one outside does: the scallops
	// at the sides are narrower by the stroke.
	folds := [4]float32{right, 12 + 8./3, 12 - 8./3, left}
	for i := range 3 {
		x := folds[i]
		width := x - folds[i+1]
		r := width / 2
		curves = append(curves,
			cubic{pt(x, base+scallop*ellipseK), pt(x-r+r*ellipseK, base+scallop), pt(x-r, base+scallop)},
			cubic{pt(x-r-r*ellipseK, base+scallop), pt(x-width, base+scallop*ellipseK), pt(x-width, base)})
	}
	line(start)
	path.MoveTo(start)
	if inset == 0 {
		for _, c := range curves {
			path.CubeTo(c[0], c[1], c[2])
		}
		path.Close()
		return
	}
	for i := len(curves) - 1; i >= 0; i-- {
		to := start
		if i > 0 {
			to = curves[i-1][2]
		}
		path.CubeTo(curves[i][1], curves[i][0], to)
	}
	path.Close()
}

// ghostEye adds an ellipse about x, y to path, with the body's way round or
// against it.
func ghostEye(path *clip.Path, u, x, y, rx, ry float32, along bool) {
	pt := func(dx, dy float32) f32.Point { return f32.Pt((x+dx*rx)*u, (y+dy*ry)*u) }
	s := float32(-1)
	if along {
		s = 1
	}
	const k = ellipseK
	path.MoveTo(pt(-s, 0))
	path.CubeTo(pt(-s, -k), pt(-s*k, -1), pt(0, -1))
	path.CubeTo(pt(s*k, -1), pt(s, -k), pt(s, 0))
	path.CubeTo(pt(s, k), pt(s*k, 1), pt(0, 1))
	path.CubeTo(pt(-s*k, 1), pt(-s, k), pt(-s, 0))
	path.Close()
}
