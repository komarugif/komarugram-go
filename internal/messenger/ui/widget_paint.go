// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"math"

	"komarugram/pkg/litehtml"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
)

// widgetPainter draws an HTML widget's display list (pkg/litehtml, twidget's
// DisplayList) with Gio: rectangles, borders, ellipses, text, images,
// gradients, clips, SVG paths, groups with their transforms and opacity, box
// shadows, filters and backdrop filters, in the order they come, as
// twidget's own painters do (platforms/web/painter.ts).
//
// Text is shaped by the shaper it is given, the window's, in the fonts the
// widget's backend made: the backend measured it with a shaper of the same
// fonts (defaults.NewShaper), so it is drawn where twidget laid it out.
// What Gio lacks is drawn on the CPU into images the painter keeps while
// they are drawn (widget_raster.go): radial and conic gradients, the colours
// of linear ones, box shadows. What a filter, a drop shadow or a backdrop
// filter blurs is drawn by the GPU off the frame and blurred on the CPU
// (widget_offscreen.go); colour functions change the colours drawn, and a
// picture's pixels.
//
// A display list comes from a renderer a widget may have taken over:
// pkg/litehtml has checked its numbers, counts and nesting, and what a paint
// does with them is bounded here too (maxPaint…, the rasters' bounds).
type widgetPainter struct {
	backend *widgetBackend
	cache   rasterCache
	jobs    *offscreenJobs
	// invalidate is called when a picture drawn off the frame is ready,
	// for the widget to be painted again; nil for none.
	invalidate func()

	// One paint's:
	ops    *op.Ops
	shaper *text.Shaper
	list   litehtml.DisplayList
	// ends is where each push of list is popped, len(list) for none.
	ends []int32
	// root maps CSS px onto the device pixels of the widget, and tf the
	// coordinates of what is drawn now.
	root, tf f32.Affine2D
	// view is the widget's device pixels, size its CSS px.
	view viewRect
	size f32.Point
	// under is what lies under the widget, for its backdrop filters, and
	// blend makes Gio blend over it as a browser does.
	under color.NRGBA
	blend blendFix
	// fx are the colour functions of the filters drawn through, the
	// outermost first; sil the colour of a drop shadow being drawn, which
	// comes after the functions fx[silAt:].
	fx    []colorMatrix
	sil   *color.NRGBA
	silAt int
	// alpha stands in for an opacity layer past maxPaintLayers.
	alpha     float32
	replaying bool
	// What the paint may still do.
	work, layers, blurs, replays, pixels int
	// stale are the pictures of the slots the last paint drew, staleNext
	// this paint's; slotN counts this paint's slots (widget_offscreen.go).
	stale, staleNext map[string]*raster
	slotN            int
	// blurStats count the pictures a paint drew blurred: fresh, the last
	// one of its slot while the next is made, or missing (drawn without).
	blurStats struct{ fresh, stale, missing int }
	// points are the points paths may still be made into.
	points int

	glyphs []text.Glyph
}

// viewRect is a rectangle of device pixels.
type viewRect struct{ Min, Max f32.Point }

// widgetPaint says how a display list is drawn.
type widgetPaint struct {
	// Scale is the device pixels to the CSS px.
	Scale float32
	// Size is the widget's, in CSS px: nothing is drawn past it.
	Size f32.Point
	// Under is the colour under the widget, its bubble's, which a backdrop
	// filter sees under what the widget drew.
	Under color.NRGBA
}

// The bounds of one paint. Telegram's strict policy has a widget stop at 16
// boxes with shadows, filters or transparency, and 2 with backdrop filters;
// a renderer taken over may ask for more.
const (
	// maxPaintLayers bounds the opacity layers; past them a group's
	// opacity is its colours'.
	maxPaintLayers = 64
	// maxPaintBlurs bounds the pictures a paint asks to be drawn off the
	// frame; past them a filter does not blur.
	maxPaintBlurs = 16
	// maxPaintReplays bounds the times a part of the list is drawn again,
	// for a drop shadow or a backdrop filter, which a part drawn again
	// does not do.
	maxPaintReplays = 8
	// maxTransform bounds what a transform maps a CSS px to, in device
	// pixels: past it a group is not drawn.
	maxTransform = 1 << 20
	// maxPaintPoints bounds the points the paths of a paint are made into,
	// for even-odd fills and strokes; past it they are not drawn.
	maxPaintPoints = 1 << 20
)

func newWidgetPainter(b *widgetBackend) *widgetPainter {
	return &widgetPainter{backend: b, jobs: newOffscreenJobs()}
}

// paint draws list into ops, at the origin, the widget's CSS px scaled by
// opt.Scale.
func (p *widgetPainter) paint(ops *op.Ops, shaper *text.Shaper, list litehtml.DisplayList, opt widgetPaint) {
	scale := opt.Scale
	if !(scale > 0 && scale <= 16) {
		scale = 1
	}
	size := f32.Pt(min(max(opt.Size.X, 0), litehtml.MaxCoord), min(max(opt.Size.Y, 0), litehtml.MaxCoord))
	p.ops, p.shaper, p.list = ops, shaper, list
	p.ends = matchPushes(list, p.ends)
	p.root = f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale))
	p.tf = p.root
	p.size, p.view = size, viewRect{Max: size.Mul(scale)}
	p.under, p.fx, p.sil, p.silAt, p.alpha, p.replaying = opt.Under, p.fx[:0], nil, 0, 1, false
	p.blend = newBlendFix(opt.Under)
	p.work = 4*len(list) + 1024
	p.layers, p.blurs, p.replays, p.pixels, p.points = maxPaintLayers, maxPaintBlurs, maxPaintReplays, maxPaintPixels, maxPaintPoints
	p.takeReady()

	t := op.Affine(p.root).Push(ops)
	cl := clip.Outline{Path: p.rrectSpec(rrect{w: size.X, h: size.Y})}.Op().Push(ops)
	p.slotN = 0
	p.paintRange(0, len(list))
	cl.Pop()
	t.Pop()
	p.endStale()
	p.cache.endPaint()
	p.ops, p.shaper, p.list = nil, nil, nil
}

