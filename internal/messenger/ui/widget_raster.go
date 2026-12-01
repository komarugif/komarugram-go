// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"

	"komarugram/pkg/litehtml"

	"gioui.org/f32"
	"gioui.org/op/paint"
)

// What Gio does not draw of a widget is drawn here on the CPU, into images
// widgetPainter keeps while they are drawn: radial and conic gradients, the
// colours of linear ones, box shadows with their blur, and pictures through
// colour filters.

// The bounds of what is drawn on the CPU. A raster is of the device pixels
// it covers, fewer when they are more than maxRasterPixels (the picture is
// then drawn larger), and a blur is made at a resolution where its standard
// deviation is at most maxRasterSigma pixels. What a paint makes at most,
// and what a widget's painter keeps, are bounded too: past them a raster is
// not drawn.
const (
	maxRasterSide      = 4096
	maxRasterPixels    = 1 << 20
	maxRasterSigma     = 16
	maxPaintPixels     = 8 << 20
	maxCachedPixels    = 6 << 20
	maxGradientTexels  = 4096
	rasterGenerationsK = 2
)

// Gio's images are textures of sRGB, which the GPU decodes to linear light
// channel by channel before it blends: a texel holds the sRGB encoding of
// its colour in linear light times its alpha, not its sRGB colour times its
// alpha as image.RGBA has it (the two differ where it is not opaque: a white
// of half its alpha comes out grey), and a picture read back from the GPU is
// the same (photoedit.Straighten). Every image the painter makes is written
// so, by putTexel, and the widget's pictures are rewritten so as they are
// decoded (gioTexels).

// linear is the linear light of each value of sRGB.
var linear = func() (t [256]float32) {
	for i := range t {
		v := float64(i) / 255
		if v <= 0.04045 {
			t[i] = float32(v / 12.92)
		} else {
			t[i] = float32(math.Pow((v+0.055)/1.055, 2.4))
		}
	}
	return t
}()

// encodeTable is the sRGB of linear light in 4096 steps.
var encodeTable = func() (t [4096]uint8) {
	for i := range t {
		v := float64(i) / 4095
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		t[i] = uint8(math.Round(min(max(v, 0), 1) * 255))
	}
	return t
}()

func encodeSRGB(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	return encodeTable[int(min(v, 1)*4095+0.5)]
}

// linearTable is the linear light of sRGB in 4096 steps.
var linearTable = func() (t [4096]float32) {
	for i := range t {
		v := float64(i) / 4095
		if v <= 0.04045 {
			t[i] = float32(v / 12.92)
		} else {
			t[i] = float32(math.Pow((v+0.055)/1.055, 2.4))
		}
	}
	return t
}()

// linearOf is the linear light of sRGB from 0 to 1.
func linearOf(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	return linearTable[int(min(v, 1)*4095+0.5)]
}

// putTexel writes a colour of straight sRGB, from 0 to 1, of alpha a, as
// Gio's images hold it.
func putTexel(p []byte, r, g, b, a float32) {
	if !(a > 0) {
		p[0], p[1], p[2], p[3] = 0, 0, 0, 0
		return
	}
	a = min(a, 1)
	p[0], p[1], p[2], p[3] = encodeSRGB(linearOf(r)*a), encodeSRGB(linearOf(g)*a), encodeSRGB(linearOf(b)*a), unit8(a)
}

// blendFix makes Gio blend a colour as a browser does. A browser blends in
// sRGB, Gio in linear light: half-transparent colours come out lighter over
// light ones and darker over dark ones than in Telegram's other clients (a
// shadow of black at 35% over white is #d4d4d4 in Gio, #a6a6a6 in a
// browser). Over one colour, the bubble's under the widget, a colour and an
// alpha can be had that Gio blends into what a browser blends of the
// colour given: put and color answer them. Over that colour this is exact;
// for a dark colour it is about exact over any (a shadow is), and elsewhere
// it is closer than the colour as it is, but not the same. Groups with an
// opacity layer, pictures and the edges Gio smooths blend as Gio does.
type blendFix struct {
	on bool
	// under is the colour under the widget, in sRGB and in linear light.
	under, lin [3]float32
}

func newBlendFix(under color.NRGBA) blendFix {
	if under.A != 255 {
		return blendFix{}
	}
	b := blendFix{on: true, under: [3]float32{srgb(under.R), srgb(under.G), srgb(under.B)}}
	for i, v := range b.under {
		b.lin[i] = linearOf(v)
	}
	return b
}

