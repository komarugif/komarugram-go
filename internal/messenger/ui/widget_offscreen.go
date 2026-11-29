// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"encoding/binary"
	"hash/maphash"
	"image"
	"math"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/pkg/litehtml"

	"gioui.org/f32"
	"gioui.org/op"
)

// What a widget blurs, a filter's blur, a drop shadow's and a backdrop
// filter's, is of anything it draws, text included: the part of the
// display list is recorded on its own, drawn by the GPU off the frame
// (renderSnapshot, as the client draws its other pictures off the frame),
// blurred on the CPU and kept with the painter's rasters. Gio's blur layer
// (paint.PushBlur) is not used: it halves its picture by whole steps of a
// power of two, which shows as blocks at the small radii of CSS, and it
// does not keep its place under a scale.
//
// Until its picture comes, a filter's contents are drawn without the blur,
// and a backdrop or a shadow that blurs is not drawn; the painter's
// invalidate is called when a picture is ready, for the widget to be drawn
// again.

// offscreenJobs are the pictures being drawn off the frame, and those done.
type offscreenJobs struct {
	mu      sync.Mutex
	running map[string]bool
	ready   map[string]*image.RGBA
	// failed are the pictures that could not be drawn (no GPU), not asked
	// for again.
	failed map[string]bool
	// done and took are how many were drawn, and the time they took.
	done int
	took time.Duration
}

// widgetSnapshot draws ops off the frame; tests without a GPU stand in for
// it.
var widgetSnapshot = renderSnapshot

// maxFailedJobs bounds the failures kept.
const maxFailedJobs = 256

func newOffscreenJobs() *offscreenJobs {
	return &offscreenJobs{running: map[string]bool{}, ready: map[string]*image.RGBA{}, failed: map[string]bool{}}
}

func (j *offscreenJobs) finish(key string, img *image.RGBA, took time.Duration) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.running, key)
	j.done++
	j.took += took
	if img == nil {
		if len(j.failed) >= maxFailedJobs {
			clear(j.failed)
		}
		j.failed[key] = true
		return
	}
	j.ready[key] = img
}

// pending reports whether pictures of the last paints are being drawn.
func (p *widgetPainter) pending() bool {
	p.jobs.mu.Lock()
	defer p.jobs.mu.Unlock()
	return len(p.jobs.running) > 0
}

// takeReady moves the pictures drawn since the last paint into the cache.
func (p *widgetPainter) takeReady() {
	p.jobs.mu.Lock()
	defer p.jobs.mu.Unlock()
	for k, img := range p.jobs.ready {
		p.cache.put([]byte(k), img)
		delete(p.jobs.ready, k)
	}
}

// offscreen draws the device pixels of area, as record draws them, blurred
// by a Gaussian of sigma units of what is drawn now: a picture kept, or one
// asked for off the frame. It reports whether it drew it, or there was
// nothing of it within the widget to draw; record is called with the map
// from device pixels to the picture's, and sets p.tf and draws with it.
func (p *widgetPainter) offscreen(k *rasterKey, area litehtml.Rect, sigma float32, record func(to f32.Affine2D)) bool {
	if !(area.W > 0 && area.H > 0) {
		// Nowhere to draw it: what it is of is drawn as it is.
		return false
	}
	sigmaDev := sigma * p.unit()
	g, ok := p.grid(area, sigmaDev)
	if !ok {
		return true
	}
	g.key(k)
	p.colorsKey(k)
	p.blendKey(k)
	if r := p.cache.get(k.b); r != nil {
		p.drawGrid(&g, r)
		return true
	}
	key := string(k.b)
	p.jobs.mu.Lock()
	known := p.jobs.running[key] || p.jobs.failed[key]
	p.jobs.mu.Unlock()
	if known || p.replaying || p.blurs <= 0 || p.pixels < g.w*g.h {
		return false
	}
	p.blurs--
	p.pixels -= g.w * g.h
	ops := new(op.Ops)
	saved := p.save()
	savedOps, savedView := p.ops, p.view
	p.ops, p.view, p.replaying = ops, viewRect{Max: f32.Pt(float32(g.w), float32(g.h))}, true
	record(f32.AffineId().Offset(g.origin.Mul(-1)).Scale(f32.Point{}, f32.Pt(1/g.step, 1/g.step)))
	p.ops, p.view = savedOps, savedView
	p.restore(saved)

	jobs, invalidate, blend := p.jobs, p.invalidate, p.blend
	size, sigmaPx := image.Pt(g.w, g.h), sigmaDev/g.step
	jobs.mu.Lock()
	jobs.running[key] = true
	jobs.mu.Unlock()
	go func() {
		started := time.Now()
		defer crash.Recover("widget: offscreen", func(*crash.Panic) {
			jobs.finish(key, nil, time.Since(started))
			if invalidate != nil {
				invalidate()
			}
		})
		img, err := widgetSnapshot(ops, size)
		if err == nil {
			blurPicture(img, sigmaPx, &blend)
		} else {
			img = nil
		}
		jobs.finish(key, img, time.Since(started))
		if invalidate != nil {
			invalidate()
		}
	}()
	return false
}