// release lets go of what the painter keeps.
func (p *widgetPainter) release() { p.cache.clear() }

// matchPushes finds where each push of list is popped.
func matchPushes(list litehtml.DisplayList, ends []int32) []int32 {
	if cap(ends) < len(list) {
		ends = make([]int32, len(list))
	}
	ends = ends[:len(list)]
	var stack []int32
	for i := range list {
		ends[i] = int32(len(list))
		switch list[i].Kind {
		case litehtml.ClipPush, litehtml.GroupPush, litehtml.FilterPush:
			stack = append(stack, int32(i))
		case litehtml.ClipPop, litehtml.GroupPop, litehtml.FilterPop:
			if n := len(stack); n > 0 {
				ends[stack[n-1]] = int32(i)
				stack = stack[:n-1]
			}
		}
	}
	return ends
}

// paintRange draws the commands from lo to hi, a push's contents up to its
// pop or hi.
func (p *widgetPainter) paintRange(lo, hi int) {
	for i := lo; i < hi; i++ {
		if p.work <= 0 {
			return
		}
		p.work--
		switch p.list[i].Kind {
		case litehtml.ClipPush, litehtml.GroupPush, litehtml.FilterPush:
			end := min(int(p.ends[i]), hi)
			p.push(i, end)
			i = end
		case litehtml.ClipPop, litehtml.GroupPop, litehtml.FilterPop:
		default:
			p.draw(i)
		}
	}
}

func (p *widgetPainter) push(i, end int) {
	c := &p.list[i]
	switch c.Kind {
	case litehtml.ClipPush:
		var spec clip.PathSpec
		if c.Path != nil {
			var ok bool
			if spec, ok = p.fillSpec(&c.Path.Geometry, c.Path.EvenOdd); !ok {
				return
			}
		} else {
			if !(c.Rect.W > 0 && c.Rect.H > 0) {
				return
			}
			spec = p.rrectSpec(newRRect(c.Rect, c.Radii))
		}
		st := clip.Outline{Path: spec}.Op().Push(p.ops)
		p.paintRange(i+1, end)
		st.Pop()
	case litehtml.GroupPush:
		p.group(c, i, end)
	case litehtml.FilterPush:
		p.filter(c, i, end)
	}
}

func (p *widgetPainter) group(c *litehtml.Command, i, end int) {
	if c.Hidden || !(c.Opacity*p.alpha >= 0.5/255) {
		return
	}
	m := c.Matrix
	identity := m == [6]float32{1, 0, 0, 1, 0, 0}
	old := p.tf
	if !identity {
		aff := f32.NewAffine2D(m[0], m[2], m[4], m[1], m[3], m[5])
		p.tf = p.tf.Mul(aff)
		if !p.sane() {
			p.tf = old
			return
		}
		t := op.Affine(aff).Push(p.ops)
		defer t.Pop()
	}
	defer func() { p.tf = old }()
	if c.Opacity < 1 && p.oneShape(i+1, end) {
		// One shape alone looks the same with its colours' alpha as in a
		// layer, and its colours blend as a browser's (blendFix).
		a := p.alpha
		p.alpha *= c.Opacity
		p.paintRange(i+1, end)
		p.alpha = a
		return
	}
	p.opacity(c.Opacity, func() { p.paintRange(i+1, end) })
}

// oneShape reports whether the commands from lo to hi are one that draws a
// shape of one colour or gradient, which nothing of its own overlaps.
func (p *widgetPainter) oneShape(lo, hi int) bool {
	if hi-lo != 1 {
		return false
	}
	c := &p.list[lo]
	switch c.Kind {
	case litehtml.FillRect, litehtml.StrokeRect, litehtml.FillEllipse, litehtml.StrokeEllipse,
		litehtml.Linear, litehtml.Radial, litehtml.Conic, litehtml.Shadow:
		return true
	case litehtml.PathCmd:
		return c.Path != nil && !(c.Path.Fill && c.Path.Stroke)
	}
	return false
}

// opacity draws fn with an opacity, in a layer while the paint may have
// one.
func (p *widgetPainter) opacity(o float32, fn func()) {
	if o >= 1 {
		fn()
		return
	}
	if p.layers > 0 {
		p.layers--
		st := paint.PushOpacity(p.ops, o)
		fn()
		st.Pop()
		return
	}
	old := p.alpha
	p.alpha *= o
	fn()
	p.alpha = old
}

// sane reports whether the transform of the moment is one to draw with.
func (p *widgetPainter) sane() bool {
	sx, hx, ox, hy, sy, oy := p.tf.Elems()
	for _, v := range [...]float32{sx, hx, ox, hy, sy, oy} {
		if !(v >= -maxTransform*litehtml.MaxCoord && v <= maxTransform*litehtml.MaxCoord) {
			return false
		}
	}
	for _, v := range [...]float32{sx, hx, hy, sy} {
		if !(abs32(v) <= maxTransform) {
			return false
		}
	}
	d := p.unit()
	return d > 1e-6
}

