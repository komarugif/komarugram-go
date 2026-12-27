// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"strconv"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type chartScale struct{ low, high, step float64 }

// Round the tick interval up to a multiple of 1, 2 or 5. Keep the low
// end close to the visible minimum even for a channel with millions of readers.
func (c *chart) limits(from, to float64) chartScale {
	lo, hi := math.Inf(1), float64(0)
	for i, line := range c.data.Lines {
		if !c.lines[i].on {
			continue
		}
		for _, y := range line.Y[int(from) : int(math.Ceil(to))+1] {
			if y >= 0 {
				lo = min(lo, float64(y))
				hi = max(hi, float64(y))
			}
		}
	}
	if lo > hi {
		lo = 0
	}
	if hi == lo {
		lo = max(0, lo-1)
		hi++
	}
	step := math.Pow10(max(0, int(math.Floor(math.Log10((hi-lo)/4)))))
	for _, factor := range []float64{1, 2, 5, 10} {
		s := step * factor
		a, b := math.Floor(lo/s), math.Ceil(hi/s)
		if b-a <= 5 {
			return chartScale{a * s, b * s, s}
		}
	}
	return chartScale{lo, hi, (hi - lo) / 5}
}

func (s chartScale) y(v float64, h, pad int) float32 {
	return float32(float64(h-pad) - (v-s.low)/max(1, s.high-s.low)*float64(h-2*pad))
}

func chartX(i int, from, to float64, w int) float32 {
	if to <= from {
		return float32(w) / 2
	}
	return float32((float64(i) - from) / (to - from) * float64(w))
}

type chartCacheKey struct {
	size           image.Point
	metric         unit.Metric
	theme          *token.Theme
	data           *model.Chart
	from, to       float64
	alpha          [50]float32
	scale          chartScale
	catalog        localization.Catalog
	step, previous int
	progress       float32
}

type chartCache struct {
	ops  op.Ops
	key  chartCacheKey
	call op.CallOp
}

func (c *chart) key(gtx layout.Context, size image.Point) chartCacheKey {
	key := chartCacheKey{size: size, metric: gtx.Metric, theme: wdk.GetMaterialTheme(gtx), data: c.data}
	for i := range min(len(key.alpha), len(c.lines)) {
		key.alpha[i] = c.lines[i].alpha
	}
	return key
}

// Record geometry alone. Input, selected points and the range handles
// are live operations outside these macros.
func (cache *chartCache) draw(gtx layout.Context, key chartCacheKey, draw func(layout.Context)) {
	if cache.key != key {
		cache.ops.Reset()
		inner := gtx
		inner.Ops = &cache.ops
		rec := op.Record(inner.Ops)
		draw(inner)
		cache.call = rec.Stop()
		cache.key = key
	}
	cache.call.Add(gtx.Ops)
}

func (c *chart) drawPlot(gtx layout.Context, size image.Point) {
	key := c.key(gtx, size)
	key.from, key.to = c.from, c.to
	target := c.limits(c.from, c.to)
	c.scale = chartScale{float64(chartTween(gtx, &c.low, float32(target.low))), float64(chartTween(gtx, &c.high, float32(target.high))), target.step}
	key.scale = c.scale
	c.plot.draw(gtx, key, func(gtx layout.Context) {
		c.rulers(gtx, size)
		defer op.Offset(image.Pt(c.gutter, 0)).Push(gtx.Ops).Pop()
		size.X -= c.gutter
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		c.drawLines(gtx, size, c.from, c.to, c.scale, gtx.Dp(2), gtx.Dp(12))
	})
}

func (c *chart) rulers(gtx layout.Context, size image.Point) {
	col := scheme(gtx).SurfaceVariant.OnColor
	gtx.Constraints = layout.Constraints{Max: size}
	// During a transition the spacing follows the current scale.
	s := c.scale
	step := s.step
	for (s.high-s.low)/step > 5.01 {
		step *= 2
	}
	start := math.Ceil(s.low/step) * step
	var labels [6]string
	c.gutter = 0
	for i := range labels {
		v := start + float64(i)*step
		if v > s.high {
			break
		}
		txt := strconv.FormatFloat(v, 'f', 0, 64)
		// shortCount truncates thousands. Keep distinct ticks when
		// the visible movement is smaller than its precision.
		if v >= 10000 && v+step < float64(math.MaxInt) && shortCount(int(v-step)) != shortCount(int(v)) && shortCount(int(v)) != shortCount(int(v+step)) {
			txt = shortCount(int(v))
		}
		labels[i] = txt
		c.gutter = max(c.gutter, measureLabel(gtx, txt, token.TypestyleLabelSmall).X+gtx.Dp(10))
	}
	c.gutter = min(c.gutter, size.X/3)
	for i, txt := range labels {
		if txt == "" {
			break
		}
		y := int(s.y(start+float64(i)*step, size.Y, gtx.Dp(12)))
		paint.FillShape(gtx.Ops, col.SetOpacity(.14).AsNRGBA(), clip.Rect(image.Rect(c.gutter, y, size.X, y+max(1, gtx.Dp(1)))).Op())
		at := op.Offset(image.Pt(0, max(0, y-gtx.Dp(8)))).Push(gtx.Ops)
		label(gtx, txt, token.TypestyleLabelSmall, col, 1)
		at.Pop()
	}
}

