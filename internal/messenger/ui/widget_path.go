// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"math"

	"komarugram/pkg/litehtml"

	"gioui.org/f32"
	"gioui.org/op/clip"
)

// The geometry of a widget's display list as Gio paths. Gio fills by the
// non-zero rule and strokes without caps, joins or dashes, so an even-odd
// fill and an SVG stroke are made into polygons here first.

// kappa places the control points of a cubic Bézier that draws a quarter
// of an ellipse.
const kappa = 0.5522847498

// maxFlatPoints bounds the points a path is made into, for its even-odd
// fill or its stroke; past it the rest of the path is left out.
const maxFlatPoints = 1 << 18

// maxDashes bounds the dashes of one stroke; a pattern that would make more
// is drawn without its gaps.
const maxDashes = 1 << 14

// addRRect adds a rounded rectangle to path, clockwise, or the other way
// round when reverse is set.
func addRRect(path *clip.Path, r rrect, reverse bool) {
	x0, y0, x1, y1 := r.x, r.y, r.x+r.w, r.y+r.h
	q := r.r
	// The corners as start, control, control, end, clockwise from the top
	// left one's end on the top edge.
	type corner struct{ a, c1, c2, b f32.Point }
	cs := [4]corner{
		{f32.Pt(x1-q[2], y0), f32.Pt(x1-q[2]+q[2]*kappa, y0), f32.Pt(x1, y0+q[3]-q[3]*kappa), f32.Pt(x1, y0+q[3])},
		{f32.Pt(x1, y1-q[5]), f32.Pt(x1, y1-q[5]+q[5]*kappa), f32.Pt(x1-q[4]+q[4]*kappa, y1), f32.Pt(x1-q[4], y1)},
		{f32.Pt(x0+q[6], y1), f32.Pt(x0+q[6]-q[6]*kappa, y1), f32.Pt(x0, y1-q[7]+q[7]*kappa), f32.Pt(x0, y1-q[7])},
		{f32.Pt(x0, y0+q[1]), f32.Pt(x0, y0+q[1]-q[1]*kappa), f32.Pt(x0+q[0]-q[0]*kappa, y0), f32.Pt(x0+q[0], y0)},
	}
	if !reverse {
		path.MoveTo(cs[3].b)
		for _, c := range cs {
			path.LineTo(c.a)
			if c.a != c.b {
				path.CubeTo(c.c1, c.c2, c.b)
			}
		}
	} else {
		path.MoveTo(cs[3].b)
		for i := 3; i >= 0; i-- {
			c := cs[i]
			if c.a != c.b {
				path.CubeTo(c.c2, c.c1, c.a)
			}
			prev := cs[(i+3)%4]
			path.LineTo(prev.b)
		}
	}
	path.Close()
}

// addEllipse adds the ellipse about (cx, cy) of radii rx, ry.
func addEllipse(path *clip.Path, cx, cy, rx, ry float32, reverse bool) {
	kx, ky := rx*kappa, ry*kappa
	if reverse {
		ky = -ky
		ry = -ry
	}
	path.MoveTo(f32.Pt(cx+rx, cy))
	path.CubeTo(f32.Pt(cx+rx, cy+ky), f32.Pt(cx+kx, cy+ry), f32.Pt(cx, cy+ry))
	path.CubeTo(f32.Pt(cx-kx, cy+ry), f32.Pt(cx-rx, cy+ky), f32.Pt(cx-rx, cy))
	path.CubeTo(f32.Pt(cx-rx, cy-ky), f32.Pt(cx-kx, cy-ry), f32.Pt(cx, cy-ry))
	path.CubeTo(f32.Pt(cx+kx, cy-ry), f32.Pt(cx+rx, cy-ky), f32.Pt(cx+rx, cy))
	path.Close()
}