// unit is the device pixels of a unit of what is drawn now.
func (p *widgetPainter) unit() float32 {
	sx, hx, _, hy, sy, _ := p.tf.Elems()
	return float32(math.Sqrt(math.Abs(float64(sx*sy - hx*hy))))
}

// tol is how far from a curve its lines may be, in units of what is drawn.
func (p *widgetPainter) tol() float32 { return 0.2 / max(p.unit(), 1e-6) }

// filter draws a filter's contents through it: its drop shadows under them,
// its blur off the frame, its colour functions in the colours drawn, its
// opacity as a group's.
func (p *widgetPainter) filter(c *litehtml.Command, i, end int) {
	var (
		blur    float32
		shadows []litehtml.Filter
		fx      []colorMatrix
		opacity = float32(1)
	)
	for _, f := range c.Filters {
		switch f.Kind {
		case litehtml.Blur:
			if a := f.Amount; a > 0 && a < 1e5 {
				blur = float32(math.Hypot(float64(blur), float64(a)))
			}
		case litehtml.DropShadow:
			shadows = append(shadows, f)
		case litehtml.Opacity:
			opacity *= min(max(f.Amount, 0), 1)
		default:
			if m, ok := colorMatrixOf(f); ok {
				fx = append(fx, m)
			}
		}
	}
	// Drop shadows: the contents again, in the shadow's colour, blurred,
	// moved.
	for _, f := range shadows {
		if p.replaying || p.replays <= 0 {
			break
		}
		p.replays--
		// The shadow's colour goes through the filters outside this one, as
		// what it is drawn of does.
		col := color.NRGBA{R: f.Color.R, G: f.Color.G, B: f.Color.B, A: f.Color.A}
		if col.A == 0 {
			continue
		}
		sigma := min(max(f.Amount, 0), 1e5) / 2
		old := p.tf
		move := f32.AffineId().Offset(f32.Pt(f.X, f.Y))
		p.tf = p.tf.Mul(move)
		t := op.Affine(move).Push(p.ops)
		silhouette := func() {
			saved := p.save()
			p.sil, p.silAt, p.replaying = &col, len(p.fx), true
			p.paintRange(i+1, end)
			p.restore(saved)
		}
		if sigma > 0 {
			var k rasterKey
			k.str("drop")
			k.f(sigma)
			k.int(int(col.R) | int(col.G)<<8 | int(col.B)<<16 | int(col.A)<<24)
			p.contentsKey(&k, i+1, end)
			// Not drawn until its picture comes.
			p.offscreen(&k, grow(c.Rect, 3*sigma+1), sigma, func(to f32.Affine2D) {
				p.tf = to.Mul(p.tf)
				t := op.Affine(p.tf).Push(p.ops)
				silhouette()
				t.Pop()
			})
		} else {
			silhouette()
		}
		t.Pop()
		p.tf = old
	}
	n := len(p.fx)
	p.fx = append(p.fx, fx...)
	p.opacity(opacity, func() {
		if blur > 0 {
			var k rasterKey
			k.str("blur")
			k.f(blur)
			p.contentsKey(&k, i+1, end)
			if p.offscreen(&k, grow(c.Rect, 3*blur+1), blur, func(to f32.Affine2D) {
				p.tf = to.Mul(p.tf)
				t := op.Affine(p.tf).Push(p.ops)
				p.paintRange(i+1, end)
				t.Pop()
			}) {
				return
			}
		}
		p.paintRange(i+1, end)
	})
	p.fx = p.fx[:n]
}

// paintState is what a part drawn again sets apart.
type paintState struct {
	fx        []colorMatrix
	sil       *color.NRGBA
	silAt     int
	alpha     float32
	replaying bool
	tf        f32.Affine2D
}

func (p *widgetPainter) save() paintState {
	return paintState{fx: p.fx, sil: p.sil, silAt: p.silAt, alpha: p.alpha, replaying: p.replaying, tf: p.tf}
}

func (p *widgetPainter) restore(s paintState) {
	p.fx, p.sil, p.silAt, p.alpha, p.replaying, p.tf = s.fx, s.sil, s.silAt, s.alpha, s.replaying, s.tf
}

func grow(r litehtml.Rect, d float32) litehtml.Rect {
	return litehtml.Rect{X: r.X - d, Y: r.Y - d, W: max(r.W+2*d, 0), H: max(r.H+2*d, 0)}
}

// color is c as drawn now: through the filters' colour functions, as a
// drop shadow's silhouette, with the opacity of the groups that have no
// layer.
func (p *widgetPainter) color(c litehtml.Color) color.NRGBA {
	n := color.NRGBA{R: c.R, G: c.G, B: c.B, A: c.A}
	for i := len(p.fx) - 1; i >= p.silAt; i-- {
		n = p.fx[i].apply(n)
	}
	if p.sil != nil {
		n = color.NRGBA{R: p.sil.R, G: p.sil.G, B: p.sil.B, A: uint8((int(p.sil.A)*int(n.A) + 127) / 255)}
		for i := p.silAt - 1; i >= 0; i-- {
			n = p.fx[i].apply(n)
		}
	}
	if p.alpha < 1 {
		n.A = uint8(float32(n.A)*p.alpha + 0.5)
	}
	return n
}

func (p *widgetPainter) rrectSpec(r rrect) clip.PathSpec {
	var path clip.Path
	path.Begin(p.ops)
	addRRect(&path, r, false)
	return path.End()
}

func (p *widgetPainter) fill(spec clip.PathSpec, c color.NRGBA) {
	paint.FillShape(p.ops, p.blend.color(c), clip.Outline{Path: spec}.Op())
}

