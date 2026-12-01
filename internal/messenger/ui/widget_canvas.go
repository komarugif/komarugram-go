// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"cmp"
	"image"
	"image/color"
	"math"
	"slices"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/pkg/litehtml"

	"gioui.org/f32"
)

// A widget's <canvas> is a bitmap of its own, drawn on the CPU by the
// steps twidget's canvas interpreter resolved (litehtml.CanvasOp: paths in
// canvas pixels, the transform applied), as Telegram Desktop's backend
// draws them with QPainter (twidget's qt_backend.cpp): each step on its
// own, its coverage antialiased, then its globalAlpha, its shadow and its
// composite mode applied as a whole, within its clip. The bitmap is
// premultiplied sRGB, as a browser's canvas, and the painter draws its
// last batch as a picture (canvasPicture), blended over the bubble as a
// browser blends it.
//
// The steps come from a renderer a widget may have taken over: what a
// batch draws is bounded (maxCanvasBatchWork), every number is checked
// finite by pkg/litehtml and clamped to the bitmap here, a matrix that
// flattens draws nothing, and a panic drops the batch, not the renderer.

// The bounds of a widget's canvases. Profile 1 stops a widget whose
// canvases hold more than 2048² pixels together (limit.canvas-pixels);
// past it here a canvas is dropped, as Telegram Desktop drops one past its
// own bound. A batch touches at most maxCanvasBatchWork pixels, its steps'
// boxes, clips and copies together; the rest of it is not drawn (profile
// 1 allows 4000 commands a canvas a task, each of which may cover the
// canvas). A shadow is blurred over at most maxCanvasShadowPixels.
const (
	maxWidgetCanvasPixels = 2048 * 2048
	maxCanvasBatchWork    = 32 << 20
	maxCanvasShadowPixels = 1 << 20
	// canvasSub is the lines of samples a row of pixels is covered by,
	// each exactly along it; canvasTol how far a curve's lines are from it,
	// in canvas pixels.
	canvasSub = 4
	canvasTol = 0.2
)

// widgetCanvas is a canvas's bitmap: pix is drawn on the renderer's
// goroutine, shown is its last batch for the painter, under mu.
type widgetCanvas struct {
	w, h int
	pix  []byte

	mu     sync.Mutex
	shown  []byte
	serial uint64
}

func (c *widgetCanvas) publish(serial uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.shown) != len(c.pix) {
		c.shown = make([]byte, len(c.pix))
	}
	copy(c.shown, c.pix)
	c.serial = serial
}

func (c *widgetCanvas) shownSerial() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.serial
}

// canvasSource is a picture of the widget's as premultiplied sRGB, for a
// canvas to draw.
type canvasSource struct {
	serial uint64
	pix    []byte
	w, h   int
}

// canvasScratch is what drawing a canvas reuses from step to step, on the
// renderer's goroutine.
type canvasScratch struct {
	mask   []float32
	shadow []float32
	edges  []canvasEdge
	active []int
	xs     []canvasCross
	self   []byte
	// clip is the coverage of the clips clipOf over a canvas of clipW ×
	// clipH, non-zero within clipBox only.
	clip         []float32
	clipOf       []litehtml.CanvasClip
	clipW, clipH int
	clipBox      image.Rectangle
	clipValid    bool
}

// CanvasRun draws a batch onto canvas id, made or made anew at w × h.
func (b *widgetBackend) CanvasRun(id, w, h int, ops []litehtml.CanvasOp) {
	b.mu.Lock()
	b.canvasBatches++
	c := b.canvases[id]
	others := b.canvasPixels
	if c != nil {
		others -= c.w * c.h
	}
	if w <= 0 || h <= 0 || w > litehtml.MaxCanvasSide || h > litehtml.MaxCanvasSide || others+w*h > maxWidgetCanvasPixels {
		if c != nil {
			delete(b.canvases, id)
			b.canvasPixels = others
		}
		b.mu.Unlock()
		b.canvasSerial.Add(1)
		return
	}
	if c == nil || c.w != w || c.h != h {
		c = &widgetCanvas{w: w, h: h, pix: make([]byte, w*h*4)}
		b.canvases[id] = c
		b.canvasPixels = others + w*h
	}
	b.mu.Unlock()
	started := time.Now()
	defer func() {
		b.mu.Lock()
		b.canvasTook += time.Since(started)
		b.mu.Unlock()
	}()
	r := canvasRaster{b: b, c: c, id: id, s: &b.scratch, work: maxCanvasBatchWork}
	if r.s.clipW != w || r.s.clipH != h {
		r.s.clipValid = false
	}
	if crash.Guard("widget: canvas", func() {
		for i := range ops {
			if r.work <= 0 {
				break
			}
			r.op(&ops[i])
		}
	}) != nil {
		b.mu.Lock()
		b.canvasFailed++
		b.mu.Unlock()
	}
	c.publish(b.canvasSerial.Add(1))
}