// Keep the hue of a line while lifting its contrast for small type.
func chartTextColor(gtx layout.Context, col token.MatColor) token.MatColor {
	return token.LerpColor(col, scheme(gtx).Surface.OnColor, .25)
}

func (c *chart) drawLines(gtx layout.Context, size image.Point, from, to float64, s chartScale, width, pad int) {
	for i, line := range c.data.Lines {
		a := c.lines[i].alpha
		if a <= 0 {
			continue
		}
		col := line.Color
		col.A = uint8(255 * a)
		first, last := int(from), int(math.Ceil(to))
		for start := first; start <= last; {
			if line.Y[start] < 0 {
				start++
				continue
			}
			end := start
			for end < last && line.Y[end+1] >= 0 {
				end++
			}
			point := func(j int) f32.Point {
				return f32.Pt(chartX(j, from, to, size.X), s.y(float64(line.Y[j]), size.Y, pad))
			}
			if end == start {
				pt := point(start).Round()
				r := max(1, width)
				paint.FillShape(gtx.Ops, col, clip.Ellipse(image.Rect(pt.X-r, pt.Y-r, pt.X+r, pt.Y+r)).Op(gtx.Ops))
			} else {
				var path clip.Path
				path.Begin(gtx.Ops)
				path.MoveTo(point(start))
				for j := start + 1; j <= end; j++ {
					path.LineTo(point(j))
				}
				paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: float32(max(1, width))}.Op())
			}
			start = end + 1
		}
	}
}

func (c *chart) drawBar(gtx layout.Context, size image.Point) {
	key := c.key(gtx, size)
	r := gtx.Dp(6)
	area := clip.UniformRRect(image.Rectangle{Max: size}, r).Push(gtx.Ops)
	defer area.Pop()
	c.bar.drag.Add(gtx.Ops)
	c.mini.draw(gtx, key, func(gtx layout.Context) {
		last := float64(len(c.data.X) - 1)
		c.drawLines(gtx, size, 0, last, c.limits(0, last), gtx.Dp(1), gtx.Dp(4))
	})
	left, right := c.barEdges(size.X)
	sc := scheme(gtx)
	shade := sc.SurfaceVariant.Color.SetOpacity(.62)
	rect := func(x, y, w, h int, col token.MatColor) {
		if w > 0 && h > 0 {
			paint.FillShape(gtx.Ops, col.AsNRGBA(), clip.Rect(image.Rect(x, y, x+w, y+h)).Op())
		}
	}
	rect(0, 0, left, size.Y, shade)
	rect(right, 0, size.X-right, size.Y, shade)
	border := token.LerpColor(sc.Surface.Color, sc.Primary.Color, .52)
	thickness := max(1, gtx.Dp(2))
	rect(left, 0, right-left, thickness, border)
	rect(left, size.Y-thickness, right-left, thickness, border)
	grip := gtx.Dp(10)
	for _, edge := range []int{-1, 1} {
		x := left
		if edge == 1 {
			x = right - grip
		}
		col := border
		if c.bar.hover == edge || c.bar.drag.Dragging() && c.bar.edge == edge {
			col = sc.Primary.Color
		}
		rect(x, 0, grip, size.Y, col)
		rect(x+(grip-thickness)/2, (size.Y-gtx.Dp(12))/2, thickness, gtx.Dp(12), sc.Primary.OnColor)
	}
	switch {
	case c.bar.hover != 0:
		pointer.CursorColResize.Add(gtx.Ops)
	case c.bar.drag.Dragging():
		pointer.CursorGrabbing.Add(gtx.Ops)
	default:
		pointer.CursorGrab.Add(gtx.Ops)
	}
}