func (p *widgetPainter) pushRect(r litehtml.Rect) clip.Stack {
	return clip.Outline{Path: p.rrectSpec(newRRect(r, nil))}.Op().Push(p.ops)
}

func (p *widgetPainter) draw(i int) {
	c := &p.list[i]
	switch c.Kind {
	case litehtml.FillRect:
		col := p.color(c.Color)
		if col.A == 0 || !(c.Rect.W > 0 && c.Rect.H > 0) {
			return
		}
		if c.HasClip {
			defer p.pushRect(c.Clip).Pop()
		}
		p.fill(p.rrectSpec(newRRect(c.Rect, c.Radii)), col)
	case litehtml.StrokeRect:
		col := p.color(c.Color)
		hw := c.Width / 2
		if col.A == 0 || !(hw > 0) {
			return
		}
		r := newRRect(c.Rect, c.Radii)
		outer, inner := r.grown(hw), r.grown(-hw)
		var path clip.Path
		path.Begin(p.ops)
		addRRect(&path, outer, false)
		if inner.w > 0 && inner.h > 0 {
			addRRect(&path, inner, true)
		}
		p.fill(path.End(), col)
	case litehtml.FillEllipse, litehtml.StrokeEllipse:
		col := p.color(c.Color)
		r := c.Rect
		if col.A == 0 || !(r.W > 0 && r.H > 0) {
			return
		}
		cx, cy, rx, ry := r.X+r.W/2, r.Y+r.H/2, r.W/2, r.H/2
		var path clip.Path
		path.Begin(p.ops)
		addEllipse(&path, cx, cy, rx, ry, false)
		if c.Kind == litehtml.StrokeEllipse {
			if !(c.Width > 0) {
				return
			}
			if rx > c.Width && ry > c.Width {
				addEllipse(&path, cx, cy, rx-c.Width, ry-c.Width, true)
			}
		}
		p.fill(path.End(), col)
	case litehtml.Text:
		p.text(c)
	case litehtml.Image:
		p.image(c)
	case litehtml.Linear, litehtml.Radial, litehtml.Conic:
		p.gradient(c)
	case litehtml.PathCmd:
		p.svgPath(c)
	case litehtml.Shadow:
		p.shadow(c)
	case litehtml.Backdrop:
		p.backdrop(c, i)
	}
}

// text draws a run of text on its baseline, shaped as the backend measured
// it, at the size it takes on the device.
func (p *widgetPainter) text(c *litehtml.Command) {
	f := p.backend.font(c.Font)
	if f == nil || c.Text == "" || p.shaper == nil {
		return
	}
	col := p.color(c.Color)
	if col.A == 0 {
		return
	}
	// Shaped at px, which is f.size·unit scaled by 1/scale: px/f.size of
	// its pixels to a unit of what is drawn.
	px, scale := shapeSize(f.size * p.unit())
	k := px / f.size
	if !(k > 0) || !(scale > 0) {
		return
	}
	p.shaper.LayoutString(widgetTextParams(f.font, px), widgetLine(c.Text))
	p.glyphs = p.glyphs[:0]
	for g, ok := p.shaper.NextGlyph(); ok; g, ok = p.shaper.NextGlyph() {
		p.glyphs = append(p.glyphs, g)
	}
	if len(p.glyphs) == 0 {
		return
	}
	at := f32.AffineId().Offset(f32.Pt(fixedPx(p.glyphs[0].X), 0)).Scale(f32.Point{}, f32.Pt(1/k, 1/k)).Offset(f32.Pt(c.X, c.Y))
	t := op.Affine(at).Push(p.ops)
	p.fill(p.shaper.Shape(p.glyphs), col)
	// Colour glyphs and the client's emoji are pictures: a silhouette has
	// none.
	if p.sil == nil {
		if call := p.shaper.Bitmaps(p.glyphs); call != (op.CallOp{}) {
			p.opacity(p.alpha, func() { call.Add(p.ops) })
		}
	}
	t.Pop()
}

// image draws a picture into its rectangle, clipped as its background.
func (p *widgetPainter) image(c *litehtml.Command) {
	if !(c.Rect.W > 0 && c.Rect.H > 0) {
		return
	}
	var src *image.RGBA
	var img paint.ImageOp
	var serial int
	kind := "image"
	if c.Canvas != 0 {
		r, sn := p.canvasPicture(c.Canvas)
		if r == nil {
			return
		}
		src, img, serial, kind = r.img, r.op, int(sn), "canvas picture"
	} else {
		wi := p.backend.image(c.Image)
		if wi == nil {
			return
		}
		src, img, serial = wi.img, wi.op, int(wi.serial)
	}
	if c.HasClip {
		defer p.pushRect(c.Clip).Pop()
	}
	if c.Radii != nil {
		base := c.Rect
		if c.HasClip {
			base = c.Clip
		}
		defer clip.Outline{Path: p.rrectSpec(newRRect(base, c.Radii))}.Op().Push(p.ops).Pop()
	}
	size := src.Rect.Size()
	if len(p.fx) > 0 || p.sil != nil {
		var k rasterKey
		k.str(kind)
		k.int(c.Canvas)
		k.int(serial)
		p.colorsKey(&k)
		r := p.cache.get(k.b)
		if r == nil {
			if p.pixels < size.X*size.Y {
				return
			}
			p.pixels -= size.X * size.Y
			r = p.cache.put(k.b, p.filteredImage(src))
		}
		img = r.op
	}
	m := f32.AffineId().Scale(f32.Point{}, f32.Pt(c.Rect.W/float32(size.X), c.Rect.H/float32(size.Y))).Offset(f32.Pt(c.Rect.X, c.Rect.Y))
	t := op.Affine(m).Push(p.ops)
	cl := clip.Rect{Max: size}.Push(p.ops)
	p.opacity(p.alpha, func() {
		img.Add(p.ops)
		paint.PaintOp{}.Add(p.ops)
	})
	cl.Pop()
	t.Pop()
}

