// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/localization"
)

// layoutUnderHeader draws a section of the settings under its header, the back
// button and the title, which stays at the top as the section scrolls, as the
// info's does (layoutInfoHeader): in a bar as high as that one, where a title
// of two lines gives its place to one line of it. view is the height of the
// page, which its list scrolls in.
//
// The header is a part of what scrolls, moved down by as much as it was
// scrolled, and the section is clipped under it. So the wheel turns over the
// header too, no click goes through it, and the focus comes to it first.
func (p *settingsPage) layoutUnderHeader(gtx layout.Context, view int, title string, lines int, l localization.Catalog, content layout.Widget) layout.Dimensions {
	sc := scheme(gtx)
	record := func(gtx layout.Context, w layout.Widget) (op.CallOp, image.Point) {
		macro := op.Record(gtx.Ops)
		dims := w(gtx)
		return macro.Stop(), dims.Size
	}
	width := gtx.Constraints.Max.X
	own := gtx
	own.Constraints.Min = image.Point{}
	back, backSize := record(own, func(gtx layout.Context) layout.Dimensions {
		return p.back.LayoutIconOnly(gtx, l.T("settings.back"), iconBack)
	})
	titleX := backSize.X + gtx.Dp(backButtonGap)
	own.Constraints.Max.X = max(0, width-titleX)
	heading := func(lines int) (op.CallOp, image.Point) {
		return record(own, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, title, token.TypestyleHeadlineSmall, sc.Surface.OnColor, lines)
		})
	}
	large, largeSize := heading(lines)
	small, smallSize := large, largeSize
	if lines > 1 {
		small, smallSize = heading(1)
	}
	height := max(backSize.Y, largeSize.Y)
	top := height + gtx.Dp(16)
	body, bodySize := record(gtx, content)

	// The list keeps within its ends only after this: what is past them is
	// not scrolled.
	margin, bar := gtx.Dp(scrollPageMargin), gtx.Dp(infoHeaderHeight)
	scrolled := max(0, min(p.list.Position.Offset, top+bodySize.Y+2*margin-view))
	pageTop := scrolled - margin
	place := func(call op.CallOp, x, y int, opacity float32) {
		if opacity <= 0 {
			return
		}
		defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
		if opacity < 1 {
			defer paint.PushOpacity(gtx.Ops, opacity).Pop()
		}
		call.Add(gtx.Ops)
	}
	// pinned is where a part of the header high is: in its place until it
	// comes to the middle of the bar.
	pinned := func(high int) int { return max((height-high)/2, pageTop+(bar-high)/2) }
	place(back, 0, pinned(backSize.Y), 1)
	if largeSize.Y == smallSize.Y {
		place(large, titleX, pinned(largeSize.Y), 1)
	} else {
		// Two lines go up with the page, and one comes in once they have faded.
		way := float32(scrolled) / float32(max(1, margin+height/2-bar/2))
		place(large, titleX, (height-largeSize.Y)/2, 1-min(1, way/.7))
		place(small, titleX, pinned(smallSize.Y), max(0, min(1, (way-.7)/.3)))
	}

	const far = 1 << 20
	area := clip.Rect(image.Rect(-far, max(-far, pageTop+bar), far, far)).Push(gtx.Ops)
	offset(gtx, image.Pt(0, top), func(layout.Context) layout.Dimensions {
		body.Add(gtx.Ops)
		return layout.Dimensions{Size: bodySize}
	})
	area.Pop()
	return layout.Dimensions{Size: image.Pt(width, top+bodySize.Y)}
}
