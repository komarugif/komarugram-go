// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strconv"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// textButton draws a flat button of txt, which a surface makes react.
func textButton(gtx layout.Context, s *surface, txt string) layout.Dimensions {
	return textButtonColor(gtx, s, txt, scheme(gtx).Primary.Color)
}

func textButtonColor(gtx layout.Context, s *surface, txt string, col token.MatColor) layout.Dimensions {
	return textIconButton(gtx, s, txt, col, nil)
}

func textIconButton(gtx layout.Context, s *surface, txt string, col token.MatColor, icon wdk.IconWidget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 7, Bottom: 7, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		caption := func(gtx layout.Context) layout.Dimensions { return label(gtx, txt, token.TypestyleLabelLarge, col, 1) }
		if icon == nil {
			return caption(gtx)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				px := gtx.Dp(18)
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return icon(gtx, col) })
			}),
			layout.Rigid(layout.Spacer{Width: 6}.Layout), layout.Rigid(caption))
	})
	call := macro.Stop()
	style := surfaceStyle{radius: gtx.Dp(8), background: col.SetOpacity(0), content: col, button: txt}
	s.Layout(gtx, dims.Size, style, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
	return dims
}

// filledButton draws a button of txt across the width, in the primary
// color.
func filledButton(gtx layout.Context, s *surface, txt string) layout.Dimensions {
	return filledCaptionButton(gtx, s, txt, 0, func(gtx layout.Context) layout.Dimensions {
		return label(gtx, txt, token.TypestyleLabelLarge, scheme(gtx).Primary.OnColor, 1)
	})
}

func filledCaptionButton(gtx layout.Context, s *surface, txt string, count int, caption layout.Widget) layout.Dimensions {
	return captionButton(gtx, s, txt, count, scheme(gtx).Primary, caption)
}

func captionButton(gtx layout.Context, s *surface, txt string, count int, colors token.MatColorSet, caption layout.Widget) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(40))
	style := surfaceStyle{radius: size.Y / 2, background: colors.Color, content: colors.OnColor, button: txt}
	return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {

			if count == 0 {
				return caption(gtx)
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(caption), layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: drawBadge(gtx, image.Point{}, count, colors.OnColor, colors.Color)}
				}),
			)
		})
	})
}

// tonalButton draws a tonal button of txt followed by count, as the actions
// over selected messages have; a count of 0 is left out.
func tonalButton(gtx layout.Context, s *surface, txt string, count int) layout.Dimensions {
	sc := scheme(gtx)
	col := sc.SecondaryContainer.OnColor
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 8, Bottom: 8, Left: 14, Right: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, txt, token.TypestyleLabelLarge, col, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if count == 0 {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					// The count is in the label's color: faded, it read at 2.7:1 on
					// the light container.
					return label(gtx, strconv.Itoa(count), token.TypestyleLabelLargeEmphasized, col, 1)
				})
			}),
		)
	})
	call := macro.Stop()
	style := surfaceStyle{radius: gtx.Dp(8), background: sc.SecondaryContainer.Color, content: col, button: txt}
	s.Layout(gtx, dims.Size, style, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
	return dims
}

// backButtonGap separates a header's back button from its title or avatar.
const backButtonGap = unit.Dp(8)

// Full-size icons and a 48 dp target match the application's navigation controls.
func navigationButton(gtx layout.Context, s *surface, icon wdk.IconWidget, title string) layout.Dimensions {
	return navigationButtonColor(gtx, s, icon, title, scheme(gtx).Surface.OnColor)
}

// navigationButtonColor is navigationButton in content, over a background
// of another color than the surface's.
func navigationButtonColor(gtx layout.Context, s *surface, icon wdk.IconWidget, title string, content token.MatColor) layout.Dimensions {
	size := image.Pt(gtx.Dp(48), gtx.Dp(48))
	gtx.Constraints = layout.Exact(size)
	style := surfaceStyle{radius: size.Y / 2, background: content.SetOpacity(0), content: content, button: title}
	return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(24), gtx.Dp(24)))
			return icon(gtx, content)
		})
	})
}
