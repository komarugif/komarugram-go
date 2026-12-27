// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/localization"
)

func (c *chart) date(l localization.Catalog, i int, full bool) string {
	xs := c.data.X
	x := xs[i]
	if x >= 0 && x < 24 {
		return fmt.Sprintf("%02d:00", x)
	}
	t := time.UnixMilli(x).UTC()
	if len(xs) > 1 && xs[1]-xs[0] < int64(24*time.Hour/time.Millisecond) {
		t = t.Local()
		if !full {
			return t.Format("15:04")
		}
		return statsDate(l, t, false) + ", " + t.Format("15:04")
	}
	if full && c.data.Weeks {
		return statsDate(l, t, false) + " — " + statsDate(l, t.AddDate(0, 0, 7), true)
	}
	return statsDate(l, t, full)
}

func (c *chart) rangeText(l localization.Catalog) string {
	from, to := int(math.Round(c.from)), int(math.Round(c.to))
	if c.data.Weeks && from != to {
		return statsDate(l, time.UnixMilli(c.data.X[from]).UTC(), true) + " — " + statsDate(l, time.UnixMilli(c.data.X[to]).UTC().AddDate(0, 0, 7), true)
	}
	if from == to {
		return c.date(l, from, true)
	}
	return c.date(l, from, true) + " — " + c.date(l, to, true)
}

func (c *chart) drawDates(gtx layout.Context, size image.Point, l localization.Catalog) {
	defer op.Offset(image.Pt(c.gutter, 0)).Push(gtx.Ops).Pop()
	size.X -= c.gutter + c.rightGutter
	from, to := c.bounds(c.from, c.to)
	step := 1
	for float64(step)*float64(size.X) < (c.to-c.from)*float64(gtx.Sp(68)) {
		step *= 2
	}
	if step != c.dateStep {
		c.previousStep, c.dateStep = c.dateStep, step
	}
	// The labels shared by both strides stay in place while the rest fade.
	stride := min(step, c.previousStep)
	if stride == 0 {
		c.previousStep = step
		stride = step
	}
	alpha := chartTween(gtx, &c.dateFade, float32(step))
	progress := float32(1)
	if c.previousStep != step {
		progress = max(0, min(1, (alpha-float32(c.previousStep))/float32(step-c.previousStep)))
	}
	if progress == 1 {
		c.previousStep = step
		stride = step
	}
	key := c.key(gtx, size)
	key.from, key.to, key.catalog, key.step, key.previous, key.progress = c.from, c.to, l, step, c.previousStep, progress
	c.dates.draw(gtx, key, func(gtx layout.Context) {
		gtx.Constraints = layout.Constraints{Max: image.Pt(size.X, gtx.Dp(21))}
		for i := (int(math.Ceil(c.from)) + stride - 1) / stride * stride; i <= int(c.to); i += stride {
			opacity := float32(1)
			if i%step != 0 {
				opacity = 1 - progress
			} else if i%c.previousStep != 0 {
				opacity = progress
			}
			x := int(chartX(i, from, to, size.X))
			opacity *= min(1, .48+float32(min(x, size.X-x))/float32(max(1, gtx.Dp(60))))
			macro := op.Record(gtx.Ops)
			d := label(gtx, c.date(l, i, false), token.TypestyleLabelSmall, scheme(gtx).SurfaceVariant.OnColor.SetOpacity(token.OpacityLevel(opacity)), 1)
			call := macro.Stop()
			at := op.Offset(image.Pt(max(0, min(size.X-d.Size.X, x-d.Size.X/2)), size.Y+gtx.Dp(6))).Push(gtx.Ops)
			call.Add(gtx.Ops)
			at.Pop()
		}
	})
}