// colorsKey adds the colours of the moment to a raster's key.
func (p *widgetPainter) colorsKey(k *rasterKey) {
	k.int(len(p.fx))
	k.int(p.silAt)
	for i := range p.fx {
		p.fx[i].key(k)
	}
	if p.sil != nil {
		k.int(int(p.sil.R) | int(p.sil.G)<<8 | int(p.sil.B)<<16 | int(p.sil.A)<<24)
	}
}

// filteredImage is a picture through the colours of the moment.
func (p *widgetPainter) filteredImage(src *image.RGBA) *image.RGBA {
	at := min(p.silAt, len(p.fx))
	return filteredImage(src, p.fx[at:], p.sil, p.fx[:at])
}

// gradient draws a CSS gradient over its box, within its clip.
func (p *widgetPainter) gradient(c *litehtml.Command) {
	if len(c.Stops) == 0 || !(c.Rect.W > 0 && c.Rect.H > 0) {
		return
	}
	area := c.Rect
	if c.HasClip {
		var ok bool
		if area, ok = intersect(area, c.Clip); !ok {
			return
		}
		defer p.pushRect(c.Clip).Pop()
	}
	defer clip.Outline{Path: p.rrectSpec(newRRect(c.Rect, c.Radii))}.Op().Push(p.ops).Pop()
	ramp := newRamp(c.Stops, p.color)
	switch c.Kind {
	case litehtml.Linear:
		p.linear(f32.Pt(c.A.X, c.A.Y), f32.Pt(c.B.X, c.B.Y), &ramp, area)
	case litehtml.Radial:
		centre := f32.Pt(c.A.X, c.A.Y)
		rx, ry := max(c.B.X, 0.01), max(c.B.Y, 0.01)
		var k rasterKey
		k.str("radial")
		k.f(centre.X)
		k.f(centre.Y)
		k.f(rx)
		k.f(ry)
		ramp.key(&k)
		p.raster(area, &k, 0, func(g *rasterGrid) *image.RGBA {
			return g.fill(func(pt f32.Point) premul { return ramp.at(radialT(pt, centre, rx, ry)) }, &p.blend)
		})
	case litehtml.Conic:
		centre, angle := f32.Pt(c.A.X, c.A.Y), c.B.X
		var k rasterKey
		k.str("conic")
		k.f(centre.X)
		k.f(centre.Y)
		k.f(angle)
		ramp.key(&k)
		p.raster(area, &k, 0, func(g *rasterGrid) *image.RGBA {
			return g.fill(func(pt f32.Point) premul { return ramp.at(conicT(pt, centre, angle)) }, &p.blend)
		})
	}
}

func intersect(a, b litehtml.Rect) (litehtml.Rect, bool) {
	x0, y0 := max(a.X, b.X), max(a.Y, b.Y)
	x1, y1 := min(a.X+a.W, b.X+b.W), min(a.Y+a.H, b.Y+b.H)
	if !(x1 > x0 && y1 > y0) {
		return litehtml.Rect{}, false
	}
	return litehtml.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
}

// linear draws a linear gradient from a to b over area as a strip of its
// colours along the gradient's line, a texel to a device pixel, stretched
// across it.
func (p *widgetPainter) linear(a, b f32.Point, ramp *gradientRamp, area litehtml.Rect) {
	d := b.Sub(a)
	l := length(d)
	if !(l > 1e-4) {
		// No line: the last colour, as a gradient of no length has.
		c := ramp.at(float32(math.Inf(1)))
		p.fill(p.rrectSpec(newRRect(area, nil)), nrgbaOf(c))
		return
	}
	u := d.Mul(1 / l)
	n := perp(u)
	tmin, tmax := float32(math.Inf(1)), float32(math.Inf(-1))
	emin, emax := tmin, tmax
	for _, q := range [4]f32.Point{{X: area.X, Y: area.Y}, {X: area.X + area.W, Y: area.Y}, {X: area.X, Y: area.Y + area.H}, {X: area.X + area.W, Y: area.Y + area.H}} {
		v := q.Sub(a)
		t := (v.X*u.X + v.Y*u.Y) / l
		e := v.X*n.X + v.Y*n.Y
		tmin, tmax, emin, emax = min(tmin, t), max(tmax, t), min(emin, e), max(emax, e)
	}
	texels := int(math.Ceil(float64((tmax - tmin) * l * p.unit())))
	texels = min(max(texels, 1), maxGradientTexels)
	var k rasterKey
	k.str("linear")
	k.f(tmin)
	k.f(tmax)
	k.int(texels)
	ramp.key(&k)
	p.blendKey(&k)
	r := p.cache.get(k.b)
	if r == nil {
		if p.pixels < texels {
			return
		}
		p.pixels -= texels
		img := image.NewRGBA(image.Rect(0, 0, texels, 1))
		for x := range texels {
			p.blend.putPremul(img.Pix[x*4:x*4+4:x*4+4], ramp.at(tmin+(float32(x)+0.5)/float32(texels)*(tmax-tmin)))
		}
		r = p.cache.put(k.b, img)
	}
	step := (tmax - tmin) * l / float32(texels)
	across := max(emax-emin, 1e-3)
	o := a.Add(u.Mul(tmin * l)).Add(n.Mul(emin))
	t := op.Affine(f32.NewAffine2D(u.X*step, n.X*across, o.X, u.Y*step, n.Y*across, o.Y)).Push(p.ops)
	cl := clip.Rect{Max: image.Pt(texels, 1)}.Push(p.ops)
	r.op.Add(p.ops)
	paint.PaintOp{}.Add(p.ops)
	cl.Pop()
	t.Pop()
}