// fix is the linear colour q and the alpha that Gio blends into what a
// browser blends of the straight sRGB c of alpha a, over the colour under.
func (b *blendFix) fix(c [3]float32, a float32) (q [3]float32, alpha float32, ok bool) {
	if !b.on || !(a > 0) || a >= 1 {
		return q, a, false
	}
	var t [3]float32
	alpha = a
	for i := range c {
		// What a browser makes of it over under, in linear light, and the
		// least alpha that lets Gio make the same (0 <= q <= 1).
		t[i] = linearOf(c[i]*a + (1-a)*b.under[i])
		if l := b.lin[i]; l > 0 {
			alpha = max(alpha, 1-t[i]/l)
		}
		if l := b.lin[i]; l < 1 {
			alpha = max(alpha, (t[i]-l)/(1-l))
		}
	}
	alpha = min(alpha, 1)
	for i := range q {
		q[i] = min(max((t[i]-(1-alpha)*b.lin[i])/alpha, 0), 1)
	}
	return q, alpha, true
}

// put writes a texel of straight sRGB, from 0 to 1, and alpha.
func (b *blendFix) put(p []byte, r, g, bl, a float32) {
	q, alpha, ok := b.fix([3]float32{r, g, bl}, a)
	if !ok {
		putTexel(p, r, g, bl, a)
		return
	}
	p[0], p[1], p[2], p[3] = encodeSRGB(q[0]*alpha), encodeSRGB(q[1]*alpha), encodeSRGB(q[2]*alpha), unit8(alpha)
}

// putPremul writes a texel of premultiplied sRGB.
func (b *blendFix) putPremul(p []byte, c premul) {
	a := c[3]
	if !(a > 0) {
		p[0], p[1], p[2], p[3] = 0, 0, 0, 0
		return
	}
	b.put(p, c[0]/a, c[1]/a, c[2]/a, a)
}

// color is c as Gio is to blend it.
func (b *blendFix) color(c color.NRGBA) color.NRGBA {
	q, alpha, ok := b.fix([3]float32{srgb(c.R), srgb(c.G), srgb(c.B)}, srgb(c.A))
	if !ok {
		return c
	}
	return color.NRGBA{R: encodeSRGB(q[0]), G: encodeSRGB(q[1]), B: encodeSRGB(q[2]), A: unit8(alpha)}
}

// texelStraight is a texel's colour, straight sRGB from 0 to 1, and alpha.
func texelStraight(p []byte) (r, g, b, a float32) {
	a = float32(p[3]) / 255
	if !(a > 0) {
		return 0, 0, 0, 0
	}
	str := func(v uint8) float32 {
		return float32(encodeSRGB(linear[v]/a)) / 255
	}
	return str(p[0]), str(p[1]), str(p[2]), a
}

// gioTexels rewrites a picture decoded as image.RGBA (sRGB times alpha) as
// Gio's images hold it.
func gioTexels(img *image.RGBA) {
	for i := 0; i+3 < len(img.Pix); i += 4 {
		a := img.Pix[i+3]
		if a == 0 || a == 255 {
			continue
		}
		af := float32(a) / 255
		p := img.Pix[i : i+4 : i+4]
		putTexel(p, float32(unpremul(p[0], a))/255, float32(unpremul(p[1], a))/255, float32(unpremul(p[2], a))/255, af)
	}
}

// premul is a colour with premultiplied alpha, from 0 to 1.
type premul [4]float32

func premulOf(c color.NRGBA) premul {
	a := float32(c.A) / 255
	return premul{srgb(c.R) * a, srgb(c.G) * a, srgb(c.B) * a, a}
}

func srgb(v uint8) float32 { return float32(v) / 255 }

func (c premul) rgba() color.RGBA {
	return color.RGBA{R: unit8(c[0]), G: unit8(c[1]), B: unit8(c[2]), A: unit8(c[3])}
}

func unit8(v float32) uint8 {
	switch {
	case !(v > 0):
		return 0
	case v >= 1:
		return 255
	}
	return uint8(v*255 + 0.5)
}

// gradientRamp is the stops of a gradient through the painter's colours,
// premultiplied: CSS interpolates premultiplied sRGB.
type gradientRamp struct {
	offsets []float32
	colors  []premul
}

