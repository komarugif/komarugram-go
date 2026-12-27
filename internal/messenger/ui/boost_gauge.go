// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strconv"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The gauge of a chat's level: a bar between two levels, and over it a bubble
// with the number of boosts, which points at how much of the way is done.
const (
	boostBarHeight    = 32
	boostBubbleHeight = 36
	boostBubbleTail   = 6
	boostGaugeGap     = 6
	boostFillDuration = token.DurationLong4
)

type boostGauge struct {
	fill  wdk.FloatTween
	level int
	begun bool
}

// boostShare is how much of the bar is filled. The label of each level keeps
// its room: the first boost of many fills all of the left one, and the last
// one missing leaves all of the right.
func boostShare(c model.BoostCounters, width, left, right int) float32 {
	count, at := c.Next-c.This, c.Boosts-c.This
	switch {
	case at <= 0 || count <= 0:
		return 0
	case at >= count:
		return 1
	case count == 2:
		return .5
	}
	average := float32(width) / float32(count)
	first, last := max(average, float32(left)), max(average, float32(right))
	rest := max(0, float32(width)-first-last) / float32(count-2)
	return min(1, (first+float32(at-1)*rest)/float32(width))
}

// layout draws the gauge of c; entered says that what it is in has stopped
// moving, and the bar may fill.
func (g *boostGauge) layout(gtx layout.Context, l localization.Catalog, c model.BoostCounters, entered bool) layout.Dimensions {
	sc := scheme(gtx)
	c = c.Shown()
	width := gtx.Constraints.Max.X
	bar := image.Pt(width, gtx.Dp(boostBarHeight))
	pad := gtx.Dp(12)
	names := [2]string{l.Count("boost.level", c.Level, nil), l.Count("boost.level", c.Level+1, nil)}
	var sizes [2]image.Point
	for i, name := range names {
		sizes[i] = measureLabel(gtx, name, token.TypestyleLabelLarge)
	}
	if !g.begun || g.level != c.Level {
		// Another level fills from its beginning.
		g.fill = wdk.FloatTween{Duration: boostFillDuration, Easing: &token.EasingEmphasizedDecelerate}
		g.fill.AnimateFor(gtx, wdk.AnimationProgress, 0)
		g.begun, g.level = true, c.Level
	}
	target := float32(0)
	if entered || !wdk.AnimationEnabled(gtx, wdk.AnimationProgress) {
		target = boostShare(c, width, sizes[0].X+2*pad, sizes[1].X+2*pad)
	}
	share := g.fill.AnimateFor(gtx, wdk.AnimationProgress, target)
	at := int(share*float32(width) + .5)

	bubble := g.bubble(gtx, strconv.Itoa(c.Boosts), at, width)
	top := bubble.Y + gtx.Dp(boostGaugeGap)
	offset(gtx, image.Pt(0, top), func(gtx layout.Context) layout.Dimensions {
		radius := bar.Y / 2
		defer clip.UniformRRect(image.Rectangle{Max: bar}, radius).Push(gtx.Ops).Pop()
		labels := func(col token.MatColor) {
			for i, name := range names {
				x := pad
				if i == 1 {
					x = width - pad - sizes[1].X
				}
				offset(gtx, image.Pt(x, (bar.Y-sizes[i].Y)/2), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					return label(gtx, name, token.TypestyleLabelLarge, col, 1)
				})
			}
		}
		fillRect(gtx, sc.SecondaryContainer.Color, bar)
		labels(sc.SecondaryContainer.OnColor)
		// The names are of the other color over what is filled.
		defer clip.Rect{Max: image.Pt(at, bar.Y)}.Push(gtx.Ops).Pop()
		fillRect(gtx, sc.Primary.Color, bar)
		labels(sc.Primary.OnColor)
		return layout.Dimensions{Size: bar}
	})
	return layout.Dimensions{Size: image.Pt(width, top+bar.Y)}
}

// bubble draws the number of boosts over at, as near to it as the width lets.
func (g *boostGauge) bubble(gtx layout.Context, count string, at, width int) image.Point {
	sc := scheme(gtx)
	icon, pad, gap := gtx.Dp(20), gtx.Dp(12), gtx.Dp(2)
	text := measureLabel(gtx, count, token.TypestyleTitleMedium)
	size := image.Pt(icon+gap+text.X+2*pad, gtx.Dp(boostBubbleHeight))
	tail := gtx.Dp(boostBubbleTail)
	x := min(max(at-size.X/2, 0), max(0, width-size.X))
	defer op.Offset(image.Pt(x, 0)).Push(gtx.Ops).Pop()
	fillRounded(gtx, sc.Primary.Color, size, size.Y/2)
	// The tail keeps to the flat part of the bubble's bottom.
	tip := float32(min(max(at-x, size.Y/2), size.X-size.Y/2))
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(f32.Pt(tip-float32(tail), float32(size.Y)-1))
	path.LineTo(f32.Pt(tip+float32(tail), float32(size.Y)-1))
	path.LineTo(f32.Pt(tip, float32(size.Y+tail)))
	path.Close()
	paint.FillShape(gtx.Ops, sc.Primary.Color.AsNRGBA(), clip.Outline{Path: path.End()}.Op())
	offset(gtx, image.Pt(pad, (size.Y-icon)/2), func(gtx layout.Context) layout.Dimensions {
		return exact(gtx, image.Pt(icon, icon), func(gtx layout.Context) layout.Dimensions { return iconBoost(gtx, sc.Primary.OnColor) })
	})
	offset(gtx, image.Pt(pad+icon+gap, (size.Y-text.Y)/2), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return label(gtx, count, token.TypestyleTitleMedium, sc.Primary.OnColor, 1)
	})
	return image.Pt(size.X, size.Y+tail)
}