func nrgbaOf(c premul) color.NRGBA {
	if !(c[3] > 0) {
		return color.NRGBA{}
	}
	return color.NRGBA{R: unit8(c[0] / c[3]), G: unit8(c[1] / c[3]), B: unit8(c[2] / c[3]), A: unit8(c[3])}
}

// raster draws the device pixels of area, made by fill on the CPU or kept
// from a paint before, blurred by up to sigma device pixels (which makes
// them coarser past maxRasterSigma).
func (p *widgetPainter) raster(area litehtml.Rect, k *rasterKey, sigma float32, fill func(*rasterGrid) *image.RGBA) {
	g, ok := p.grid(area, sigma)
	if !ok {
		return
	}
	g.key(k)
	p.blendKey(k)
	r := p.cache.get(k.b)
	if r == nil {
		if p.pixels < g.w*g.h {
			return
		}
		p.pixels -= g.w * g.h
		r = p.cache.put(k.b, fill(&g))
	}
	p.drawGrid(&g, r)
}

// blendKey adds the colour a raster's texels are blended for to its key.
func (p *widgetPainter) blendKey(k *rasterKey) {
	k.int(int(p.under.R) | int(p.under.G)<<8 | int(p.under.B)<<16 | int(p.under.A)<<24)
}

func clipRect(ops *op.Ops, w, h int) clip.Stack { return clip.Rect{Max: image.Pt(w, h)}.Push(ops) }

func paintOp(ops *op.Ops) { paint.PaintOp{}.Add(ops) }

// grid is the raster of the device pixels area covers within the widget
// (and as far past it as a blur of sigma reaches), on whole pixels.
func (p *widgetPainter) grid(area litehtml.Rect, sigma float32) (rasterGrid, bool) {
	if !(area.W > 0 && area.H > 0) {
		return rasterGrid{}, false
	}
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	for _, q := range [4]f32.Point{{X: area.X, Y: area.Y}, {X: area.X + area.W, Y: area.Y}, {X: area.X, Y: area.Y + area.H}, {X: area.X + area.W, Y: area.Y + area.H}} {
		d := p.tf.Transform(q)
		minX, minY, maxX, maxY = min(minX, d.X), min(minY, d.Y), max(maxX, d.X), max(maxY, d.Y)
	}
	pad := 3 * sigma
	minX, minY = max(minX, p.view.Min.X-pad), max(minY, p.view.Min.Y-pad)
	maxX, maxY = min(maxX, p.view.Max.X+pad), min(maxY, p.view.Max.Y+pad)
	x0, y0 := float32(math.Floor(float64(minX))), float32(math.Floor(float64(minY)))
	x1, y1 := float32(math.Ceil(float64(maxX))), float32(math.Ceil(float64(maxY)))
	w0, h0 := x1-x0, y1-y0
	if !(w0 >= 1 && h0 >= 1) {
		return rasterGrid{}, false
	}
	step := float32(1)
	if sigma > maxRasterSigma {
		step = sigma / maxRasterSigma
	}
	if w0*h0/(step*step) > maxRasterPixels {
		step = float32(math.Sqrt(float64(w0 * h0 / maxRasterPixels)))
	}
	step = max(step, w0/maxRasterSide, h0/maxRasterSide)
	g := rasterGrid{
		w:       int(math.Ceil(float64(w0 / step))),
		h:       int(math.Ceil(float64(h0 / step))),
		origin:  f32.Pt(x0, y0),
		step:    step,
		toLocal: p.tf.Invert(),
	}
	return g, g.w > 0 && g.h > 0
}