// addGeometry adds a path's steps as they are, each subpath closed, for a
// fill by the non-zero rule.
func addGeometry(path *clip.Path, g *litehtml.Geometry) {
	pts := g.Points
	k := 0
	next := func() f32.Point {
		p := f32.Pt(pts[k], pts[k+1])
		k += 2
		return p
	}
	var start f32.Point
	open := false
	begin := func() {
		if !open {
			path.MoveTo(start)
			open = true
		}
	}
	for _, o := range g.Ops {
		if k+pointsOfOp(o) > len(pts) {
			break
		}
		switch o {
		case litehtml.Move:
			if open {
				path.Close()
				open = false
			}
			start = next()
		case litehtml.Line:
			begin()
			path.LineTo(next())
		case litehtml.Quad:
			begin()
			c := next()
			path.QuadTo(c, next())
		case litehtml.Cubic:
			begin()
			c1 := next()
			c2 := next()
			path.CubeTo(c1, c2, next())
		case litehtml.Close:
			if open {
				path.Close()
				open = false
			}
		}
	}
	if open {
		path.Close()
	}
}

func pointsOfOp(o litehtml.PathOp) int {
	switch o {
	case litehtml.Move, litehtml.Line:
		return 2
	case litehtml.Quad:
		return 4
	case litehtml.Cubic:
		return 6
	}
	return 0
}

// polyline is a subpath made into lines.
type polyline struct {
	pts    []f32.Point
	closed bool
}

// flatten makes a path's subpaths into lines within tol of its curves, at
// most maxFlatPoints points in all.
func flatten(g *litehtml.Geometry, tol float32) []polyline {
	var out []polyline
	var cur *polyline
	total := 0
	pts := g.Points
	k := 0
	next := func() f32.Point {
		p := f32.Pt(pts[k], pts[k+1])
		k += 2
		return p
	}
	var start, pen f32.Point
	add := func(p f32.Point) {
		if total >= maxFlatPoints {
			return
		}
		if cur == nil {
			out = append(out, polyline{pts: []f32.Point{pen}})
			cur = &out[len(out)-1]
			total++
		}
		cur.pts = append(cur.pts, p)
		total++
		pen = p
	}
	for _, o := range g.Ops {
		if k+pointsOfOp(o) > len(pts) || total >= maxFlatPoints {
			break
		}
		switch o {
		case litehtml.Move:
			cur = nil
			start = next()
			pen = start
		case litehtml.Line:
			add(next())
		case litehtml.Quad:
			c, to := next(), next()
			from := pen
			n := curveSteps(from.Sub(c.Mul(2)).Add(to), 0.25, tol)
			for i := 1; i <= n; i++ {
				t := float32(i) / float32(n)
				u := 1 - t
				add(from.Mul(u * u).Add(c.Mul(2 * u * t)).Add(to.Mul(t * t)))
			}
		case litehtml.Cubic:
			c1, c2, to := next(), next(), next()
			from := pen
			d1 := from.Sub(c1.Mul(2)).Add(c2)
			d2 := c1.Sub(c2.Mul(2)).Add(to)
			if length(d2) > length(d1) {
				d1 = d2
			}
			n := curveSteps(d1, 0.75, tol)
			for i := 1; i <= n; i++ {
				t := float32(i) / float32(n)
				u := 1 - t
				add(from.Mul(u * u * u).Add(c1.Mul(3 * u * u * t)).Add(c2.Mul(3 * u * t * t)).Add(to.Mul(t * t * t)))
			}
		case litehtml.Close:
			if cur != nil {
				cur.closed = true
			}
			cur = nil
			pen = start
		}
	}
	return out
}

// curveSteps is how many lines a curve of second difference d takes to stay
// within tol of it.
func curveSteps(d f32.Point, k, tol float32) int {
	n := math.Ceil(math.Sqrt(float64(k * length(d) / tol)))
	if !(n >= 1) {
		return 1
	}
	return int(min(n, 256))
}

func length(p f32.Point) float32 { return float32(math.Hypot(float64(p.X), float64(p.Y))) }

// area2 is twice the signed area of a polygon.
func area2(pts []f32.Point) float32 {
	var a float32
	for i := range pts {
		p, q := pts[i], pts[(i+1)%len(pts)]
		a += p.X*q.Y - q.X*p.Y
	}
	return a
}

// inside reports whether p is inside the polygon by the even-odd rule.
func inside(p f32.Point, poly []f32.Point) bool {
	in := false
	for i, j := 0, len(poly)-1; i < len(poly); j, i = i, i+1 {
		a, b := poly[i], poly[j]
		if (a.Y > p.Y) != (b.Y > p.Y) && p.X < (b.X-a.X)*(p.Y-a.Y)/(b.Y-a.Y)+a.X {
			in = !in
		}
	}
	return in
}