// drawGrid draws a raster at its device pixels. Its colours have the
// opacity of the moment in them already (p.color).
func (p *widgetPainter) drawGrid(g *rasterGrid, r *raster) {
	m := g.toLocal.Mul(f32.AffineId().Scale(f32.Point{}, f32.Pt(g.step, g.step)).Offset(g.origin))
	t := op.Affine(m).Push(p.ops)
	cl := clipRect(p.ops, g.w, g.h)
	r.op.Add(p.ops)
	paintOp(p.ops)
	cl.Pop()
	t.Pop()
}

// blurPicture blurs a picture the GPU drew by a Gaussian of sigma pixels,
// as a browser does: its premultiplied sRGB, the outside transparent.
func blurPicture(img *image.RGBA, sigma float32, blend *blendFix) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	var planes [4][]float32
	for c := range planes {
		planes[c] = make([]float32, w*h)
	}
	for i := range w * h {
		r, g, b, a := texelStraight(img.Pix[i*4 : i*4+4])
		planes[0][i], planes[1][i], planes[2][i], planes[3][i] = r*a, g*a, b*a, a
	}
	for c := range planes {
		blurMask(planes[c], w, h, sigma)
	}
	for i := range w * h {
		blend.putPremul(img.Pix[i*4:i*4+4:i*4+4], premul{planes[0][i], planes[1][i], planes[2][i], planes[3][i]})
	}
}

// contentsSeed is the seed of contentsKey's hashes, one for the process.
var contentsSeed = maphash.MakeSeed()

// contentsKey adds what the commands from lo to hi draw to a picture's key,
// as a hash of them.
func (p *widgetPainter) contentsKey(k *rasterKey, lo, hi int) {
	var h maphash.Hash
	h.SetSeed(contentsSeed)
	var buf []byte
	f := func(v float32) { buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(v)) }
	n := func(v int) { buf = binary.AppendVarint(buf, int64(v)) }
	col := func(c litehtml.Color) { buf = append(buf, c.R, c.G, c.B, c.A) }
	rect := func(r litehtml.Rect) { f(r.X); f(r.Y); f(r.W); f(r.H) }
	stops := func(s []litehtml.Stop) {
		n(len(s))
		for _, s := range s {
			f(s.Offset)
			col(s.Color)
		}
	}
	gradient := func(g *litehtml.Gradient) {
		if g == nil {
			n(0)
			return
		}
		n(g.Kind)
		for _, v := range [...]float32{g.X1, g.Y1, g.X2, g.Y2, g.R, g.FX, g.FY} {
			f(v)
		}
		stops(g.Stops)
	}
	for i := lo; i < hi && i < len(p.list); i++ {
		c := &p.list[i]
		buf = buf[:0]
		n(int(c.Kind))
		rect(c.Rect)
		if c.Radii != nil {
			for _, v := range c.Radii {
				f(v)
			}
		}
		rect(c.Clip)
		n(boolInt(c.HasClip))
		col(c.Color)
		f(c.Width)
		n(c.Font)
		f(c.X)
		f(c.Y)
		n(c.Image)
		if c.Kind == litehtml.Image && c.Image != 0 {
			if wi := p.backend.image(c.Image); wi != nil {
				n(int(wi.serial))
			}
		}
		n(c.Canvas)
		f(c.A.X)
		f(c.A.Y)
		f(c.B.X)
		f(c.B.Y)
		stops(c.Stops)
		for _, v := range c.Matrix {
			f(v)
		}
		f(c.Opacity)
		n(boolInt(c.Hidden))
		n(boolInt(c.Inset))
		n(len(c.Filters))
		for _, fl := range c.Filters {
			n(int(fl.Kind))
			f(fl.Amount)
			f(fl.X)
			f(fl.Y)
			col(fl.Color)
		}
		if pt := c.Path; pt != nil {
			n(len(pt.Ops))
			for _, o := range pt.Ops {
				buf = append(buf, byte(o))
			}
			for _, v := range pt.Points {
				f(v)
			}
			n(boolInt(pt.EvenOdd))
			n(boolInt(pt.Fill))
			col(pt.FillColor)
			gradient(pt.FillGradient)
			n(boolInt(pt.Stroke))
			col(pt.StrokeColor)
			gradient(pt.StrokeGradient)
			f(pt.StrokeWidth)
			n(pt.LineCap)
			n(pt.LineJoin)
			f(pt.MiterLimit)
			for _, v := range pt.Dashes {
				f(v)
			}
			f(pt.DashOffset)
		}
		h.Write(buf)
		h.WriteString(c.Text)
	}
	k.int(int(h.Sum64()))
}