// shadow draws a box shadow, its blur a Gaussian of half the blur radius,
// as CSS has it.
func (p *widgetPainter) shadow(c *litehtml.Command) {
	col := p.color(c.Color)
	box := newRRect(c.Rect, c.Radii)
	if col.A == 0 || !(box.w > 0 && box.h > 0) {
		return
	}
	dx, dy := c.A.X, c.A.Y
	sigma := min(max(c.B.X, 0), 1e5) / 2
	spread := c.B.Y
	s := p.unit()
	sigmaDev := sigma * s
	reach := 3*sigma + 1/s
	var shape rrect
	if c.Inset {
		shape = box.grown(-spread)
	} else {
		shape = box.grown(spread)
	}
	shape.x += dx
	shape.y += dy
	var k rasterKey
	k.str("shadow")
	k.int(boolInt(c.Inset))
	for _, r := range [2]rrect{box, shape} {
		k.f(r.x)
		k.f(r.y)
		k.f(r.w)
		k.f(r.h)
		for _, v := range r.r {
			k.f(v)
		}
	}
	k.f(sigma)
	k.int(int(col.R) | int(col.G)<<8 | int(col.B)<<16 | int(col.A)<<24)
	if !c.Inset {
		if !(shape.w > 0 && shape.h > 0) {
			return
		}
		area := grow(litehtml.Rect{X: shape.x, Y: shape.y, W: shape.w, H: shape.h}, reach)
		p.raster(area, &k, sigmaDev, func(g *rasterGrid) *image.RGBA {
			px := g.step / s
			m := make([]float32, g.w*g.h)
			for y := range g.h {
				for x := range g.w {
					pt := g.local(x, y)
					m[y*g.w+x] = shape.coverage(pt.X, pt.Y, px)
				}
			}
			blurMask(m, g.w, g.h, sigmaDev/g.step)
			// Nothing of an outer shadow is under its box.
			for y := range g.h {
				for x := range g.w {
					pt := g.local(x, y)
					m[y*g.w+x] *= 1 - box.coverage(pt.X, pt.Y, px)
				}
			}
			return maskImage(m, g.w, g.h, col, &p.blend)
		})
		return
	}
	area := grow(litehtml.Rect{X: box.x, Y: box.y, W: box.w, H: box.h}, reach)
	p.raster(area, &k, sigmaDev, func(g *rasterGrid) *image.RGBA {
		px := g.step / s
		m := make([]float32, g.w*g.h)
		for y := range g.h {
			for x := range g.w {
				pt := g.local(x, y)
				v := float32(1)
				if shape.w > 0 && shape.h > 0 {
					v -= shape.coverage(pt.X, pt.Y, px)
				}
				m[y*g.w+x] = v
			}
		}
		blurMask(m, g.w, g.h, sigmaDev/g.step)
		// An inset shadow is inside its box only.
		for y := range g.h {
			for x := range g.w {
				pt := g.local(x, y)
				m[y*g.w+x] *= box.coverage(pt.X, pt.Y, px)
			}
		}
		return maskImage(m, g.w, g.h, col, &p.blend)
	})
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// backdrop draws a backdrop filter: what the widget drew so far under its
// box, on the colour under the widget, drawn again through the filter
// inside the box.
func (p *widgetPainter) backdrop(c *litehtml.Command, i int) {
	if p.replaying || p.replays <= 0 || !(c.Rect.W > 0 && c.Rect.H > 0) {
		return
	}
	var (
		blur float32
		fx   []colorMatrix
	)
	for _, f := range c.Filters {
		switch f.Kind {
		case litehtml.Blur:
			if a := f.Amount; a > 0 && a < 1e5 {
				blur = float32(math.Hypot(float64(blur), float64(a)))
			}
		default:
			if m, ok := colorMatrixOf(f); ok {
				fx = append(fx, m)
			}
		}
	}
	if blur == 0 && len(fx) == 0 {
		return
	}
	p.replays--
	cl := clip.Outline{Path: p.rrectSpec(newRRect(c.Rect, c.Radii))}.Op().Push(p.ops)
	defer cl.Pop()
	under := litehtml.Color{R: p.under.R, G: p.under.G, B: p.under.B, A: p.under.A}
	// What lies under the box: the colour under the widget, past its edges
	// as far as a blur reads, and what the widget drew so far, in its own
	// coordinates.
	again := func() {
		p.fx, p.sil, p.silAt, p.alpha = fx, nil, 0, 1
		pad := 3*blur + 2
		p.fill(p.rrectSpec(rrect{x: -pad, y: -pad, w: p.size.X + 2*pad, h: p.size.Y + 2*pad}), p.color(under))
		p.paintRange(0, i)
	}
	if blur == 0 {
		saved := p.save()
		defer p.restore(saved)
		t := op.Affine(p.tf.Invert().Mul(p.root)).Push(p.ops)
		defer t.Pop()
		p.tf, p.replaying = p.root, true
		again()
		return
	}
	var k rasterKey
	k.str("backdrop")
	k.f(blur)
	k.int(int(p.under.R) | int(p.under.G)<<8 | int(p.under.B)<<16 | int(p.under.A)<<24)
	for i := range fx {
		fx[i].key(&k)
	}
	p.contentsKey(&k, 0, i)
	// Not drawn until its picture comes.
	p.offscreen(&k, grow(c.Rect, 3*blur+1), blur, func(to f32.Affine2D) {
		p.tf = to.Mul(p.root)
		t := op.Affine(p.tf).Push(p.ops)
		again()
		t.Pop()
	})
}

// svgPath draws an SVG path: its fill, then its stroke.
func (p *widgetPainter) svgPath(c *litehtml.Command) {
	pt := c.Path
	if pt == nil {
		return
	}
	if pt.Fill && pt.EvenOdd && p.evenOddRaster(c) {
		// Drawn on the CPU.
	} else if pt.Fill {
		if spec, ok := p.fillSpec(&pt.Geometry, pt.EvenOdd); ok {
			if pt.FillGradient != nil {
				p.pathGradient(spec, pt.FillGradient, bounds(&pt.Geometry, 0))
			} else if col := p.color(pt.FillColor); col.A > 0 {
				p.fill(spec, col)
			}
		}
	}
	if !pt.Stroke || !(pt.StrokeWidth > 0) {
		return
	}
	col := p.color(pt.StrokeColor)
	if pt.StrokeGradient == nil && col.A == 0 {
		return
	}
	spec, ok := p.strokeSpec(pt)
	if !ok {
		return
	}
	if pt.StrokeGradient != nil {
		p.pathGradient(spec, pt.StrokeGradient, bounds(&pt.Geometry, pt.StrokeWidth/2*max(pt.MiterLimit, 1)))
		return
	}
	p.fill(spec, col)
}

// evenOddRaster draws the even-odd fill of a path whose subpaths cross
// themselves, which Gio's non-zero rule cannot draw, on the CPU; it reports
// whether it did (or there was nothing of it to draw).
func (p *widgetPainter) evenOddRaster(c *litehtml.Command) bool {
	pt := c.Path
	polys := p.flatten(&pt.Geometry)
	if !selfCrossing(polys) {
		return false
	}
	var k rasterKey
	k.str("evenodd")
	k.int(len(pt.Ops))
	for _, v := range pt.Points {
		k.f(v)
	}
	col := p.color(pt.FillColor)
	k.int(int(col.R) | int(col.G)<<8 | int(col.B)<<16 | int(col.A)<<24)
	var ramp gradientRamp
	if g := pt.FillGradient; g != nil {
		ramp = newRamp(g.Stops, p.color)
		ramp.key(&k)
		for _, v := range [...]float32{g.X1, g.Y1, g.X2, g.Y2, g.R, g.FX, g.FY} {
			k.f(v)
		}
		k.int(g.Kind)
	}
	tf := p.tf
	p.raster(bounds(&pt.Geometry, 0), &k, 0, func(g *rasterGrid) *image.RGBA {
		// The polygons in the raster's pixels.
		toGrid := f32.AffineId().Offset(g.origin.Mul(-1)).Scale(f32.Point{}, f32.Pt(1/g.step, 1/g.step)).Mul(tf)
		for _, poly := range polys {
			for i, q := range poly.pts {
				poly.pts[i] = toGrid.Transform(q)
			}
		}
		m := evenOddMask(polys, g.w, g.h)
		gr := pt.FillGradient
		if gr == nil {
			return maskImage(m, g.w, g.h, col, &p.blend)
		}
		img := image.NewRGBA(image.Rect(0, 0, g.w, g.h))
		for y := range g.h {
			for x := range g.w {
				v := min(m[y*g.w+x], 1)
				if !(v > 0) {
					continue
				}
				q := g.local(x, y)
				var t float32
				if gr.Kind == 1 {
					d := f32.Pt(gr.X2-gr.X1, gr.Y2-gr.Y1)
					if l2 := d.X*d.X + d.Y*d.Y; l2 > 0 {
						t = ((q.X-gr.X1)*d.X + (q.Y-gr.Y1)*d.Y) / l2
					}
				} else if gr.R > 0 {
					t = focalT(q, f32.Pt(gr.X1, gr.Y1), f32.Pt(gr.FX, gr.FY), gr.R)
				}
				c := ramp.at(t)
				p.blend.putPremul(img.Pix[(y*g.w+x)*4:(y*g.w+x)*4+4:(y*g.w+x)*4+4], premul{c[0] * v, c[1] * v, c[2] * v, c[3] * v})
			}
		}
		return img
	})
	return true
}

// flatten makes a path into lines at the paint's tolerance, within what
// the paint may still make.
func (p *widgetPainter) flatten(g *litehtml.Geometry) []polyline {
	if p.points <= 0 {
		return nil
	}
	polys := flatten(g, p.tol())
	for _, l := range polys {
		p.points -= len(l.pts)
	}
	return polys
}

// fillSpec is a path's fill by the non-zero rule, or by the even-odd one.
func (p *widgetPainter) fillSpec(g *litehtml.Geometry, evenOddRule bool) (clip.PathSpec, bool) {
	var path clip.Path
	path.Begin(p.ops)
	if !evenOddRule {
		addGeometry(&path, g)
		return path.End(), len(g.Ops) > 0
	}
	polys := p.flatten(g)
	evenOdd(polys)
	addPolys(&path, polys)
	return path.End(), len(polys) > 0
}

// strokeSpec is the outline of a path's stroke.
func (p *widgetPainter) strokeSpec(pt *litehtml.Path) (clip.PathSpec, bool) {
	tol := p.tol()
	lines := dashed(p.flatten(&pt.Geometry), pt.Dashes, pt.DashOffset)
	s := stroker{hw: pt.StrokeWidth / 2, cap: pt.LineCap, join: pt.LineJoin, miter: max(pt.MiterLimit, 1), tol: tol}
	for _, l := range lines {
		s.line(l)
	}
	if len(s.out) == 0 {
		return clip.PathSpec{}, false
	}
	var path clip.Path
	path.Begin(p.ops)
	addPolys(&path, s.out)
	return path.End(), true
}

// bounds is the box of a path's points, grown by d.
func bounds(g *litehtml.Geometry, d float32) litehtml.Rect {
	if len(g.Points) < 2 {
		return litehtml.Rect{}
	}
	x0, y0, x1, y1 := g.Points[0], g.Points[1], g.Points[0], g.Points[1]
	for i := 2; i+1 < len(g.Points); i += 2 {
		x, y := g.Points[i], g.Points[i+1]
		x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
	}
	return grow(litehtml.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, d)
}

// pathGradient fills a path with an SVG gradient.
func (p *widgetPainter) pathGradient(spec clip.PathSpec, gr *litehtml.Gradient, area litehtml.Rect) {
	if len(gr.Stops) == 0 {
		return
	}
	defer clip.Outline{Path: spec}.Op().Push(p.ops).Pop()
	ramp := newRamp(gr.Stops, p.color)
	if gr.Kind == 1 {
		p.linear(f32.Pt(gr.X1, gr.Y1), f32.Pt(gr.X2, gr.Y2), &ramp, area)
		return
	}
	centre, focus, r := f32.Pt(gr.X1, gr.Y1), f32.Pt(gr.FX, gr.FY), gr.R
	if !(r > 0) {
		p.fill(p.rrectSpec(newRRect(area, nil)), nrgbaOf(ramp.at(float32(math.Inf(1)))))
		return
	}
	var k rasterKey
	k.str("focal")
	for _, v := range [...]float32{centre.X, centre.Y, focus.X, focus.Y, r} {
		k.f(v)
	}
	ramp.key(&k)
	p.raster(area, &k, 0, func(g *rasterGrid) *image.RGBA {
		return g.fill(func(pt f32.Point) premul { return ramp.at(focalT(pt, centre, focus, r)) }, &p.blend)
	})
}