func newRamp(stops []litehtml.Stop, paint func(litehtml.Color) color.NRGBA) gradientRamp {
	r := gradientRamp{offsets: make([]float32, len(stops)), colors: make([]premul, len(stops))}
	last := float32(math.Inf(-1))
	for i, s := range stops {
		// A stop before the one ahead of it is placed on it, as CSS does.
		last = max(last, s.Offset)
		r.offsets[i], r.colors[i] = last, premulOf(paint(s.Color))
	}
	return r
}

// at is the colour at t.
func (r *gradientRamp) at(t float32) premul {
	n := len(r.offsets)
	switch {
	case n == 0:
		return premul{}
	case !(t > r.offsets[0]):
		return r.colors[0]
	case t >= r.offsets[n-1]:
		return r.colors[n-1]
	}
	lo, hi := 0, n-1
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if r.offsets[mid] <= t {
			lo = mid
		} else {
			hi = mid
		}
	}
	span := r.offsets[hi] - r.offsets[lo]
	if !(span > 0) {
		return r.colors[hi]
	}
	f := (t - r.offsets[lo]) / span
	a, b := r.colors[lo], r.colors[hi]
	return premul{a[0] + (b[0]-a[0])*f, a[1] + (b[1]-a[1])*f, a[2] + (b[2]-a[2])*f, a[3] + (b[3]-a[3])*f}
}

func (r *gradientRamp) key(k *rasterKey) {
	k.int(len(r.offsets))
	for i, o := range r.offsets {
		k.f(o)
		c := r.colors[i].rgba()
		k.int(int(c.R) | int(c.G)<<8 | int(c.B)<<16 | int(c.A)<<24)
	}
}

// colorMatrix is a colour function of CSS filters on straight-alpha colour:
// out = rgb · in + offset, alpha times alpha (Filter Effects 1, as twidget's
// filters.cpp writes them).
type colorMatrix struct {
	rgb    [9]float32
	offset float32
	alpha  float32
}

// colorMatrixOf is the matrix of a colour function; false for blur and
// drop-shadow.
func colorMatrixOf(f litehtml.Filter) (colorMatrix, bool) {
	m := colorMatrix{rgb: [9]float32{1, 0, 0, 0, 1, 0, 0, 0, 1}, alpha: 1}
	a := f.Amount
	if !(a >= -1e6 && a <= 1e6) {
		return m, false
	}
	switch f.Kind {
	case litehtml.Brightness:
		a = max(a, 0)
		m.rgb[0], m.rgb[4], m.rgb[8] = a, a, a
	case litehtml.Contrast:
		a = max(a, 0)
		m.rgb[0], m.rgb[4], m.rgb[8] = a, a, a
		m.offset = (1 - a) / 2
	case litehtml.Invert:
		k := min(max(a, 0), 1)
		m.rgb[0], m.rgb[4], m.rgb[8] = 1-2*k, 1-2*k, 1-2*k
		m.offset = k
	case litehtml.Opacity:
		m.alpha = min(max(a, 0), 1)
	case litehtml.Grayscale:
		s := 1 - min(max(a, 0), 1)
		m.rgb = [9]float32{0.2126 + 0.7874*s, 0.7152 - 0.7152*s, 0.0722 - 0.0722*s,
			0.2126 - 0.2126*s, 0.7152 + 0.2848*s, 0.0722 - 0.0722*s,
			0.2126 - 0.2126*s, 0.7152 - 0.7152*s, 0.0722 + 0.9278*s}
	case litehtml.Sepia:
		s := 1 - min(max(a, 0), 1)
		m.rgb = [9]float32{0.393 + 0.607*s, 0.769 - 0.769*s, 0.189 - 0.189*s,
			0.349 - 0.349*s, 0.686 + 0.314*s, 0.168 - 0.168*s,
			0.272 - 0.272*s, 0.534 - 0.534*s, 0.131 + 0.869*s}
	case litehtml.Saturate:
		s := max(a, 0)
		m.rgb = [9]float32{0.213 + 0.787*s, 0.715 - 0.715*s, 0.072 - 0.072*s,
			0.213 - 0.213*s, 0.715 + 0.285*s, 0.072 - 0.072*s,
			0.213 - 0.213*s, 0.715 - 0.715*s, 0.072 + 0.928*s}
	case litehtml.HueRotate:
		r := float64(a) * math.Pi / 180
		c, s := float32(math.Cos(r)), float32(math.Sin(r))
		m.rgb = [9]float32{0.213 + c*0.787 - s*0.213, 0.715 - c*0.715 - s*0.715, 0.072 - c*0.072 + s*0.928,
			0.213 - c*0.213 + s*0.143, 0.715 + c*0.285 + s*0.140, 0.072 - c*0.072 - s*0.283,
			0.213 - c*0.213 - s*0.787, 0.715 - c*0.715 + s*0.715, 0.072 + c*0.928 + s*0.072}
	default:
		return m, false
	}
	return m, true
}

