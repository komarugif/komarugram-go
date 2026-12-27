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
	if c.kind == chartShares {
		return chartScale{0, 100, 20}
	}
	lo, hi := math.Inf(1), float64(0)
	if c.kind == chartBars {
		lo = 0
		for j := int(from); j <= int(math.Ceil(to)); j++ {
			var sum float64
			for i, line := range c.data.Lines {
				if c.lines[i].on {
					sum += float64(max(0, line.Y[j]))
				}
			}
			hi = max(hi, sum)
		}
	} else {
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
	scale, right   chartScale
	kind           chartKind
	selected       int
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
	key := chartCacheKey{size: size, metric: gtx.Metric, theme: wdk.GetMaterialTheme(gtx), data: c.data, kind: c.kind}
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
	target, right := c.scales(c.from, c.to)
	c.scale = chartScale{float64(chartTween(gtx, &c.low, float32(target.low))), float64(chartTween(gtx, &c.high, float32(target.high))), target.step}
	if c.kind == chartDual {
		c.right = chartScale{0, float64(chartTween(gtx, &c.rightHigh, float32(right.high))), right.step}
	}
	key.scale, key.right = c.scale, c.right
	if c.kind == chartBars {
		key.selected = c.selected
	}
	c.plot.draw(gtx, key, func(gtx layout.Context) {
		rulers := op.Record(gtx.Ops)
		c.rulers(gtx, size)
		grid := rulers.Stop()
		overlay := c.kind == chartBars || c.kind == chartShares
		if !overlay {
			grid.Add(gtx.Ops)
		}
		at := op.Offset(image.Pt(c.gutter, 0)).Push(gtx.Ops)
		size.X -= c.gutter + c.rightGutter
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		c.drawSeries(gtx, size, c.from, c.to, c.scale, c.right, gtx.Dp(2), gtx.Dp(12), c.selected)
		area.Pop()
		at.Pop()
		if overlay {
			grid.Add(gtx.Ops)
		}
	})
}