func (c *chart) drawDetails(gtx layout.Context, size image.Point, l localization.Catalog) {
	target := float32(0)
	if c.selected >= 0 {
		target = 1
	}
	alpha := chartTween(gtx, &c.detailFade, target)
	if alpha == 0 || c.details < 0 {
		return
	}
	defer paint.PushOpacity(gtx.Ops, alpha).Pop()
	sc := scheme(gtx)
	i := c.details
	from, to := c.bounds(c.from, c.to)
	x := c.gutter + int(chartX(i, from, to, size.X-c.gutter-c.rightGutter))
	if x < c.gutter || x > size.X {
		return
	}
	paint.FillShape(gtx.Ops, sc.SurfaceVariant.OnColor.SetOpacity(.3).AsNRGBA(), clip.Rect(image.Rect(x, 0, x+max(1, gtx.Dp(1)), size.Y)).Op())
	if c.kind != chartBars && c.kind != chartShares {
		r := gtx.Dp(5)
		for j, line := range c.data.Lines {
			if line.Y[i] < 0 || !c.lines[j].on {
				continue
			}
			s := c.scale
			if c.kind == chartDual && j == 1 {
				s = c.right
			}
			y := int(s.y(float64(line.Y[i]), size.Y, gtx.Dp(12)))
			for _, radius := range []int{r, r - gtx.Dp(2)} {
				col := line.Color
				if radius != r {
					col = sc.Surface.Color.AsNRGBA()
				}
				paint.FillShape(gtx.Ops, col, clip.Ellipse(image.Rect(x-radius, y-radius, x+radius, y+radius)).Op(gtx.Ops))
			}
		}
	}
	var total float64
	if c.kind == chartShares {
		for j, line := range c.data.Lines {
			if c.lines[j].on {
				total += float64(max(0, line.Y[i]))
			}
		}
	}
	width := min(size.X-gtx.Dp(8), gtx.Dp(198))
	if size.X < gtx.Dp(410) {
		width = min(width, max(gtx.Dp(140), size.X/2-gtx.Dp(16)))
	}
	if width < gtx.Dp(40) {
		return
	}
	gtx.Constraints = layout.Constraints{Max: image.Pt(width, size.Y-gtx.Dp(12))}
	gtx.Constraints.Min.X = width
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			date := c.date(l, i, true)
			if !c.canZoom() {
				return label(gtx, date, token.TypestyleLabelLarge, sc.Surface.OnColor, 1)
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, date, token.TypestyleLabelLarge, sc.Surface.OnColor, 2)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if c.zoomPoint >= 0 {
						return c.loader.sized(gtx, l, 16)
					}
					gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(18), gtx.Dp(18)))
					return iconChevron(gtx, sc.Surface.OnColor)
				}))
		})}
		for j, line := range c.data.Lines {
			if !c.lines[j].on || line.Y[i] < 0 {
				continue
			}
			rows = append(rows, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				col := chartTextColor(gtx, token.MatColor(line.Color))
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, line.Name, token.TypestyleBodySmall, col, 1)
					}),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						value := strconv.FormatInt(line.Y[i], 10)
						if total > 0 {
							value = fmt.Sprintf("%.0f%%  %s", 100*float64(line.Y[i])/total, value)
						}
						return label(gtx, value, token.TypestyleLabelLarge, col, 1)
					}))
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
	call := macro.Stop()
	left := x - gtx.Dp(12) - width
	if left < gtx.Dp(4) {
		left = min(x+gtx.Dp(12), size.X-width-gtx.Dp(4))
	}
	defer op.Offset(image.Pt(left, gtx.Dp(6))).Push(gtx.Ops).Pop()
	rect := image.Rectangle{Max: dims.Size}
	radius := gtx.Dp(10)
	drawShadow(gtx, rect, radius, menuShadow)
	background := dialogSurface(gtx)
	if c.canZoom() {
		style := surfaceStyle{radius: radius, background: background, content: sc.Primary.Color, button: l.Format("stats.zoom", map[string]string{"date": c.date(l, i, true)})}
		c.detailButton.Layout(gtx, dims.Size, style, func(gtx layout.Context) layout.Dimensions { call.Add(gtx.Ops); return dims })
		return
	}
	fillRounded(gtx, background, dims.Size, radius)
	defer clip.UniformRRect(rect, radius).Push(gtx.Ops).Pop()

	call.Add(gtx.Ops)
}