func (m *colorMatrix) apply(c color.NRGBA) color.NRGBA {
	r, g, b := srgb(c.R), srgb(c.G), srgb(c.B)
	return color.NRGBA{
		R: unit8(m.rgb[0]*r + m.rgb[1]*g + m.rgb[2]*b + m.offset),
		G: unit8(m.rgb[3]*r + m.rgb[4]*g + m.rgb[5]*b + m.offset),
		B: unit8(m.rgb[6]*r + m.rgb[7]*g + m.rgb[8]*b + m.offset),
		A: unit8(srgb(c.A) * m.alpha),
	}
}

func (m *colorMatrix) key(k *rasterKey) {
	for _, v := range m.rgb {
		k.f(v)
	}
	k.f(m.offset)
	k.f(m.alpha)
}

// rasterKey names a raster in the painter's cache by what it was made of.
type rasterKey struct{ b []byte }

func (k *rasterKey) f(v float32) { k.b = binary.LittleEndian.AppendUint32(k.b, math.Float32bits(v)) }
func (k *rasterKey) int(v int)   { k.b = binary.AppendVarint(k.b, int64(v)) }
func (k *rasterKey) str(s string) {
	k.int(len(s))
	k.b = append(k.b, s...)
}

// rasterCache keeps a widget's rasters while they are drawn: those of the
// last paints, as many pixels as maxCachedPixels.
type rasterCache struct {
	entries map[string]*raster
	pixels  int
	gen     uint64
}

type raster struct {
	img  *image.RGBA
	op   paint.ImageOp
	used uint64
}

func (c *rasterCache) get(key []byte) *raster {
	r := c.entries[string(key)]
	if r != nil {
		r.used = c.gen
	}
	return r
}

func (c *rasterCache) put(key []byte, img *image.RGBA) *raster {
	if c.entries == nil {
		c.entries = map[string]*raster{}
	}
	r := &raster{img: img, op: paint.NewImageOp(img), used: c.gen}
	c.entries[string(key)] = r
	c.pixels += img.Rect.Dx() * img.Rect.Dy()
	return r
}

// endPaint lets go of what the last paints did not draw, and of the oldest
// past the cache's bound.
func (c *rasterCache) endPaint() {
	for k, r := range c.entries {
		if c.gen-r.used >= rasterGenerationsK || c.pixels > maxCachedPixels && r.used != c.gen {
			c.pixels -= r.img.Rect.Dx() * r.img.Rect.Dy()
			delete(c.entries, k)
		}
	}
	c.gen++
}

func (c *rasterCache) clear() {
	clear(c.entries)
	c.pixels = 0
}

// rrect is a rounded rectangle, its radii fitted to it as CSS fits them.
type rrect struct {
	x, y, w, h float32
	r          litehtml.Radii
}

func newRRect(r litehtml.Rect, q *litehtml.Radii) rrect {
	out := rrect{x: r.X, y: r.Y, w: max(r.W, 0), h: max(r.H, 0)}
	if q != nil {
		out.r = fitRadii(*q, out.w, out.h)
	}
	return out
}

// fitRadii scales radii down where adjacent ones overlap (CSS Backgrounds 3,
// "Overlapping curves").
func fitRadii(q litehtml.Radii, w, h float32) litehtml.Radii {
	for i := range q {
		if !(q[i] > 0) {
			q[i] = 0
		}
	}
	f := float32(1)
	fit := func(side, a, b float32) {
		if a+b > side {
			f = min(f, side/(a+b))
		}
	}
	fit(w, q[0], q[2])
	fit(w, q[6], q[4])
	fit(h, q[1], q[7])
	fit(h, q[3], q[5])
	if f < 1 {
		for i := range q {
			q[i] *= f
		}
	}
	return q
}

func (r rrect) rounded() bool {
	for _, v := range r.r {
		if v > 0 {
			return true
		}
	}
	return false
}

// grown is the rectangle grown by d on every side (shrunk for d below
// zero), its radii with it: a corner that is square stays square, as for
// a box shadow's spread.
func (r rrect) grown(d float32) rrect {
	out := rrect{x: r.x - d, y: r.y - d, w: max(r.w+2*d, 0), h: max(r.h+2*d, 0)}
	for i, v := range r.r {
		if v > 0 {
			out.r[i] = max(v+d, 0)
		}
	}
	out.r = fitRadii(out.r, out.w, out.h)
	return out
}