// CanvasRead is getImageData: straight RGBA, transparent outside the
// bitmap.
func (b *widgetBackend) CanvasRead(id, x, y, w, h int, rgba []byte) bool {
	b.mu.Lock()
	c := b.canvases[id]
	b.mu.Unlock()
	clear(rgba)
	if c == nil {
		return true
	}
	if w <= 0 || h <= 0 || len(rgba) < w*h*4 {
		return true
	}
	x0, y0 := max(x, 0), max(y, 0)
	x1, y1 := min(x+w, c.w), min(y+h, c.h)
	for row := y0; row < y1; row++ {
		for col := x0; col < x1; col++ {
			s := c.pix[(row*c.w+col)*4:][:4]
			d := rgba[((row-y)*w+(col-x))*4:][:4]
			if a := s[3]; a > 0 {
				d[0], d[1], d[2], d[3] = unpremul(s[0], a), unpremul(s[1], a), unpremul(s[2], a), a
			}
		}
	}
	return true
}

// CanvasRelease lets a canvas go.
func (b *widgetBackend) CanvasRelease(id int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c := b.canvases[id]; c != nil {
		b.canvasPixels -= c.w * c.h
		delete(b.canvases, id)
	}
}

func (b *widgetBackend) canvas(id int) *widgetCanvas {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.canvases[id]
}

// canvasImage is picture id as premultiplied sRGB, made from the texels
// it is kept as once for each decoding.
func (b *widgetBackend) canvasImage(id int) (canvasSource, bool) {
	wi := b.image(id)
	if wi == nil {
		return canvasSource{}, false
	}
	if s, ok := b.sources[id]; ok && s.serial == wi.serial {
		return s, true
	}
	img := wi.img
	s := canvasSource{serial: wi.serial, pix: make([]byte, len(img.Pix)), w: img.Rect.Dx(), h: img.Rect.Dy()}
	for i := 0; i+3 < len(img.Pix); i += 4 {
		p, d := img.Pix[i:i+4:i+4], s.pix[i:i+4:i+4]
		switch p[3] {
		case 0:
		case 255:
			copy(d, p)
		default:
			r, g, bl, a := texelStraight(p)
			d[0], d[1], d[2], d[3] = unit8(r*a), unit8(g*a), unit8(bl*a), unit8(a)
		}
	}
	if b.sources == nil {
		b.sources = map[int]canvasSource{}
	}
	b.sources[id] = s
	return s, true
}

// canvasPicture is canvas id as the painter draws it: its last batch as
// Gio's texels, blended over the bubble as a browser blends it, kept while
// it is drawn.
func (p *widgetPainter) canvasPicture(id int) (*raster, uint64) {
	c := p.backend.canvas(id)
	if c == nil {
		return nil, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.shown == nil {
		return nil, 0
	}
	var k rasterKey
	k.str("canvas")
	k.int(id)
	k.int(int(c.serial))
	k.int(int(p.under.R) | int(p.under.G)<<8 | int(p.under.B)<<16 | int(p.under.A)<<24)
	if r := p.cache.get(k.b); r != nil {
		return r, c.serial
	}
	n := c.w * c.h
	if p.pixels < n {
		return nil, 0
	}
	p.pixels -= n
	img := image.NewRGBA(image.Rect(0, 0, c.w, c.h))
	for i := 0; i+3 < len(c.shown); i += 4 {
		s, d := c.shown[i:i+4:i+4], img.Pix[i:i+4:i+4]
		switch s[3] {
		case 0:
		case 255:
			copy(d, s)
		default:
			p.blend.putPremul(d, premul{srgb(s[0]), srgb(s[1]), srgb(s[2]), srgb(s[3])})
		}
	}
	return p.cache.put(k.b, img), c.serial
}

// canvasMatrix maps (x, y) to (a·x + c·y + e, b·x + d·y + f), as a
// canvas's transform does.
type canvasMatrix [6]float64

func canvasMatrixOf(m [6]float32) canvasMatrix {
	return canvasMatrix{float64(m[0]), float64(m[1]), float64(m[2]), float64(m[3]), float64(m[4]), float64(m[5])}
}

func (m canvasMatrix) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// then is m and then n.
func (m canvasMatrix) then(n canvasMatrix) canvasMatrix {
	return canvasMatrix{
		n[0]*m[0] + n[2]*m[1], n[1]*m[0] + n[3]*m[1],
		n[0]*m[2] + n[2]*m[3], n[1]*m[2] + n[3]*m[3],
		n[0]*m[4] + n[2]*m[5] + n[4], n[1]*m[4] + n[3]*m[5] + n[5],
	}
}

func (m canvasMatrix) det() float64 { return m[0]*m[3] - m[1]*m[2] }

// inverse is the matrix undoing m; ok is false for one that flattens.
func (m canvasMatrix) inverse() (canvasMatrix, bool) {
	det := m.det()
	if !(math.Abs(det) > 1e-12) || math.IsInf(det, 0) {
		return canvasMatrix{}, false
	}
	a, b, c, d := m[3]/det, -m[1]/det, -m[2]/det, m[0]/det
	inv := canvasMatrix{a, b, c, d, -(a*m[4] + c*m[5]), -(b*m[4] + d*m[5])}
	for _, v := range inv {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return canvasMatrix{}, false
		}
	}
	return inv, true
}

// scale is how much m scales lengths, about.
func (m canvasMatrix) scale() float64 { return math.Sqrt(math.Abs(m.det())) }

