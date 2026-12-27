// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"math"
	"strconv"

	"gio-mw/token"
	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/model"
)

type chartPie struct {
	point  f32.Point
	active bool
	picked int
	// sum is what the slice picked comes to.
	sum float64
}

func (c *chart) openPie() {
	n := min(9, len(c.data.X))
	first := max(0, min(c.selected-n/2, len(c.data.X)-n))
	data := &model.Chart{X: c.data.X[first : first+n], Lines: make([]model.ChartLine, len(c.lines))}
	for i, line := range c.data.Lines {
		line.Y = line.Y[first : first+n]
		line.Hidden = !c.lines[i].on
		data.Lines[i] = line
	}
	child := newChart(data, c.title)
	child.from = float64(c.selected - first)
	child.to = child.from
	child.kind, child.pie = chartShares, &chartPie{picked: -1}
	c.child, c.zoomed = child, true
}

// Give rounding residue to the largest slice. With many tiny slices
// their rounded sum can exceed 100 even without the largest.
func piePercent(values []float64) ([]int, float64) {
	result := make([]int, len(values))
	sum := 0.0
	largest := 0
	for i, v := range values {
		sum += v
		if v > values[largest] {
			largest = i
		}
	}
	if sum <= 0 {
		return result, 0
	}
	left := 100
	for i, v := range values {
		result[i] = int(math.Round(100 * v / sum))
		left -= result[i]
	}
	result[largest] += left
	if result[largest] < 0 {
		deficit := -result[largest]
		result[largest] = 0
		for i, v := range result {
			take := min(deficit, v)
			result[i] -= take
			deficit -= take
		}
	}
	return result, sum
}

func (c *chart) drawPie(gtx layout.Context, size image.Point) {
	p := c.pie
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: p, Kinds: pointer.Enter | pointer.Move | pointer.Leave | pointer.Press | pointer.Drag | pointer.Cancel})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			p.active = e.Kind != pointer.Leave && e.Kind != pointer.Cancel
			p.point = e.Position
		}
	}
	event.Op(gtx.Ops, p)
	from, to := int(math.Round(c.from)), int(math.Round(c.to))
	values := make([]float64, len(c.lines))
	for i, line := range c.data.Lines {
		for _, y := range line.Y[from : to+1] {
			values[i] += float64(max(0, y)) * float64(c.lines[i].alpha)
		}
	}
	perc, total := piePercent(values)
	p.picked = -1
	if total == 0 {
		return
	}
	x, y := float64(size.X)/2, float64(size.Y)/2
	lift := float64(gtx.Dp(8))
	radius := min(x, y) - lift
	dx, dy := float64(p.point.X)-x, float64(p.point.Y)-y
	angle := math.Atan2(dy, dx)
	start := -math.Pi / 2
	if angle < start {
		angle += 2 * math.Pi
	}
	for i, v := range values {
		if v <= 0 {
			continue
		}
		sweep := 2 * math.Pi * v / total
		mid := start + sweep/2
		shift := 0.0
		if p.active && math.Hypot(dx, dy) <= radius+lift && angle >= start && angle < start+sweep {
			p.picked, p.sum = i, v
			if v < total {
				shift = lift
			}
		}
		cx, cy := x+shift*math.Cos(mid), y+shift*math.Sin(mid)
		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(f32.Pt(float32(cx), float32(cy)))
		steps := max(2, int(math.Ceil(sweep*24)))
		for j := 0; j <= steps; j++ {
			a := start + sweep*float64(j)/float64(steps)
			path.LineTo(f32.Pt(float32(cx+radius*math.Cos(a)), float32(cy+radius*math.Sin(a))))
		}
		path.Close()
		col := c.data.Lines[i].Color
		paint.FillShape(gtx.Ops, col, clip.Outline{Path: path.End()}.Op())
		if perc[i] >= 4 {
			fg := token.NewMatColorFromHexRGB(0xffffff)
			if token.Brightness(token.MatColor(col)) > 156 {
				fg = token.NewMatColorFromHexRGB(0x102030)
			}
			txt := strconv.Itoa(perc[i]) + "%"
			dims := measureLabel(gtx, txt, token.TypestyleLabelMedium)
			r := radius * .65
			if v == total {
				r = 0
			}
			at := op.Offset(image.Pt(int(cx+r*math.Cos(mid))-dims.X/2, int(cy+r*math.Sin(mid))-dims.Y/2)).Push(gtx.Ops)
			label(gtx, txt, token.TypestyleLabelMedium, fg, 1)
			at.Pop()
		}
		start += sweep
	}
}

// drawPieLabel names the slice under the pointer, away from it. It is over
// the pie's area, not in it, which would cut its shadow.
func (c *chart) drawPieLabel(gtx layout.Context, size image.Point) {
	p := c.pie
	if i := p.picked; i >= 0 {
		txt := fmt.Sprintf("%s · %.0f", c.data.Lines[i].Name, p.sum)
		width := min(size.X, measureLabel(gtx, txt, token.TypestyleLabelLarge).X+gtx.Dp(20))
		at := image.Pt(0, 0)
		if p.point.X < float32(size.X)/2 {
			at.X = size.X - width
		}
		defer op.Offset(at).Push(gtx.Ops).Pop()
		sc := scheme(gtx)
		box := image.Pt(width, gtx.Dp(34))
		drawShadow(gtx, image.Rectangle{Max: box}, gtx.Dp(10), menuShadow)
		fillRounded(gtx, dialogSurface(gtx), box, gtx.Dp(10))
		gtx.Constraints = layout.Exact(box)
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, txt, token.TypestyleLabelLarge, sc.Surface.OnColor, 1)
		})
	}
}
