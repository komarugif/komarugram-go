// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type chartKind uint8

const (
	chartLines chartKind = iota
	chartDual
	chartSteps
	chartBars
	chartShares
)

// A chart belongs to one immutable dataset. Its fractional endpoints are
// indices, so dragging the window by one pixel moves even a short series.
type chart struct {
	data                   *model.Chart
	kind                   chartKind
	right                  chartScale
	rightHigh              wdk.FloatTween
	rightGutter            int
	title                  string
	height                 heightTransition
	lines                  []chartToggle
	from, to               float64
	field, bar             chartDrag
	selected               int
	details                int
	detailFade             wdk.FloatTween
	detailButton, zoomOut  surface
	zoomable, zoomed       bool
	zoomPoint              int
	child                  *chart
	zoomFade               wdk.FloatTween
	zoomDay                string
	pie                    *chartPie
	loader                 loadingIndicator
	low, high              wdk.FloatTween
	scale                  chartScale
	gutter                 int
	dateStep, previousStep int
	dateFade               wdk.FloatTween
	plot, mini, dates      chartCache
}

type chartToggle struct {
	button     surface
	on         bool
	visibility wdk.FloatTween
	alpha      float32
	shake      time.Time
}

type chartDrag struct {
	drag             gesture.Drag
	hover            int
	edge             int
	origin, from, to float64
	moved            bool
}

func newChart(data *model.Chart, title string) *chart {
	n := len(data.X) - 1
	c := &chart{data: data, title: title, zoomPoint: -1, selected: -1, details: -1, lines: make([]chartToggle, len(data.Lines))}
	c.from, c.to = float64(data.From), float64(data.To)
	if data.NoRange || data.From < 0 || data.To > n || data.From >= data.To {
		c.from, c.to = 0, float64(n)
	}
	anyOn := false
	for i, l := range data.Lines {
		c.lines[i].on = !l.Hidden
		anyOn = anyOn || !l.Hidden
	}
	if !anyOn && len(c.lines) > 0 {
		c.lines[0].on = true
	}
	return c
}

func chartTween(gtx layout.Context, t *wdk.FloatTween, target float32) float32 {
	t.Duration = token.DurationMedium2
	return t.AnimateFor(gtx, wdk.AnimationHeight, target)
}

func (c *chart) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if c.zoomOut.Clicked(gtx) {
		c.zoomed = false
	}
	if c.detailButton.Clicked(gtx) && c.canZoom() && !c.zoomed && c.zoomPoint < 0 {
		if c.kind == chartShares {
			c.openPie()
		} else {
			c.zoomPoint = c.selected
		}
	}
	target := float32(0)
	if c.zoomed {
		target = 1
	}
	c.zoomFade.Duration = token.DurationMedium2
	a := c.zoomFade.AnimateFor(gtx, wdk.AnimationSection, target)
	if a == 0 {
		if !c.zoomed {
			c.child = nil
		}
		return c.content(gtx, l, nil)
	}
	if a < 1 {
		opacity := paint.PushOpacity(gtx.Ops, 1-a)
		c.content(gtx.Disabled(), l, nil)
		opacity.Pop()
		defer paint.PushOpacity(gtx.Ops, a).Pop()
	}
	return c.child.content(gtx, l, &c.zoomOut)
}

func (c *chart) canZoom() bool {
	if c.selected < 0 || !c.zoomable {
		return false
	}
	for i, line := range c.data.Lines {
		if c.lines[i].on && line.Y[c.selected] > 0 {
			return true
		}
	}
	return false
}