func mapPolys(polys []polyline, m canvasMatrix) {
	for _, l := range polys {
		for i, p := range l.pts {
			x, y := m.apply(float64(p.X), float64(p.Y))
			l.pts[i] = f32.Pt(float32(x), float32(y))
		}
	}
}

func mapGeometry(g litehtml.Geometry, m canvasMatrix) litehtml.Geometry {
	out := litehtml.Geometry{Ops: g.Ops, Points: make([]float32, len(g.Points))}
	for i := 0; i+1 < len(g.Points); i += 2 {
		x, y := m.apply(float64(g.Points[i]), float64(g.Points[i+1]))
		out.Points[i], out.Points[i+1] = float32(x), float32(y)
	}
	return out
}

// canvasRaster draws one batch onto a canvas.
type canvasRaster struct {
	b    *widgetBackend
	c    *widgetCanvas
	id   int
	s    *canvasScratch
	work int
}

type canvasEdge struct {
	x0, y0, y1, dx float32
	// left is the edge's least x.
	left float32
	dir  int8
}

type canvasCross struct {
	x   float32
	dir int8
}

func (r *canvasRaster) bounds() image.Rectangle { return image.Rect(0, 0, r.c.w, r.c.h) }

func finitePt(p f32.Point) bool {
	return !math.IsNaN(float64(p.X)) && !math.IsInf(float64(p.X), 0) && !math.IsNaN(float64(p.Y)) && !math.IsInf(float64(p.Y), 0)
}

// clampInt is v as an int within lo..hi.
func clampInt(v float64, lo, hi int) int {
	switch {
	case !(v > float64(lo)):
		return lo
	case v >= float64(hi):
		return hi
	}
	return int(v)
}

// coverage is how much of each pixel of within polys cover, by the
// non-zero or the even-odd rule, over the box of them it answers, in
// scratch memory that the next coverage reuses.
func (r *canvasRaster) coverage(polys []polyline, evenOdd bool, within image.Rectangle) (image.Rectangle, []float32) {
	s := r.s
	s.edges = s.edges[:0]
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, l := range polys {
		n := len(l.pts)
		if n < 2 {
			continue
		}
		ok := true
		for _, p := range l.pts {
			ok = ok && finitePt(p)
		}
		if !ok {
			continue
		}
		for i := range n {
			a, b := l.pts[i], l.pts[(i+1)%n]
			minX, maxX = min(minX, float64(a.X)), max(maxX, float64(a.X))
			minY, maxY = min(minY, float64(a.Y)), max(maxY, float64(a.Y))
			if a.Y == b.Y {
				continue
			}
			e := canvasEdge{dir: 1}
			if a.Y > b.Y {
				a, b = b, a
				e.dir = -1
			}
			e.x0, e.y0, e.y1, e.left = a.X, a.Y, b.Y, min(a.X, b.X)
			e.dx = (b.X - a.X) / (b.Y - a.Y)
			s.edges = append(s.edges, e)
		}
	}
	if len(s.edges) == 0 || r.work <= 0 {
		return image.Rectangle{}, nil
	}
	box := image.Rect(
		clampInt(math.Floor(minX), within.Min.X, within.Max.X), clampInt(math.Floor(minY), within.Min.Y, within.Max.Y),
		clampInt(math.Ceil(maxX), within.Min.X, within.Max.X), clampInt(math.Ceil(maxY), within.Min.Y, within.Max.Y))
	if box.Empty() {
		return image.Rectangle{}, nil
	}
	// An edge right of the box only ends the spans of the row: a row
	// whose winding is not zero after the edges kept is covered to its end.
	edges := s.edges[:0]
	for _, e := range s.edges {
		if e.left < float32(box.Max.X) {
			edges = append(edges, e)
		}
	}
	slices.SortFunc(edges, func(a, b canvasEdge) int { return cmp.Compare(a.y0, b.y0) })
	w, h := box.Dx(), box.Dy()
	r.work -= w*h + len(edges)
	if cap(s.mask) < w*h {
		s.mask = make([]float32, w*h)
	}
	mask := s.mask[:w*h]
	clear(mask)
	active := s.active[:0]
	xs := s.xs[:0]
	next := 0
	ox := float32(box.Min.X)
	for y := box.Min.Y; y < box.Max.Y && r.work > 0; y++ {
		row := mask[(y-box.Min.Y)*w : (y-box.Min.Y+1)*w]
		for sub := range canvasSub {
			sy := float32(y) + (float32(sub)+0.5)/canvasSub
			for next < len(edges) && edges[next].y0 <= sy {
				active = append(active, next)
				next++
			}
			k := 0
			xs = xs[:0]
			for _, i := range active {
				e := &edges[i]
				if e.y1 <= sy {
					continue
				}
				active[k] = i
				k++
				xs = append(xs, canvasCross{x: e.x0 + (sy-e.y0)*e.dx - ox, dir: e.dir})
			}
			active = active[:k]
			if len(xs) == 0 {
				continue
			}
			// A crossing, sorted, costs about what 16 pixels drawn do.
			r.work -= 16 * len(xs)
			slices.SortFunc(xs, func(a, b canvasCross) int { return cmp.Compare(a.x, b.x) })
			wind := 0
			for i := range xs {
				if evenOdd {
					wind ^= 1
				} else {
					wind += int(xs[i].dir)
				}
				if wind == 0 {
					continue
				}
				end := float32(w)
				if i+1 < len(xs) {
					end = xs[i+1].x
				}
				coverSpan(row, xs[i].x, end, 1.0/canvasSub)
			}
		}
	}
	s.active, s.xs = active, xs
	return box, mask
}