func (c *chart) rulers(gtx layout.Context, size image.Point) {
	col := scheme(gtx).SurfaceVariant.OnColor
	gtx.Constraints = layout.Constraints{Max: size}
	if c.kind == chartDual {
		c.dualRulers(gtx, size)
		return
	}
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
		if c.kind == chartShares {
			txt += "%"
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

// A column and a step cover a full interval centred on their sample.
func (c *chart) bounds(from, to float64) (float64, float64) {
	if c.kind == chartBars || c.kind == chartSteps {
		return from - .5, to + .5
	}
	return from, to
}

func (c *chart) scales(from, to float64) (chartScale, chartScale) {
	if c.kind != chartDual {
		return c.limits(from, to), chartScale{}
	}
	// Give both axes the same number of intervals, with independent units.
	var axes [2]chartScale
	for i := range axes {
		var peak int64
		for _, y := range c.data.Lines[i].Y[int(from) : int(math.Ceil(to))+1] {
			peak = max(peak, y)
		}
		step := math.Pow10(max(0, int(math.Floor(math.Log10(max(1, float64(peak)/4))))))
		for _, k := range []float64{1, 2, 2.5, 5, 10} {
			v := math.Ceil(step * k)
			if 4*v >= float64(peak) {
				axes[i] = chartScale{0, 4 * v, v}
				break
			}
		}
	}
	return axes[0], axes[1]
}

func (c *chart) dualRulers(gtx layout.Context, size image.Point) {
	var labels [2][5]string
	gaps := [2]int{}
	for j, s := range []chartScale{c.scale, c.right} {
		for i := range labels[j] {
			n := math.Round(s.high * float64(i) / 4)
			txt := strconv.FormatFloat(n, 'f', 0, 64)
			if n >= 10000 && n < float64(math.MaxInt) {
				txt = shortCount(int(n))
			}
			labels[j][i] = txt
			gaps[j] = min(size.X/3, max(gaps[j], measureLabel(gtx, txt, token.TypestyleLabelSmall).X+gtx.Dp(10)))
		}
	}
	c.gutter, c.rightGutter = gaps[0], gaps[1]
	for i := range labels[0] {
		y := int(c.scale.y(c.scale.high*float64(i)/4, size.Y, gtx.Dp(12)))
		paint.FillShape(gtx.Ops, scheme(gtx).SurfaceVariant.OnColor.SetOpacity(.14).AsNRGBA(), clip.Rect(image.Rect(c.gutter, y, size.X-c.rightGutter, y+max(1, gtx.Dp(1)))).Op())
		for j := range labels {
			if c.lines[j].alpha == 0 {
				continue
			}
			x := 0
			if j == 1 {
				x = size.X - gaps[1] + gtx.Dp(10)
			}
			at := op.Offset(image.Pt(x, max(0, y-gtx.Dp(8)))).Push(gtx.Ops)
			col := chartTextColor(gtx, token.MatColor(c.data.Lines[j].Color))
			label(gtx, labels[j][i], token.TypestyleLabelSmall, col.SetOpacity(token.OpacityLevel(c.lines[j].alpha)), 1)
			at.Pop()
		}
	}
}

func (c *chart) drawStack(gtx layout.Context, size image.Point, from, to float64, s chartScale, pad, selected int) {
	first, last := int(from), int(math.Ceil(to))
	from, to = c.bounds(from, to)
	value := func(i, j int) float64 { return float64(max(0, c.data.Lines[i].Y[j])) * float64(c.lines[i].alpha) }
	if c.kind == chartBars {
		step := float32(size.X) / float32(to-from)
		for j := first; j <= last; j++ {
			x := chartX(j, from, to, size.X)
			left, right := int(math.Round(float64(x-step/2))), int(math.Round(float64(x+step/2)))
			sum := float64(0)
			for i, line := range c.data.Lines {
				v := value(i, j)
				if v == 0 {
					continue
				}
				col := line.Color
				if selected >= 0 && selected != j {
					col.A = 128
				}
				bottom := int(s.y(sum, size.Y, pad))
				sum += v
				top := int(s.y(sum, size.Y, pad))
				if top < bottom && right > left {
					paint.FillShape(gtx.Ops, col, clip.Rect(image.Rect(left, top, right, bottom)).Op())
				}
			}
		}
		return
	}
	// Cover the preceding band up to each cumulative boundary. A run ends
	// where every series is zero, leaving a gap instead of inventing a share.
	sums := make([]float64, last-first+1)
	for j := range sums {
		for i := range c.lines {
			sums[j] += value(i, first+j)
		}
	}
	base := s.y(0, size.Y, pad)
	step := float32(size.X) / float32(max(1, to-from))
	for a := 0; a < len(sums); {
		if sums[a] == 0 {
			a++
			continue
		}
		b := a
		for b+1 < len(sums) && sums[b+1] > 0 {
			b++
		}
		remaining := append([]float64(nil), sums[a:b+1]...)
		for i := len(c.lines) - 1; i >= 0; i-- {
			if c.lines[i].alpha == 0 {
				continue
			}
			var path clip.Path
			path.Begin(gtx.Ops)
			left := chartX(first+a, from, to, size.X) - step/2
			right := chartX(first+b, from, to, size.X) + step/2
			path.MoveTo(f32.Pt(left, base))
			for j := a; j <= b; j++ {
				y := s.y(100*remaining[j-a]/sums[j], size.Y, pad)
				if j == a {
					path.LineTo(f32.Pt(left, y))
				}
				path.LineTo(f32.Pt(chartX(first+j, from, to, size.X), y))
				if j == b {
					path.LineTo(f32.Pt(right, y))
				}
				remaining[j-a] -= value(i, first+j)
			}
			path.LineTo(f32.Pt(right, base))
			path.Close()
			paint.FillShape(gtx.Ops, c.data.Lines[i].Color, clip.Outline{Path: path.End()}.Op())
		}
		a = b + 1
	}
}

// Keep the hue of a line while lifting its contrast for small type.
func chartTextColor(gtx layout.Context, col token.MatColor) token.MatColor {
	return token.LerpColor(col, scheme(gtx).Surface.OnColor, .25)
}

func (c *chart) drawSeries(gtx layout.Context, size image.Point, from, to float64, s, right chartScale, width, pad, selected int) {
	switch c.kind {
	case chartBars, chartShares:
		c.drawStack(gtx, size, from, to, s, pad, selected)
		return
	}
	first, last := int(from), int(math.Ceil(to))
	from, to = c.bounds(from, to)
	for i, line := range c.data.Lines {
		a := c.lines[i].alpha
		if a <= 0 {
			continue
		}
		col := line.Color
		col.A = uint8(255 * a)
		if i == 1 && c.kind == chartDual {
			s = right
		}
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
			if c.kind == chartSteps {
				var path clip.Path
				path.Begin(gtx.Ops)
				step := float32(size.X) / float32(to-from)
				startPoint := point(start)
				path.MoveTo(f32.Pt(startPoint.X-step/2, startPoint.Y))
				for j := start; j <= end; j++ {
					p := point(j)
					if j > start {
						path.LineTo(f32.Pt(p.X-step/2, p.Y))
					}
					path.LineTo(f32.Pt(p.X+step/2, p.Y))
				}
				paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: float32(max(1, width))}.Op())
			} else if end == start {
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
		left, right := c.scales(0, last)
		c.drawSeries(gtx, size, 0, last, left, right, gtx.Dp(1), gtx.Dp(4), -1)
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