// within reports whether the polygon a, which does not cross b, lies inside
// b: by the first of a few of its vertices that is not on b's outline,
// where inside could say either. A ring's hole shares edges with it, as
// that of a border on one side of a rounded box does (twidget draws
// border-bottom so). False when all of them are on it.
func within(a, b []f32.Point) bool {
	const tries = 8
	for k := range tries {
		p := a[k*len(a)/tries]
		if !onOutline(p, b) {
			return inside(p, b)
		}
	}
	return false
}

// onOutline reports whether p is on an edge of poly, to a thousandth of a
// pixel.
func onOutline(p f32.Point, poly []f32.Point) bool {
	const eps = 1e-3
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		d := b.Sub(a)
		l2 := d.X*d.X + d.Y*d.Y
		t := float32(0)
		if l2 > 0 {
			t = min(max(((p.X-a.X)*d.X+(p.Y-a.Y)*d.Y)/l2, 0), 1)
		}
		if q := a.Add(d.Mul(t)); length(p.Sub(q)) <= eps {
			return true
		}
	}
	return false
}

// evenOdd turns the subpaths of an even-odd fill so that the non-zero rule
// fills the same: each one the way round that its depth, the subpaths it
// lies in, calls for. This holds for subpaths that do not cross, a ring and
// its hole, the counters of a letter; a subpath that crosses itself is
// filled whole. Past maxEvenOddPolys it is left as it is.
func evenOdd(polys []polyline) {
	const maxEvenOddPolys = 256
	if len(polys) < 2 || len(polys) > maxEvenOddPolys {
		return
	}
	for i := range polys {
		if len(polys[i].pts) < 3 {
			continue
		}
		depth := 0
		for j := range polys {
			if i != j && len(polys[j].pts) >= 3 && within(polys[i].pts, polys[j].pts) {
				depth++
			}
		}
		if (area2(polys[i].pts) < 0) != (depth%2 == 1) {
			reversePoints(polys[i].pts)
		}
	}
}

func reversePoints(pts []f32.Point) {
	for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
		pts[i], pts[j] = pts[j], pts[i]
	}
}

// addPolys adds closed polygons to path.
func addPolys(path *clip.Path, polys []polyline) {
	for _, p := range polys {
		if len(p.pts) < 3 {
			continue
		}
		path.MoveTo(p.pts[0])
		for _, q := range p.pts[1:] {
			path.LineTo(q)
		}
		path.Close()
	}
}

// dashed cuts lines into the dashes of a pattern, which starts anew on each
// subpath, offset into it. It answers lines as they are when the pattern
// draws nothing apart or would make more than maxDashes dashes.
func dashed(lines []polyline, pattern []float32, offset float32) []polyline {
	if len(pattern) == 0 {
		return lines
	}
	if len(pattern)%2 == 1 {
		pattern = append(append([]float32(nil), pattern...), pattern...)
	}
	var period float32
	for _, d := range pattern {
		period += max(d, 0)
	}
	if !(period > 0) {
		return lines
	}
	var total float32
	for _, l := range lines {
		for i := 1; i < len(l.pts); i++ {
			total += length(l.pts[i].Sub(l.pts[i-1]))
		}
		if l.closed && len(l.pts) > 1 {
			total += length(l.pts[0].Sub(l.pts[len(l.pts)-1]))
		}
	}
	if total/period*float32(len(pattern)) > maxDashes {
		return lines
	}
	var out []polyline
	for _, l := range lines {
		pts := l.pts
		if l.closed && len(pts) > 1 {
			pts = append(append([]f32.Point(nil), pts...), pts[0])
		}
		// Where in the pattern the subpath starts.
		phase := float32(math.Mod(float64(offset), float64(period)))
		if phase < 0 {
			phase += period
		}
		idx := 0
		for range 2 * len(pattern) {
			if phase < max(pattern[idx], 0) {
				break
			}
			phase -= max(pattern[idx], 0)
			idx = (idx + 1) % len(pattern)
		}
		phase = max(phase, 0)
		left := max(pattern[idx], 0) - phase
		on := idx%2 == 0
		var cur *polyline
		if on {
			out = append(out, polyline{pts: []f32.Point{pts[0]}})
			cur = &out[len(out)-1]
		}
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			seg := length(b.Sub(a))
			pos := float32(0)
			for seg-pos > left {
				pos += left
				p := a.Add(b.Sub(a).Mul(pos / seg))
				if on {
					cur.pts = append(cur.pts, p)
					cur = nil
				} else {
					out = append(out, polyline{pts: []f32.Point{p}})
					cur = &out[len(out)-1]
				}
				on = !on
				idx = (idx + 1) % len(pattern)
				left = max(pattern[idx], 0)
			}
			left -= seg - pos
			if on {
				cur.pts = append(cur.pts, b)
			}
		}
	}
	return out
}