// clipMask is the coverage of clips over the canvas, nil for none; ok is
// false when they leave nothing.
func (r *canvasRaster) clipMask(clips []litehtml.CanvasClip) ([]float32, image.Rectangle, bool) {
	full := r.bounds()
	if len(clips) == 0 {
		return nil, full, true
	}
	s := r.s
	if s.clipValid && sameClips(s.clipOf, clips) {
		return s.clip, s.clipBox, !s.clipBox.Empty()
	}
	n := r.c.w * r.c.h
	if cap(s.clip) < n {
		s.clip = make([]float32, n)
	}
	s.clip = s.clip[:n]
	clear(s.clip)
	s.clipBox = full
	for i, c := range clips {
		if r.work <= 0 {
			// Past the batch's work the clip is not known: nothing is drawn.
			s.clipValid = false
			return nil, image.Rectangle{}, false
		}
		polys := flatten(&c.Path, canvasTol)
		box, m := r.coverage(polys, c.EvenOdd, s.clipBox)
		r.work -= s.clipBox.Dx() * s.clipBox.Dy()
		for y := s.clipBox.Min.Y; y < s.clipBox.Max.Y; y++ {
			row := s.clip[y*r.c.w : (y+1)*r.c.w]
			for x := s.clipBox.Min.X; x < s.clipBox.Max.X; x++ {
				var v float32
				if (image.Point{x, y}).In(box) {
					v = min(m[(y-box.Min.Y)*box.Dx()+x-box.Min.X], 1)
				}
				if i > 0 {
					v *= row[x]
				}
				row[x] = v
			}
		}
		s.clipBox = box
		if box.Empty() {
			break
		}
	}
	s.clipOf = slices.Clone(clips)
	s.clipW, s.clipH, s.clipValid = r.c.w, r.c.h, true
	return s.clip, s.clipBox, !s.clipBox.Empty()
}

func sameClips(a, b []litehtml.CanvasClip) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].EvenOdd != b[i].EvenOdd || !slices.Equal(a[i].Path.Ops, b[i].Path.Ops) || !slices.Equal(a[i].Path.Points, b[i].Path.Points) {
			return false
		}
	}
	return true
}

// op draws one step.
func (r *canvasRaster) op(o *litehtml.CanvasOp) {
	c := r.c
	switch o.Kind {
	case litehtml.CanvasReset:
		clear(c.pix)
		r.work -= c.w * c.h / 4
		return
	case litehtml.CanvasPutImage:
		r.put(o)
		return
	}
	clip, within, ok := r.clipMask(o.Clips)
	if !ok {
		return
	}
	if o.Kind == litehtml.CanvasClear {
		box, mask := r.coverage(flatten(&o.Path, canvasTol), false, within)
		w := box.Dx()
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				k := min(mask[(y-box.Min.Y)*w+x-box.Min.X], 1)
				if clip != nil {
					k *= clip[y*c.w+x]
				}
				if k <= 0 {
					continue
				}
				p := c.pix[(y*c.w+x)*4:][:4]
				for i := range p {
					p[i] = unit8(srgb(p[i]) * (1 - k))
				}
			}
		}
		return
	}
	m := canvasMatrixOf(o.Matrix)
	inv, ok := m.inverse()
	if !ok {
		return
	}
	var polys []polyline
	var shade func(x, y int) premul
	switch o.Kind {
	case litehtml.CanvasFill:
		polys = flatten(&o.Path, canvasTol)
	case litehtml.CanvasStroke:
		polys = r.stroke(flatten(&o.Path, canvasTol), o, m, inv)
	case litehtml.CanvasText:
		polys = r.text(o, m)
	case litehtml.CanvasImage:
		polys, shade = r.image(o, m, inv)
	}
	if len(polys) == 0 {
		return
	}
	if shade == nil {
		if shade = canvasShader(&o.Paint, inv); shade == nil {
			return
		}
	}
	box, mask := r.coverage(polys, o.EvenOdd && o.Kind == litehtml.CanvasFill, within)
	if box.Empty() && canvasBounded(o.Composite) {
		return
	}
	if o.ShadowColor.A > 0 && (o.ShadowBlur > 0 || o.ShadowX != 0 || o.ShadowY != 0) {
		r.shadow(box, mask, shade, o, clip, within)
	}
	r.draw(box, mask, shade, o.Alpha, o.Composite, clip, within)
}

// stroke is the outline of lines (canvas pixels) stroked in user space,
// where the width and the dashes are, back in canvas pixels.
func (r *canvasRaster) stroke(lines []polyline, o *litehtml.CanvasOp, m, inv canvasMatrix) []polyline {
	if !(o.LineWidth > 0) || len(lines) == 0 {
		return nil
	}
	mapPolys(lines, inv)
	return strokeUser(lines, o, m)
}

