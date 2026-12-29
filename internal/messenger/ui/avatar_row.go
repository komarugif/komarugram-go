// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

const (
	avatarRowSize = unit.Dp(28)
	avatarRowGap  = unit.Dp(6)
	avatarRowRing = unit.Dp(2)
)

// avatarRow is chats as small avatars in one row, each telling its title in
// a tooltip. Where they do not fit side by side they lie over one another,
// the one under the pointer over the rest.
type avatarRow struct {
	tips tooltips
	tags map[int64]*widget.Clickable
}

func (r *avatarRow) layout(gtx layout.Context, l localization.Catalog, chats []model.Chat, draw avatarLayout) layout.Dimensions {
	if len(chats) == 0 {
		return layout.Dimensions{}
	}
	if draw == nil {
		draw = avatar
	}
	if r.tags == nil {
		r.tags = map[int64]*widget.Clickable{}
	}
	d, ring := gtx.Dp(avatarRowSize), gtx.Dp(avatarRowRing)
	size := image.Pt(gtx.Constraints.Max.X, d+2*ring)
	step := d + gtx.Dp(avatarRowGap)
	if n := len(chats) - 1; n > 0 {
		step = min(step, max(1, (size.X-d-2*ring)/n))
	}
	area := gtx
	area.Constraints = layout.Exact(size)
	stack := r.tips.begin(area)
	one := func(i int) {
		c := chats[i]
		tag := r.tags[c.ID]
		if tag == nil {
			tag = new(widget.Clickable)
			r.tags[c.ID] = tag
		}
		title := recipientTitle(l, c)
		defer op.Offset(image.Pt(i*step, 0)).Push(gtx.Ops).Pop()
		if step < d+2*ring {
			// The dialog's color around it sets it off from the one under it.
			paint.FillShape(gtx.Ops, dialogSurface(gtx).AsNRGBA(), avatarShape(gtx, image.Pt(d+2*ring, d+2*ring)).Op(gtx.Ops))
		}
		defer op.Offset(image.Pt(ring, ring)).Push(gtx.Ops).Pop()
		defer clip.Rect{Max: image.Pt(d, d)}.Push(gtx.Ops).Pop()
		semantic.LabelOp(title).Add(gtx.Ops)
		r.tips.target(gtx, tag, title)
		id, kind := recipientAvatar(c)
		draw(gtx, id, kind, title, avatarRowSize)
		if isSecret(c) {
			drawSecretMark(gtx, image.Pt(d, d), dialogSurface(gtx))
		}
	}
	over := -1
	for i, c := range chats {
		if tag := r.tags[c.ID]; tag != nil && r.tips.over == (tooltipTag{tag}) {
			over = i
			continue
		}
		one(i)
	}
	if over >= 0 {
		one(over)
	}
	stack.Pop()
	// The tooltip goes under the row, over what the dialog has there.
	r.tips.size = image.Pt(size.X, 4*size.Y)
	macro := op.Record(gtx.Ops)
	r.tips.layout(gtx)
	op.Defer(gtx.Ops, macro.Stop())
	return layout.Dimensions{Size: size}
}
