// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
)

// In a window without room for the buttons beside a picture (viewerSides),
// the editor's rows do not hold what a wide window's do. There Undo and Redo go
// over the picture, as in Telegram for Android, the colors take a row of
// their own, the size fills what the tools leave, and Cancel and Done are icons.
const (
	editUndoRow  = unit.Dp(48)
	editColorRow = unit.Dp(44)
	// editSizeMax is as long as the size's track grows.
	editSizeMax = unit.Dp(200)
)

// layoutUndoRow draws Undo and Redo over the picture, in paint mode as in a
// wide window.
func (e *viewerEdit) layoutUndoRow(gtx layout.Context, tips *tooltips, l localization.Catalog) {
	if e.mode == editCrop {
		return
	}
	area := image.Rect(gtx.Dp(12), gtx.Dp(4), gtx.Constraints.Max.X, gtx.Dp(4)+gtx.Dp(editUndoRow))
	inRect(gtx, area, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return editIcon(gtx, tips, &e.undo, iconEditUndo, false, e.scene.CanUndo(), l.T("editor.tip_undo"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return editIcon(gtx, tips, &e.redo, iconEditRedo, false, e.scene.CanRedo(), l.T("editor.tip_redo"))
			}),
		)
	})
}

// layoutColorRow draws the palette in a row of its own.
func (e *viewerEdit) layoutColorRow(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if !e.toolsNow(gtx, nil, l).colors {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		swatches := make([]layout.FlexChild, len(e.colors))
		for i := range e.colors {
			swatches[i] = layout.Rigid(func(gtx layout.Context) layout.Dimensions { return e.layoutSwatch(gtx, i) })
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, swatches...)
	})
}

// layoutSizedTools draws the tools and the size after them, as long as there
// is room.
func (e *viewerEdit) layoutSizedTools(gtx layout.Context, tools []layout.Widget) layout.Dimensions {
	return layout.Inset{Left: 12, Right: 24}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(tools)+2)
		for _, w := range tools {
			children = append(children, layout.Rigid(w))
		}
		children = append(children, layout.Rigid(layout.Spacer{Width: 16}.Layout), layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return e.layoutSizeSlider(gtx, min(gtx.Constraints.Max.X, gtx.Dp(editSizeMax)))
		}))
		gtx.Constraints.Min.X = 0
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

// layoutNarrowBar is layoutBarRow for a narrow window: Cancel and Done at the
// ends, the modes and what they do between them.
func (e *viewerEdit) layoutNarrowBar(gtx layout.Context, tips *tooltips, l localization.Catalog) layout.Dimensions {
	end := func(s *surface, w wdk.IconWidget, col token.MatColor, key string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions { return editEndIcon(gtx, tips, s, w, col, l.T(key)) })
	}
	white := token.NewMatColorFromHexRGB(0xffffff)
	if e.scene == nil || e.transition.tools <= 0 {
		return layout.Inset{Left: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, end(&e.cancelEdit, iconClear, white, "editor.cancel"))
		})
	}
	icon := func(c *widget.Clickable, w wdk.IconWidget, lit bool, tip string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions { return editIcon(gtx, tips, c, w, lit, true, l.T(tip)) })
	}
	items := []layout.FlexChild{
		end(&e.cancelEdit, iconClear, white, "editor.cancel"),
		icon(&e.modeCrop, iconEditCrop, e.mode == editCrop, "editor.tip_crop"),
		icon(&e.modePaint, iconEditBrush, e.mode == editPaint, "editor.tip_paint"),
	}
	if e.mode == editCrop {
		items = append(items, icon(&e.rotate, iconEditRotate, false, "editor.tip_rotate"), icon(&e.flip, iconEditFlip, e.scene.Transform.Flip, "editor.tip_flip"))
	} else {
		items = append(items,
			icon(&e.sticker, iconEditSticker, e.stickers != nil && e.stickers.shown, "editor.tip_stickers"),
			icon(&e.addText, iconEditText, e.text.editing, "editor.tip_text"),
			icon(&e.shapesButton, iconEditShapes, e.shapesOpen, "editor.tip_shapes"),
		)
	}
	items = append(items, end(&e.done, iconCheck, token.NewMatColorFromHexRGB(0x5eb5f7), "editor.done"))
	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx, items...)
	})
}

// editEndIcon draws Cancel or Done of a narrow window, of editIcon's size.
func editEndIcon(gtx layout.Context, tips *tooltips, s *surface, icon wdk.IconWidget, col token.MatColor, tip string) layout.Dimensions {
	d := gtx.Dp(40)
	gap := gtx.Dp(2)
	size := image.Pt(d+2*gap, d)
	gtx.Constraints = layout.Exact(size)
	style := surfaceStyle{
		area: image.Rect(gap, 0, gap+d, d), radius: d / 2, content: col, button: tip, tips: tips,
		background: token.NewMatColorFromHexRGBA(0x282c346e),
	}
	return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		inner := d * 3 / 5
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(inner, inner))
			return icon(gtx, col)
		})
	})
}