// stroker makes the outline of a stroke as polygons all turning one way,
// which the non-zero rule fills as their union: a quadrilateral for each
// line, a wedge or a disc for each join, and the caps.
type stroker struct {
	hw    float32
	cap   int // 0 butt, 1 round, 2 square
	join  int // 0 miter, 1 round, 2 bevel
	miter float32
	tol   float32
	out   []polyline
	total int
}

func (s *stroker) poly(pts ...f32.Point) {
	if s.total >= maxFlatPoints || len(pts) < 3 {
		return
	}
	p := append([]f32.Point(nil), pts...)
	if area2(p) < 0 {
		reversePoints(p)
	}
	s.total += len(p)
	s.out = append(s.out, polyline{pts: p, closed: true})
}

func (s *stroker) disc(c f32.Point) {
	n := 8
	if s.hw > s.tol {
		n = int(math.Ceil(math.Pi / math.Acos(float64(1-s.tol/s.hw))))
	}
	n = min(max(n, 8), 64)
	pts := make([]f32.Point, n)
	for i := range pts {
		a := 2 * math.Pi * float64(i) / float64(n)
		pts[i] = c.Add(f32.Pt(float32(math.Cos(a))*s.hw, float32(math.Sin(a))*s.hw))
	}
	s.poly(pts...)
}

func perp(d f32.Point) f32.Point { return f32.Pt(-d.Y, d.X) }

func (s *stroker) line(l polyline) {
	// Points apart, and a closing point that is the first left out.
	pts := make([]f32.Point, 0, len(l.pts))
	for _, p := range l.pts {
		if len(pts) == 0 || p != pts[len(pts)-1] {
			pts = append(pts, p)
		}
	}
	closed := l.closed
	if closed && len(pts) > 1 && pts[0] == pts[len(pts)-1] {
		pts = pts[:len(pts)-1]
	}
	if len(pts) == 1 {
		// A subpath of no length shows its caps: a dot, a square.
		p := pts[0]
		switch s.cap {
		case 1:
			s.disc(p)
		case 2:
			h := s.hw
			s.poly(p.Add(f32.Pt(-h, -h)), p.Add(f32.Pt(h, -h)), p.Add(f32.Pt(h, h)), p.Add(f32.Pt(-h, h)))
		}
		return
	}
	if len(pts) < 2 {
		return
	}
	n := len(pts)
	segs := n - 1
	if closed {
		segs = n
	}
	dir := func(i int) f32.Point {
		a, b := pts[i%n], pts[(i+1)%n]
		d := b.Sub(a)
		return d.Mul(1 / length(d))
	}
	for i := 0; i < segs; i++ {
		a, b := pts[i%n], pts[(i+1)%n]
		nrm := perp(dir(i)).Mul(s.hw)
		s.poly(a.Add(nrm), b.Add(nrm), b.Sub(nrm), a.Sub(nrm))
	}
	// Joins: at every point between two lines.
	first, last := 1, n-2
	if closed {
		first, last = 0, n-1
	}
	for i := first; i <= last; i++ {
		d0, d1 := dir((i+segs-1)%segs), dir(i%segs)
		if !closed {
			d0, d1 = dir(i-1), dir(i)
		}
		s.joinAt(pts[i], d0, d1)
	}
	if closed {
		return
	}
	for end, p := range [2]f32.Point{pts[0], pts[n-1]} {
		d := dir(0)
		if end == 1 {
			d = dir(n - 2).Mul(-1)
		}
		switch s.cap {
		case 1:
			s.disc(p)
		case 2:
			nrm := perp(d).Mul(s.hw)
			back := p.Sub(d.Mul(s.hw))
			s.poly(p.Add(nrm), back.Add(nrm), back.Sub(nrm), p.Sub(nrm))
		}
	}
}