func strokeUser(lines []polyline, o *litehtml.CanvasOp, m canvasMatrix) []polyline {
	tol := float32(canvasTol / max(m.scale(), 1e-6))
	lines = dashed(lines, o.Dashes, o.DashOffset)
	st := stroker{hw: o.LineWidth / 2, cap: o.LineCap, join: o.LineJoin, miter: o.MiterLimit, tol: max(tol, 1e-4)}
	for _, l := range lines {
		st.line(l)
	}
	mapPolys(st.out, m)
	return st.out
}

// text is a text's glyphs in canvas pixels, filled or stroked.
func (r *canvasRaster) text(o *litehtml.CanvasOp, m canvasMatrix) []polyline {
	r.b.mu.Lock()
	f := r.b.fonts[o.Font]
	r.b.mu.Unlock()
	if f == nil {
		return nil
	}
	g := canvasTextOutline(f.font, f.size, o.Text)
	if len(g.Ops) == 0 {
		return nil
	}
	sx := float64(o.ScaleX)
	t := canvasMatrix{sx, 0, 0, 1, sx*float64(o.TextDX) + float64(o.X), float64(o.Y)}.then(m)
	if o.StrokeText {
		if _, ok := t.inverse(); !ok || !(o.LineWidth > 0) {
			return nil
		}
		return strokeUser(flatten(&g, canvasTol/float32(max(t.scale(), 1e-6))), o, t)
	}
	g = mapGeometry(g, t)
	return flatten(&g, canvasTol)
}

// image is the box an image or a canvas is drawn into, in canvas pixels,
// and how it is sampled.
func (r *canvasRaster) image(o *litehtml.CanvasOp, m, inv canvasMatrix) ([]polyline, func(x, y int) premul) {
	var src canvasSource
	if o.Canvas != 0 {
		c := r.b.canvas(o.Canvas)
		if c == nil {
			return nil, nil
		}
		src = canvasSource{pix: c.pix, w: c.w, h: c.h}
		if c == r.c {
			// A canvas drawn onto itself reads a copy taken before.
			r.s.self = append(r.s.self[:0], c.pix...)
			src.pix = r.s.self
			r.work -= c.w * c.h
		}
	} else {
		var ok bool
		if src, ok = r.b.canvasImage(o.Image); !ok {
			return nil, nil
		}
	}
	sr := o.Src
	if sr.W < 0 {
		sr = litehtml.Rect{W: float32(src.w), H: float32(src.h)}
	}
	d := o.Dst
	if d.W == 0 || d.H == 0 || sr.W == 0 || sr.H == 0 || src.w == 0 || src.h == 0 {
		return nil, nil
	}
	// The pixels of the source taken, within the picture.
	x0 := clampInt(math.Floor(float64(min(sr.X, sr.X+sr.W))), 0, src.w)
	x1 := clampInt(math.Ceil(float64(max(sr.X, sr.X+sr.W))), 0, src.w)
	y0 := clampInt(math.Floor(float64(min(sr.Y, sr.Y+sr.H))), 0, src.h)
	y1 := clampInt(math.Ceil(float64(max(sr.Y, sr.Y+sr.H))), 0, src.h)
	if x1 <= x0 || y1 <= y0 {
		return nil, nil
	}
	corner := func(x, y float32) f32.Point {
		cx, cy := m.apply(float64(x), float64(y))
		return f32.Pt(float32(cx), float32(cy))
	}
	quad := []polyline{{pts: []f32.Point{corner(d.X, d.Y), corner(d.X+d.W, d.Y), corner(d.X+d.W, d.Y+d.H), corner(d.X, d.Y+d.H)}, closed: true}}
	kx, ky := float64(sr.W)/float64(d.W), float64(sr.H)/float64(d.H)
	smooth := o.Smoothing
	shade := func(x, y int) premul {
		ux, uy := inv.apply(float64(x)+0.5, float64(y)+0.5)
		ix := float64(sr.X) + (ux-float64(d.X))*kx
		iy := float64(sr.Y) + (uy-float64(d.Y))*ky
		return sampleCanvas(&src, ix, iy, x0, y0, x1, y1, smooth)
	}
	return quad, shade
}

// sampleCanvas is a picture's colour at (x, y), within x0..x1, y0..y1.
func sampleCanvas(s *canvasSource, x, y float64, x0, y0, x1, y1 int, smooth bool) premul {
	px := func(ix, iy int) premul {
		ix, iy = min(max(ix, x0), x1-1), min(max(iy, y0), y1-1)
		p := s.pix[(iy*s.w+ix)*4:][:4]
		return premul{srgb(p[0]), srgb(p[1]), srgb(p[2]), srgb(p[3])}
	}
	if math.IsNaN(x) || math.IsNaN(y) {
		return premul{}
	}
	x = min(max(x, float64(x0)-1), float64(x1)+1)
	y = min(max(y, float64(y0)-1), float64(y1)+1)
	if !smooth {
		return px(int(math.Floor(x)), int(math.Floor(y)))
	}
	fx, fy := x-0.5, y-0.5
	ix, iy := int(math.Floor(fx)), int(math.Floor(fy))
	tx, ty := float32(fx-math.Floor(fx)), float32(fy-math.Floor(fy))
	a, b, c, d := px(ix, iy), px(ix+1, iy), px(ix, iy+1), px(ix+1, iy+1)
	var out premul
	for i := range out {
		top := a[i] + (b[i]-a[i])*tx
		bot := c[i] + (d[i]-c[i])*tx
		out[i] = top + (bot-top)*ty
	}
	return out
}