// coverage is how much of a pixel of side px around (x, y) is inside.
func (r rrect) coverage(x, y, px float32) float32 {
	return min(max(0.5-r.distance(x, y)/px, 0), 1)
}

// distance is about the signed distance from (x, y) to the edge, below
// zero inside; exact for a plain rectangle, a close one for the corners'
// ellipses.
func (r rrect) distance(x, y float32) float32 {
	cx, cy := r.x+r.w/2, r.y+r.h/2
	hw, hh := r.w/2, r.h/2
	dx, dy := x-cx, y-cy
	// The corner of the quadrant.
	var rx, ry float32
	switch {
	case dx < 0 && dy < 0:
		rx, ry = r.r[0], r.r[1]
	case dx >= 0 && dy < 0:
		rx, ry = r.r[2], r.r[3]
	case dx >= 0:
		rx, ry = r.r[4], r.r[5]
	default:
		rx, ry = r.r[6], r.r[7]
	}
	ax, ay := abs32(dx), abs32(dy)
	if rx > 0 && ry > 0 && ax > hw-rx && ay > hh-ry {
		px, py := (ax-(hw-rx))/rx, (ay-(hh-ry))/ry
		k := float32(math.Sqrt(float64(px*px + py*py)))
		return (k - 1) * min(rx, ry)
	}
	qx, qy := ax-hw, ay-hh
	if qx > 0 || qy > 0 {
		ox, oy := max(qx, 0), max(qy, 0)
		return float32(math.Sqrt(float64(ox*ox + oy*oy)))
	}
	return max(qx, qy)
}

// blurMask blurs a w × h mask by a Gaussian of sigma pixels, the outside
// being zero, as three box blurs on each axis (the boxes of SVG's
// feGaussianBlur).
func blurMask(m []float32, w, h int, sigma float32) {
	if !(sigma > 0.2) || w <= 0 || h <= 0 {
		return
	}
	tmp := make([]float32, max(w, h))
	line := make([]float32, max(w, h))
	for _, size := range boxSizes(sigma) {
		r := (size - 1) / 2
		for y := 0; y < h; y++ {
			row := m[y*w : (y+1)*w]
			copy(line, row)
			boxLine(line[:w], tmp[:w], r)
			copy(row, tmp[:w])
		}
		for x := 0; x < w; x++ {
			for y := 0; y < h; y++ {
				line[y] = m[y*w+x]
			}
			boxLine(line[:h], tmp[:h], r)
			for y := 0; y < h; y++ {
				m[y*w+x] = tmp[y]
			}
		}
	}
}

// boxSizes are three odd box widths whose blurs together come close to a
// Gaussian of sigma.
func boxSizes(sigma float32) [3]int {
	const n = 3
	s := float64(sigma)
	ideal := math.Sqrt(12*s*s/n + 1)
	wl := int(math.Floor(ideal))
	if wl%2 == 0 {
		wl--
	}
	wl = max(wl, 1)
	wu := wl + 2
	m := int(math.Round((12*s*s - n*float64(wl*wl) - 4*n*float64(wl) - 3*n) / (-4*float64(wl) - 4)))
	var out [3]int
	for i := range out {
		if i < m {
			out[i] = wl
		} else {
			out[i] = wu
		}
	}
	return out
}

// boxLine is a box blur of radius r of src into dst, zero outside.
func boxLine(src, dst []float32, r int) {
	n := len(src)
	scale := 1 / float32(2*r+1)
	var sum float32
	for i := 0; i <= min(r, n-1); i++ {
		sum += src[i]
	}
	for i := 0; i < n; i++ {
		dst[i] = sum * scale
		if j := i - r; j >= 0 {
			sum -= src[j]
		}
		if j := i + r + 1; j < n {
			sum += src[j]
		}
	}
}

// maskImage colours a mask of coverage with c.
func maskImage(m []float32, w, h int, c color.NRGBA, blend *blendFix) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r, g, b, a := srgb(c.R), srgb(c.G), srgb(c.B), srgb(c.A)
	for i, v := range m {
		if !(v > 0) {
			continue
		}
		blend.put(img.Pix[i*4:i*4+4:i*4+4], r, g, b, min(v, 1)*a)
	}
	return img
}

