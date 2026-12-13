// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"

	"gio-mw/token"
	"gio-mw/widget/scroll"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
)

// speedMenu is the menu of the speed of what plays: a strip on top that
// takes any speed from 0.5 to 2 in steps of 0.05 as it is dragged, then the
// speeds most chosen, the one it plays at checked. The music player opens
// it above its speed button, the media viewer above its own; each draws
// the panel it is in, and places it.
type speedMenu struct {
	fine widget.Float
	rows map[float64]*surface
	list scroll.List
}

// speedMenuRow is how high a row of the menu is, and speedMenuWidth how
// wide the menu is.
const (
	speedMenuRow   = unit.Dp(48)
	speedMenuWidth = unit.Dp(220)
)

// size is the menu's: the strip and a row for each speed.
func (s *speedMenu) size(gtx layout.Context) image.Point {
	return image.Pt(gtx.Dp(speedMenuWidth), (1+len(musicSpeeds))*gtx.Dp(speedMenuRow))
}

// fineTempo is the speed the strip stands for at value, from 0 to 1.
func fineTempo(value float32) float64 {
	return math.Round((0.5+1.5*float64(value))*20) / 20
}

// update takes the menu's input, and returns the speed chosen: a row
// clicked, which closes the menu (done), or the strip let go of at a speed
// other than speed, which leaves it open for another try.
func (s *speedMenu) update(gtx layout.Context, speed float64) (tempo float64, chosen, done bool) {
	dragging := s.fine.Dragging()
	moved := s.fine.Update(gtx)
	if (dragging || moved) && !s.fine.Dragging() {
		if t := fineTempo(s.fine.Value); t != speed {
			tempo, chosen = t, true
		}
	}
	for _, t := range musicSpeeds {
		if b := s.rows[t]; b != nil && b.Clicked(gtx) {
			tempo, chosen, done = t, true, true
		}
	}
	return tempo, chosen, done
}

// layout draws the rows in the panel gtx.Constraints.Max, at speed.
func (s *speedMenu) layout(gtx layout.Context, speed float64) layout.Dimensions {
	sc := scheme(gtx)
	if s.rows == nil {
		s.rows = map[float64]*surface{}
		s.list.Axis = layout.Vertical
	}
	panel := gtx.Constraints.Max
	height := gtx.Dp(speedMenuRow)
	return s.list.Layout(gtx, 1+len(musicSpeeds), func(gtx layout.Context, i int) layout.Dimensions {
		size := image.Pt(panel.X, height)
		gtx.Constraints = layout.Exact(size)
		if i == 0 {
			// The strip: filled to the speed, which it shows as it is dragged.
			if !s.fine.Dragging() {
				s.fine.Value = float32((speed - 0.5) / 1.5)
			}
			fillRect(gtx, sc.PrimaryContainer.Color, image.Pt(int(float32(size.X)*s.fine.Value), size.Y))
			layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, speedText(fineTempo(s.fine.Value)), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
			})
			return s.fine.Layout(gtx, layout.Horizontal, 0)
		}
		tempo := musicSpeeds[i-1]
		b := s.rows[tempo]
		if b == nil {
			b = new(surface)
			s.rows[tempo] = b
		}
		title := speedText(tempo)
		return b.Layout(gtx, size, surfaceStyle{button: title, content: sc.Surface.OnColor}, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if tempo != speed {
							return layout.Dimensions{}
						}
						return layout.Inset{Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							d := gtx.Dp(22)
							return exact(gtx, image.Pt(d, d), func(gtx layout.Context) layout.Dimensions { return iconCheck(gtx, sc.Primary.Color) })
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.Y = 0
						return label(gtx, title, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
					}))
			})
		})
	})
}