// canvasShader is a paint's colour at a canvas pixel: a colour, or a
// gradient in user space. Nil for one that paints nothing.
func canvasShader(p *litehtml.CanvasPaint, inv canvasMatrix) func(x, y int) premul {
	if p.Kind == 0 || len(p.Stops) == 0 {
		c := premulOf(color.NRGBA{R: p.Color.R, G: p.Color.G, B: p.Color.B, A: p.Color.A})
		if p.Kind != 0 {
			// A gradient of no stops paints transparent black.
			return nil
		}
		return func(int, int) premul { return c }
	}
	ramp := newRamp(p.Stops, func(c litehtml.Color) color.NRGBA { return color.NRGBA{R: c.R, G: c.G, B: c.B, A: c.A} })
	a := [6]float64{}
	for i, v := range p.Args {
		a[i] = float64(v)
	}
	user := func(x, y int) (float64, float64) { return inv.apply(float64(x)+0.5, float64(y)+0.5) }
	switch p.Kind {
	case 1:
		dx, dy := a[2]-a[0], a[3]-a[1]
		l2 := dx*dx + dy*dy
		if !(l2 > 0) {
			return nil
		}
		return func(x, y int) premul {
			ux, uy := user(x, y)
			return ramp.at(float32(((ux-a[0])*dx + (uy-a[1])*dy) / l2))
		}
	case 2:
		x0, y0, r0, x1, y1, r1 := a[0], a[1], a[2], a[3], a[4], a[5]
		if x0 == x1 && y0 == y1 && r0 == r1 {
			return nil
		}
		dcx, dcy, dr := x1-x0, y1-y0, r1-r0
		qa := dcx*dcx + dcy*dcy - dr*dr
		return func(x, y int) premul {
			ux, uy := user(x, y)
			t, ok := radialT2(ux-x0, uy-y0, dcx, dcy, r0, dr, qa)
			if !ok {
				return premul{}
			}
			return ramp.at(float32(t))
		}
	case 3:
		start, cx, cy := a[0], a[1], a[2]
		return func(x, y int) premul {
			ux, uy := user(x, y)
			t := math.Mod(math.Atan2(uy-cy, ux-cx)-start, 2*math.Pi)
			if t < 0 {
				t += 2 * math.Pi
			}
			return ramp.at(float32(t / (2 * math.Pi)))
		}
	}
	return nil
}

// radialT2 is the canvas's two-circle gradient at p (from the first
// centre): the largest t whose circle passes through p with a radius not
// negative.
func radialT2(px, py, dcx, dcy, r0, dr, qa float64) (float64, bool) {
	qb := px*dcx + py*dcy + r0*dr
	qc := px*px + py*py - r0*r0
	ok := func(t float64) bool { return r0+t*dr >= 0 }
	if math.Abs(qa) < 1e-9 {
		if qb == 0 {
			return 0, false
		}
		t := qc / (2 * qb)
		return t, ok(t)
	}
	disc := qb*qb - qa*qc
	if disc < 0 {
		return 0, false
	}
	sq := math.Sqrt(disc)
	t1, t2 := (qb+sq)/qa, (qb-sq)/qa
	if t1 < t2 {
		t1, t2 = t2, t1
	}
	if ok(t1) {
		return t1, true
	}
	return t2, ok(t2)
}

// canvasBounded reports whether a composite mode leaves the canvas as it
// is where the source is transparent.
func canvasBounded(mode litehtml.Composite) bool {
	switch mode {
	case 1, 2, 5, 7, 9: // source-in, source-out, destination-in, destination-atop, copy
		return false
	}
	return true
}

// draw composites a source over box: shade's colour, scaled by the mask's
// coverage and alpha, by mode, within the clip.
func (r *canvasRaster) draw(box image.Rectangle, mask []float32, shade func(x, y int) premul, alpha float32, mode litehtml.Composite, clip []float32, within image.Rectangle) {
	c := r.c
	w := box.Dx()
	bounded := canvasBounded(mode)
	r.work -= w * box.Dy()
	for y := box.Min.Y; y < box.Max.Y; y++ {
		mrow := mask[(y-box.Min.Y)*w : (y-box.Min.Y+1)*w]
		if mode == 0 {
			r.sourceOver(y, box.Min.X, mrow, shade, alpha, clip)
			continue
		}
		for x := box.Min.X; x < box.Max.X; x++ {
			cov := mrow[x-box.Min.X]
			if cov <= 0 && bounded {
				continue
			}
			k := float32(1)
			if clip != nil {
				if k = clip[y*c.w+x]; k <= 0 {
					continue
				}
			}
			var s premul
			if cov = min(cov, 1) * alpha; cov > 0 {
				s = shade(x, y)
				for i := range s {
					s[i] *= cov
				}
			}
			canvasBlend(c.pix[(y*c.w+x)*4:][:4], s, mode, k)
		}
	}
	if bounded {
		return
	}
	// Elsewhere the source is transparent: the modes that keep nothing of
	// the canvas under it clear it, within the clip.
	r.work -= within.Dx() * within.Dy()
	for y := within.Min.Y; y < within.Max.Y; y++ {
		for x := within.Min.X; x < within.Max.X; x++ {
			if (image.Point{x, y}).In(box) {
				continue
			}
			k := float32(1)
			if clip != nil {
				k = clip[y*c.w+x]
			}
			if k > 0 {
				canvasBlend(c.pix[(y*c.w+x)*4:][:4], premul{}, mode, k)
			}
		}
	}
}