func (s *stroker) joinAt(p, d0, d1 f32.Point) {
	cross := d0.X*d1.Y - d0.Y*d1.X
	dot := d0.X*d1.X + d0.Y*d1.Y
	if abs32(cross) < 1e-6 && dot > 0 {
		return
	}
	if s.join == 1 {
		s.disc(p)
		return
	}
	// The outer side of the turn.
	side := float32(1)
	if cross > 0 {
		side = -1
	}
	n0, n1 := perp(d0).Mul(s.hw*side), perp(d1).Mul(s.hw*side)
	if s.join == 0 {
		// The miter's length over the stroke's width is 1/cos of half the
		// turn.
		half := float32(math.Sqrt(float64(max((1+dot)/2, 0))))
		if half > 1e-6 && 1/half <= s.miter {
			mid := n0.Add(n1)
			if l := length(mid); l > 0 {
				tip := p.Add(mid.Mul(s.hw / half / l))
				s.poly(p, p.Add(n0), tip, p.Add(n1))
				return
			}
		}
	}
	s.poly(p, p.Add(n0), p.Add(n1))
}

// maxCrossingSegments bounds the lines selfCrossing looks over; a path of
// more is taken to cross none.
const maxCrossingSegments = 2048

// selfCrossing reports whether a subpath crosses itself, which evenOdd
// cannot turn into a fill by the non-zero rule.
func selfCrossing(polys []polyline) bool {
	total := 0
	for _, p := range polys {
		total += len(p.pts)
	}
	if total > maxCrossingSegments {
		return false
	}
	for _, p := range polys {
		n := len(p.pts)
		for i := 0; i < n; i++ {
			a, b := p.pts[i], p.pts[(i+1)%n]
			for j := i + 2; j < n; j++ {
				if i == 0 && j == n-1 {
					continue
				}
				if segmentsCross(a, b, p.pts[j], p.pts[(j+1)%n]) {
					return true
				}
			}
		}
	}
	return false
}

func segmentsCross(a, b, c, d f32.Point) bool {
	side := func(p, q, r f32.Point) float32 { return (q.X-p.X)*(r.Y-p.Y) - (q.Y-p.Y)*(r.X-p.X) }
	d1, d2 := side(c, d, a), side(c, d, b)
	d3, d4 := side(a, b, c), side(a, b, d)
	return (d1 > 0) != (d2 > 0) && (d3 > 0) != (d4 > 0) && d1 != 0 && d2 != 0 && d3 != 0 && d4 != 0
}

// evenOddMask is the coverage of w × h pixels by polygons, of pixel
// coordinates, by the even-odd rule: four lines of samples to a pixel, each
// covered exactly along it.
func evenOddMask(polys []polyline, w, h int) []float32 {
	const sub = 4
	m := make([]float32, w*h)
	var xs []float32
	for y := range h {
		row := m[y*w : (y+1)*w]
		for s := range sub {
			sy := float32(y) + (float32(s)+0.5)/sub
			xs = xs[:0]
			for _, p := range polys {
				n := len(p.pts)
				for i := range n {
					a, b := p.pts[i], p.pts[(i+1)%n]
					if (a.Y <= sy) != (b.Y <= sy) {
						xs = append(xs, a.X+(sy-a.Y)*(b.X-a.X)/(b.Y-a.Y))
					}
				}
			}
			sortFloats(xs)
			for i := 0; i+1 < len(xs); i += 2 {
				coverSpan(row, xs[i], xs[i+1], 1.0/sub)
			}
		}
	}
	return m
}

// coverSpan adds weight times how much of each pixel of row [x0, x1] covers.
func coverSpan(row []float32, x0, x1, weight float32) {
	x0, x1 = max(x0, 0), min(x1, float32(len(row)))
	if !(x1 > x0) {
		return
	}
	i0, i1 := int(x0), int(x1)
	if i0 == i1 {
		row[i0] += (x1 - x0) * weight
		return
	}
	row[i0] += (float32(i0+1) - x0) * weight
	for i := i0 + 1; i < i1; i++ {
		row[i] += weight
	}
	if i1 < len(row) {
		row[i1] += (x1 - float32(i1)) * weight
	}
}

func sortFloats(xs []float32) {
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
}