// filteredImage is src through the colour functions inner, a silhouette of
// the colour sil when it is not nil, and the functions outer; each list's
// innermost last.
func filteredImage(src *image.RGBA, inner []colorMatrix, sil *color.NRGBA, outer []colorMatrix) *image.RGBA {
	out := image.NewRGBA(src.Rect)
	for i := 0; i+3 < len(src.Pix); i += 4 {
		if src.Pix[i+3] == 0 {
			continue
		}
		// Straight alpha, for the functions.
		r, g, b, a := texelStraight(src.Pix[i : i+4])
		c := color.NRGBA{R: unit8(r), G: unit8(g), B: unit8(b), A: unit8(a)}
		for j := len(inner) - 1; j >= 0; j-- {
			c = inner[j].apply(c)
		}
		if sil != nil {
			c = color.NRGBA{R: sil.R, G: sil.G, B: sil.B, A: uint8((int(sil.A)*int(c.A) + 127) / 255)}
		}
		for j := len(outer) - 1; j >= 0; j-- {
			c = outer[j].apply(c)
		}
		putTexel(out.Pix[i:i+4:i+4], srgb(c.R), srgb(c.G), srgb(c.B), srgb(c.A))
	}
	return out
}

func unpremul(v, a uint8) uint8 {
	return uint8(min((int(v)*255+int(a)/2)/int(a), 255))
}

// rasterGrid maps a raster's pixels onto device pixels and the local
// coordinates of what is drawn: pixel (x, y) covers step device pixels from
// origin + (x, y)·step.
type rasterGrid struct {
	w, h   int
	origin f32.Point
	step   float32
	// toLocal maps device pixels to local coordinates.
	toLocal f32.Affine2D
}

// local is the local point at the centre of pixel (x, y).
func (g *rasterGrid) local(x, y int) f32.Point {
	return g.toLocal.Transform(f32.Pt(g.origin.X+(float32(x)+0.5)*g.step, g.origin.Y+(float32(y)+0.5)*g.step))
}

func (g *rasterGrid) key(k *rasterKey) {
	k.int(g.w)
	k.int(g.h)
	k.f(g.origin.X)
	k.f(g.origin.Y)
	k.f(g.step)
	sx, hx, ox, hy, sy, oy := g.toLocal.Elems()
	for _, v := range []float32{sx, hx, ox, hy, sy, oy} {
		k.f(v)
	}
}

// fill makes the pixels of the grid by their local points.
func (g *rasterGrid) fill(shade func(f32.Point) premul, blend *blendFix) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, g.w, g.h))
	for y := 0; y < g.h; y++ {
		row := img.Pix[y*img.Stride:]
		for x := 0; x < g.w; x++ {
			blend.putPremul(row[x*4:x*4+4:x*4+4], shade(g.local(x, y)))
		}
	}
	return img
}

// radialT is where a point is on a radial gradient: the ellipse about c of
// radii r, 0 at c and 1 on it.
func radialT(p, c f32.Point, rx, ry float32) float32 {
	dx, dy := (p.X-c.X)/rx, (p.Y-c.Y)/ry
	return float32(math.Sqrt(float64(dx*dx + dy*dy)))
}

// focalT is where a point is on an SVG radial gradient about c of radius r
// with its focus at f: on the circle about f + t·(c − f) of radius t·r.
func focalT(p, c, f f32.Point, r float32) float32 {
	cdx, cdy := c.X-f.X, c.Y-f.Y
	pdx, pdy := p.X-f.X, p.Y-f.Y
	a := cdx*cdx + cdy*cdy - r*r
	b := pdx*cdx + pdy*cdy
	cc := pdx*pdx + pdy*pdy
	if abs32(a) < 1e-6 {
		if b == 0 {
			return 0
		}
		return cc / (2 * b)
	}
	d := b*b - a*cc
	if d < 0 {
		return 1
	}
	sq := float32(math.Sqrt(float64(d)))
	t := (b - sq) / a
	if t2 := (b + sq) / a; a < 0 || t < 0 {
		t = max(t, t2)
	}
	return t
}

// conicT is where a point is on a conic gradient about c starting at angle
// degrees clockwise from the top: 0 there, going round to 1.
func conicT(p, c f32.Point, angle float32) float32 {
	a := math.Atan2(float64(p.X-c.X), float64(c.Y-p.Y)) * 180 / math.Pi
	t := (a - float64(angle)) / 360
	t -= math.Floor(t)
	return float32(t)
}