func (c *chart) content(gtx layout.Context, l localization.Catalog, out *surface) layout.Dimensions {
	w := gtx.Constraints.Max.X
	if w <= 0 || len(c.data.X) == 0 || len(c.lines) == 0 {
		return layout.Dimensions{}
	}
	gtx.Constraints.Min = image.Point{}
	c.update(gtx, w)
	title := l.T(c.title)
	dates := c.rangeText(l)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if out == nil {
				return statsHeading(gtx, title, dates)
			}
			if c.zoomDay != "" {
				dates = c.zoomDay
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return statsHeading(gtx, title, dates) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, out, l.T("stats.zoom_out")) }))
		}),
		vspace(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(w, gtx.Dp(200))
			area := clip.Rect{Max: size}.Push(gtx.Ops)
			semantic.DescriptionOp(title + " " + dates).Add(gtx.Ops)
			if c.pie != nil {
				c.drawPie(gtx, size)
				area.Pop()
				c.drawPieLabel(gtx, size)
				return layout.Dimensions{Size: image.Pt(w, size.Y+gtx.Dp(21))}
			}
			c.field.drag.Add(gtx.Ops)
			pointer.CursorCrosshair.Add(gtx.Ops)
			c.drawPlot(gtx, size)
			area.Pop()
			c.drawDetails(gtx, size, l)
			c.drawDates(gtx, size, l)
			return layout.Dimensions{Size: image.Pt(w, size.Y+gtx.Dp(21))}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if c.data.NoRange || len(c.data.X) < 2 {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: 11}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(w, gtx.Dp(42))
				c.drawBar(gtx, size)
				return layout.Dimensions{Size: size}
			})
		}),
		layout.Rigid(c.toggles))
}

func (c *chart) update(gtx layout.Context, w int) {
	on := 0
	for i := range c.lines {
		if c.lines[i].on {
			on++
		}
	}
	for i := range c.lines {
		line := &c.lines[i]
		if line.button.Clicked(gtx) {
			switch {
			case !line.on:
				line.on = true
				on++
			case on > 1:
				line.on = false
				on--
			case wdk.AnimationEnabled(gtx, wdk.AnimationHeight):
				line.shake = gtx.Now
			}
		}
		target := float32(0)
		if line.on {
			target = 1
		}
		line.alpha = chartTween(gtx, &line.visibility, target)
	}
	c.dragRange(gtx, w)
	// A dragged edge may land a fraction of a floating-point unit
	// beyond the final sample. Keep the enclosing indices in bounds.
	c.to = min(c.to, float64(len(c.data.X)-1))
	c.from = max(0, min(c.from, c.to))
	if c.pie != nil || c.zoomPoint >= 0 {
		return
	}
	d := &c.field
	for {
		e, ok := d.drag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		x := float64(e.Position.X)
		fraction := (x - float64(c.gutter)) / float64(max(1, w-c.gutter-c.rightGutter))
		from, to := c.bounds(c.from, c.to)
		point := max(0, min(len(c.data.X)-1, int(math.Round(from+(to-from)*max(0, min(1, fraction))))))
		switch e.Kind {
		case pointer.Press:
			d.origin, d.moved = x, false
			if e.Source == pointer.Mouse {
				c.selectPoint(point)
			}
		case pointer.Drag:
			if d.moved || math.Abs(x-d.origin) > float64(gtx.Dp(4)) {
				d.moved = true
				c.selected = point
			}
		case pointer.Release:
			if !d.moved && e.Source == pointer.Touch {
				c.selectPoint(point)
			}
		}
	}

	if c.selected >= 0 {
		c.details = c.selected
	}
}

func (c *chart) selectPoint(point int) {
	if c.selected == point {
		point = -1
	}
	c.selected = point
}

func (c *chart) handleAt(gtx layout.Context, x float64, w int) int {
	left, right := c.barEdges(w)
	hit := float64(gtx.Dp(16))
	a := math.Abs(x - max(hit, float64(left+gtx.Dp(5))))
	b := math.Abs(x - min(float64(w)-hit, float64(right-gtx.Dp(5))))
	if right-left <= gtx.Dp(42) && x > float64(left+gtx.Dp(10)) && x < float64(right-gtx.Dp(10)) {
		return 0
	}
	if min(a, b) <= hit {
		if a < b {
			return -1
		}
		return 1
	}
	return 0
}

func (c *chart) barEdges(w int) (int, int) {
	if c.pie != nil {
		k := float64(w) / float64(len(c.data.X))
		return int(math.Round(c.from * k)), int(math.Round((c.to + 1) * k))
	}
	k := float64(w) / float64(max(1, len(c.data.X)-1))
	return int(math.Round(c.from * k)), int(math.Round(c.to * k))
}

