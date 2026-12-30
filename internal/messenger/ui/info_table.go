// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// infoRow is a row of an infoTable: what is told (label) and what it is
// (value), with a pill after it (badge: a gift's rarity), the value in the
// primary color where it is a peer or an address (accent).
type infoRow struct {
	label, value, badge string
	accent              bool
	// peer is who the value names, none for another; open, when set, takes
	// the clicks on it, drawn with its avatar by avatar.
	peer   giftPeer
	open   *surface
	avatar avatarLayout
}

// infoTableRadius is the rounding of an infoTable's corners.
const infoTableRadius = unit.Dp(10)

// infoTable draws rows of what something is, as Telegram Desktop's
// Ui::Table draws a gift's or a giveaway's: a label and a value on each
// row, in a border of rounded corners, the labels' column tinted and
// parted from the values by a line, a line between rows. It is as wide as
// the constraints let it be, and as high as its rows.
func infoTable(gtx layout.Context, rows []infoRow) layout.Dimensions {
	if len(rows) == 0 {
		return layout.Dimensions{}
	}
	sc := scheme(gtx)
	radius := gtx.Dp(infoTableRadius)
	line := max(1, gtx.Dp(1))
	border := sc.OutlineVariant.SetOpacity(.55)
	// Wide enough on a phone for a label of one long word.
	labelWidth := max(gtx.Constraints.Max.X*34/100, min(gtx.Dp(122), gtx.Constraints.Max.X*45/100))
	gtx.Constraints.Min = image.Point{}

	macro := op.Record(gtx.Ops)
	children := make([]layout.FlexChild, 0, 2*len(rows))
	for i, row := range rows {
		if i > 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(gtx.Constraints.Max.X, line)
				fillRect(gtx, border, size)
				return layout.Dimensions{Size: size}
			}))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return infoTableRow(gtx, row, labelWidth)
		}))
	}
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	content := macro.Stop()
	size := image.Pt(gtx.Constraints.Max.X, dims.Size.Y)

	shape := clip.UniformRRect(image.Rectangle{Max: size}, radius)
	inside := shape.Push(gtx.Ops)
	fillRect(gtx, sc.SurfaceContainerHigh.SetOpacity(.45), image.Pt(labelWidth, size.Y))
	offset(gtx, image.Pt(labelWidth, 0), func(gtx layout.Context) layout.Dimensions {
		fillRect(gtx, border, image.Pt(line, size.Y))
		return layout.Dimensions{}
	})
	content.Add(gtx.Ops)
	inside.Pop()
	paint.FillShape(gtx.Ops, border.AsNRGBA(), clip.Stroke{Path: shape.Path(gtx.Ops), Width: float32(line)}.Op())
	return layout.Dimensions{Size: size}
}

// infoTableRow draws a row of infoTable, its label labelWidth wide.
func infoTableRow(gtx layout.Context, row infoRow, labelWidth int) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Inset{Top: 10, Bottom: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = labelWidth, labelWidth
				return layout.Inset{Left: 14, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, row.label, token.TypestyleLabelLarge, sc.Surface.OnColor, 2)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 14, Right: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if row.open != nil {
						// Its plate reaches out of the column, for the
						// avatar to stand where the other values begin.
						return layout.Inset{Left: -4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return infoPeer(gtx, row) })
					}
					color := sc.Surface.OnColor
					if row.accent {
						color = sc.Primary.Color
					}
					if row.badge == "" {
						return label(gtx, row.value, token.TypestyleBodyMedium, color, 3)
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, row.value, token.TypestyleBodyMedium, color, 2)
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return infoBadge(gtx, row.badge)
						}),
					)
				})
			}),
		)
	})
}

// infoBadge is the pill after a value of an infoTable.
func infoBadge(gtx layout.Context, text string) layout.Dimensions {
	return coloredInfoBadge(gtx, text, scheme(gtx).Primary.Color)
}

func coloredInfoBadge(gtx layout.Context, text string, col token.MatColor) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 7, Right: 7, Top: 2, Bottom: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return label(gtx, text, token.TypestyleLabelSmall, col, 1)
	})
	call := macro.Stop()
	fillRounded(gtx, col.SetOpacity(.16), dims.Size, dims.Size.Y/2)
	call.Add(gtx.Ops)
	return dims
}