// sourceOver draws a row of a source by source-over, the mode of nearly
// every step: s + d·(1 − αs).
func (r *canvasRaster) sourceOver(y, x0 int, mrow []float32, shade func(x, y int) premul, alpha float32, clip []float32) {
	c := r.c
	row := c.pix[y*c.w*4 : (y+1)*c.w*4]
	for j, cov := range mrow {
		if cov <= 0 {
			continue
		}
		x := x0 + j
		cov = min(cov, 1) * alpha
		if clip != nil {
			cov *= clip[y*c.w+x]
			if cov <= 0 {
				continue
			}
		}
		s := shade(x, y)
		p := row[x*4 : x*4+4 : x*4+4]
		if cov >= 1 && s[3] >= 1 {
			p[0], p[1], p[2], p[3] = unit8(s[0]), unit8(s[1]), unit8(s[2]), 255
			continue
		}
		f := 1 - s[3]*cov
		p[0] = unit8(s[0]*cov + srgb(p[0])*f)
		p[1] = unit8(s[1]*cov + srgb(p[1])*f)
		p[2] = unit8(s[2]*cov + srgb(p[2])*f)
		p[3] = unit8(s[3]*cov + srgb(p[3])*f)
	}
}

// shadow draws a step's shadow: its alpha blurred, offset in canvas
// pixels whatever the transform, in the shadow's colour.
func (r *canvasRaster) shadow(box image.Rectangle, mask []float32, shade func(x, y int) premul, o *litehtml.CanvasOp, clip []float32, within image.Rectangle) {
	if box.Empty() {
		return
	}
	sigma := float32(o.ShadowBlur / 2)
	pad := int(math.Ceil(float64(3 * sigma)))
	dx, dy := clampInt(math.Round(float64(o.ShadowX)), -1<<20, 1<<20), clampInt(math.Round(float64(o.ShadowY)), -1<<20, 1<<20)
	area := box.Inset(-pad)
	if area.Dx()*area.Dy() > maxCanvasShadowPixels {
		return
	}
	w, h := area.Dx(), area.Dy()
	s := r.s
	if cap(s.shadow) < w*h {
		s.shadow = make([]float32, w*h)
	}
	sm := s.shadow[:w*h]
	clear(sm)
	bw := box.Dx()
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			if cov := mask[(y-box.Min.Y)*bw+x-box.Min.X]; cov > 0 {
				sm[(y-area.Min.Y)*w+x-area.Min.X] = min(cov, 1) * shade(x, y)[3]
			}
		}
	}
	if sigma > 0 {
		blurMask(sm, w, h, sigma)
	}
	r.work -= 4 * w * h
	// The blurred alpha, moved by the offset, as the coverage of a step of
	// the shadow's colour.
	at := area.Add(image.Pt(dx, dy)).Intersect(within)
	if at.Empty() {
		return
	}
	aw := at.Dx()
	moved := make([]float32, aw*at.Dy())
	for y := at.Min.Y; y < at.Max.Y; y++ {
		for x := at.Min.X; x < at.Max.X; x++ {
			moved[(y-at.Min.Y)*aw+x-at.Min.X] = sm[(y-dy-area.Min.Y)*w+x-dx-area.Min.X]
		}
	}
	col := premulOf(color.NRGBA{R: o.ShadowColor.R, G: o.ShadowColor.G, B: o.ShadowColor.B, A: o.ShadowColor.A})
	r.draw(at, moved, func(int, int) premul { return col }, o.Alpha, o.Composite, clip, within)
}

// put is putImageData: straight RGBA written as it is, past the
// transform, alpha, shadow, clip and composite.
func (r *canvasRaster) put(o *litehtml.CanvasOp) {
	c := r.c
	ox, oy := clampInt(float64(o.Dst.X), -1<<24, 1<<24), clampInt(float64(o.Dst.Y), -1<<24, 1<<24)
	x0, y0 := max(ox, 0), max(oy, 0)
	x1, y1 := min(ox+o.W, c.w), min(oy+o.H, c.h)
	if len(o.RGBA) < o.W*o.H*4 {
		return
	}
	r.work -= max(x1-x0, 0) * max(y1-y0, 0)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			s := o.RGBA[((y-oy)*o.W+x-ox)*4:][:4]
			d := c.pix[(y*c.w+x)*4:][:4]
			a := srgb(s[3])
			d[0], d[1], d[2], d[3] = unit8(srgb(s[0])*a), unit8(srgb(s[1])*a), unit8(srgb(s[2])*a), s[3]
		}
	}
}