func (c *chart) dragRange(gtx layout.Context, w int) {
	if c.data.NoRange || len(c.data.X) < 2 {
		return
	}
	d := &c.bar
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &d.drag, Kinds: pointer.Move | pointer.Enter | pointer.Leave})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			d.hover = c.handleAt(gtx, float64(e.Position.X), w)
			if e.Kind == pointer.Leave {
				d.hover = 0
			}
		}
	}
	last := float64(len(c.data.X) - 1)
	k := last / float64(w)
	span := min(last, max(1, float64(gtx.Dp(25))*k))
	if c.pie != nil {
		span = 0
		k = (last + 1) / float64(w)
	}
	for {
		e, ok := d.drag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		x := float64(e.Position.X)
		switch e.Kind {
		case pointer.Press:
			d.origin, d.from, d.to, d.moved = x, c.from, c.to, false
			d.edge = c.handleAt(gtx, x, w)
		case pointer.Drag:
			if !d.moved && math.Abs(x-d.origin) < float64(gtx.Dp(3)) {
				continue
			}
			d.moved = true
			c.selected = -1
			dx := (x - d.origin) * k
			switch d.edge {
			case -1:
				c.from = max(0, min(d.to-span, d.from+dx))
			case 1:
				c.to = min(last, max(d.from+span, d.to+dx))
			default:
				dx = max(-d.from, min(last-d.to, dx))
				c.from, c.to = d.from+dx, d.to+dx
			}
		case pointer.Release:
			_, right := c.barEdges(w)
			if !d.moved && d.edge == 0 && (x*k < c.from || x > float64(right)) {
				length := c.to - c.from
				center := x * k
				if c.pie != nil {
					center -= .5
				}
				c.from = max(0, min(last-length, center-length/2))
				c.to = c.from + length
				c.selected = -1
			}
		}
	}
}

func (c *chart) toggles(gtx layout.Context) layout.Dimensions {
	if len(c.lines) < 2 {
		return layout.Dimensions{}
	}
	w, gap := gtx.Constraints.Max.X, gtx.Dp(8)
	x, y, h := 0, gtx.Dp(12), 0
	for i := range c.lines {
		macro := op.Record(gtx.Ops)
		dims := c.lines[i].chip(gtx, c.data.Lines[i])
		call := macro.Stop()
		if x > 0 && x+dims.Size.X > w {
			x = 0
			y += h + gap
			h = 0
		}
		at := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		at.Pop()
		x += dims.Size.X + gap
		h = max(h, dims.Size.Y)
	}
	return layout.Dimensions{Size: image.Pt(w, y+h)}
}

func (v *chartToggle) chip(gtx layout.Context, line model.ChartLine) layout.Dimensions {
	col := token.MatColor(line.Color)
	fg, bg := chartTextColor(gtx, col), token.MatColor{}
	if v.on {
		bg = col
		fg = token.NewMatColorFromHexRGB(0xffffff)
		if token.Brightness(bg) > 156 {
			fg = token.NewMatColorFromHexRGB(0x102030)
		}
	}
	if !v.shake.IsZero() {
		t := float64(gtx.Now.Sub(v.shake)) / float64(token.DurationMedium2)
		if t < 1 && wdk.AnimationEnabled(gtx, wdk.AnimationHeight) {
			dx := gtx.Dp(unit.Dp(4 * math.Sin(t*math.Pi*6) * (1 - t)))
			defer op.Offset(image.Pt(dx, 0)).Push(gtx.Ops).Pop()
			gtx.Execute(op.InvalidateCmd{})
		} else {
			v.shake = time.Time{}
		}
	}
	macro := op.Record(gtx.Ops)
	inset := layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}
	if !v.on {
		// Center the name in the same space so other buttons stay put.
		inset.Left, inset.Right = 22, 23
	}
	dims := inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				s := image.Pt(gtx.Dp(16), gtx.Dp(16))
				if !v.on {
					return layout.Dimensions{}
				}
				gtx.Constraints = layout.Exact(s)
				iconCheck(gtx, fg)
				return layout.Dimensions{Size: s}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if v.on {
					return layout.Spacer{Width: 5}.Layout(gtx)
				}
				return layout.Dimensions{}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, line.Name, token.TypestyleLabelLarge, fg, 1)
			}))
	})
	call := macro.Stop()
	style := surfaceStyle{radius: dims.Size.Y / 2, background: bg, content: fg, button: line.Name, role: semantic.CheckBox, checkable: true, selected: v.on}
	return v.button.Layout(gtx, dims.Size, style, func(gtx layout.Context) layout.Dimensions {
		if !v.on {
			stroke(gtx, image.Rectangle{Max: dims.Size}.Inset(1), style.radius, gtx.Dp(1), line.Color)
		}
		call.Add(gtx.Ops)
		return dims
	})
}
