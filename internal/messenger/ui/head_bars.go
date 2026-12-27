// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
)

// headBar is a bar of buttons that takes the place of a chat's header: it
// comes down from over it, pushing the header out, and goes back up, as
// Telegram Desktop's top bar does (TopBarWidget::countSelectedButtonsTop).
type headBar struct {
	tween wdk.FloatTween
	// chat is the one whose header it was last over: another's is there,
	// or is not, at once.
	chat  int64
	known bool
}

// shown is how much of the bar is down, 0 to 1, in the header of chat.
func (b *headBar) shown(gtx layout.Context, chat int64, open bool) float32 {
	if !b.known || b.chat != chat {
		b.known, b.chat, b.tween = true, chat, wdk.FloatTween{}
	}
	b.tween.Duration = token.DurationShort4
	return b.tween.AnimateFor(gtx, wdk.AnimationHeaderButtons, boolFloat(open))
}

// layoutHeadBar draws a bar of the header's size with shown of it down, and
// pushed lower by down of its height. One on its way out takes no input.
func layoutHeadBar(gtx layout.Context, size image.Point, shown, down float32, open bool, draw func(layout.Context)) {
	y := int(float32(size.Y)*(shown-1+down) + .5)
	// One that opens is drawn from its first frame, out of sight: a field in
	// it that is not drawn loses the keyboard.
	if shown <= 0 && !open || y >= size.Y {
		return
	}
	if !open {
		gtx = gtx.Disabled()
	}
	gtx.Constraints = layout.Exact(size)
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	defer op.Offset(image.Pt(0, y)).Push(gtx.Ops).Pop()
	draw(gtx)
}