// canvasBlend composites s over the pixel p by mode, by k of the clip.
func canvasBlend(p []byte, s premul, mode litehtml.Composite, k float32) {
	d := premul{srgb(p[0]), srgb(p[1]), srgb(p[2]), srgb(p[3])}
	out := canvasComposite(s, d, mode)
	for i := range out {
		v := out[i]
		if k < 1 {
			v = d[i] + (v-d[i])*k
		}
		p[i] = unit8(v)
	}
}

// canvasComposite is globalCompositeOperation's result of s over d, both
// premultiplied.
func canvasComposite(s, d premul, mode litehtml.Composite) premul {
	as, ad := s[3], d[3]
	pd := func(fa, fb float32) premul {
		return premul{s[0]*fa + d[0]*fb, s[1]*fa + d[1]*fb, s[2]*fa + d[2]*fb, s[3]*fa + d[3]*fb}
	}
	switch mode {
	case 0: // source-over
		return pd(1, 1-as)
	case 1: // source-in
		return pd(ad, 0)
	case 2: // source-out
		return pd(1-ad, 0)
	case 3: // source-atop
		return pd(ad, 1-as)
	case 4: // destination-over
		return pd(1-ad, 1)
	case 5: // destination-in
		return pd(0, as)
	case 6: // destination-out
		return pd(0, 1-as)
	case 7: // destination-atop
		return pd(1-ad, as)
	case 8: // lighter
		o := pd(1, 1)
		for i := range o {
			o[i] = min(o[i], 1)
		}
		return o
	case 9: // copy
		return s
	case 10: // xor
		return pd(1-ad, 1-as)
	}
	// The blend modes, over source-over: the colour where both are is
	// B(Cs, Cd).
	var cs, cd [3]float32
	for i := range 3 {
		if as > 0 {
			cs[i] = min(s[i]/as, 1)
		}
		if ad > 0 {
			cd[i] = min(d[i]/ad, 1)
		}
	}
	var b [3]float32
	if mode >= 22 {
		b = blendNonSeparable(mode, cs, cd)
	} else {
		for i := range 3 {
			b[i] = blendChannel(mode, cs[i], cd[i])
		}
	}
	var out premul
	out[3] = as + ad - as*ad
	for i := range 3 {
		out[i] = s[i]*(1-ad) + d[i]*(1-as) + as*ad*b[i]
	}
	return out
}

func blendChannel(mode litehtml.Composite, cs, cd float32) float32 {
	hard := func(cs, cd float32) float32 {
		if cs <= 0.5 {
			return cd * 2 * cs
		}
		s := 2*cs - 1
		return cd + s - cd*s
	}
	switch mode {
	case 11: // multiply
		return cs * cd
	case 12: // screen
		return cs + cd - cs*cd
	case 13: // overlay
		return hard(cd, cs)
	case 14: // darken
		return min(cs, cd)
	case 15: // lighten
		return max(cs, cd)
	case 16: // color-dodge
		switch {
		case cd <= 0:
			return 0
		case cs >= 1:
			return 1
		}
		return min(1, cd/(1-cs))
	case 17: // color-burn
		switch {
		case cd >= 1:
			return 1
		case cs <= 0:
			return 0
		}
		return 1 - min(1, (1-cd)/cs)
	case 18: // hard-light
		return hard(cs, cd)
	case 19: // soft-light
		if cs <= 0.5 {
			return cd - (1-2*cs)*cd*(1-cd)
		}
		dd := float32(math.Sqrt(float64(cd)))
		if cd <= 0.25 {
			dd = ((16*cd-12)*cd + 4) * cd
		}
		return cd + (2*cs-1)*(dd-cd)
	case 20: // difference
		return abs32(cs - cd)
	case 21: // exclusion
		return cs + cd - 2*cs*cd
	}
	return cs
}

// blendNonSeparable is hue, saturation, color and luminosity, as
// Compositing and Blending Level 1 defines them.
func blendNonSeparable(mode litehtml.Composite, cs, cd [3]float32) [3]float32 {
	lum := func(c [3]float32) float32 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }
	clipColor := func(c [3]float32) [3]float32 {
		l := lum(c)
		n, x := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
		for i := range c {
			if n < 0 && l-n > 0 {
				c[i] = l + (c[i]-l)*l/(l-n)
			}
			if x > 1 && x-l > 0 {
				c[i] = l + (c[i]-l)*(1-l)/(x-l)
			}
		}
		return c
	}
	setLum := func(c [3]float32, l float32) [3]float32 {
		d := l - lum(c)
		return clipColor([3]float32{c[0] + d, c[1] + d, c[2] + d})
	}
	sat := func(c [3]float32) float32 { return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2]) }
	setSat := func(c [3]float32, s float32) [3]float32 {
		n, x := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
		var out [3]float32
		if x > n {
			for i := range c {
				out[i] = (c[i] - n) * s / (x - n)
			}
		}
		return out
	}
	switch mode {
	case 22: // hue
		return setLum(setSat(cs, sat(cd)), lum(cd))
	case 23: // saturation
		return setLum(setSat(cd, sat(cs)), lum(cd))
	case 24: // color
		return setLum(cs, lum(cd))
	}
	return setLum(cd, lum(cs)) // luminosity
}
