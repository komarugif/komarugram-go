// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"slices"
	"strconv"

	"gio-mw/wdk"

	"gioui.org/io/pointer"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
)

// The gifts pinned to the top of a profile the account manages go in
// another order by a drag, as in Telegram Desktop's list of gifts
// (InnerWidget::mouseMoveEvent): a gift pinned is taken among the pinned
// only, the others slide into their new places, and the order let go is
// sent to Telegram whole (reorderPinned, payments.toggleStarGiftsPinnedToTop),
// shown at once and put back if Telegram refuses it. The drag is the
// chips' (chipDrag), whose places are the cells of the grid: a press and a
// release without a move open the gift, as a click on it does.

// giftDrag is the drag of the gifts pinned in the grid of a profile.
type giftDrag struct {
	drag chipDrag
	// motion is where each gift pinned is drawn, sliding to its cell; cell
	// is the size of the cells, and chat the profile, it was made for.
	motion map[string]*linkMotion
	cell   image.Point
	chat   int64
}

// giftID tells a gift saved on a profile among the others, for the drag.
func giftID(g *model.Gift) string {
	return strconv.Itoa(g.MsgID) + "/" + strconv.FormatInt(g.SavedID, 10)
}

// pinnedGiftIDs are the gifts pinned, first in the list, that a drag may
// put in another order: none where the account does not manage them.
func (p *chatInfo) pinnedGiftIDs() []string {
	var ids []string
	for _, m := range p.messages {
		if m.Gift == nil || !m.Gift.PinnedToTop {
			break
		}
		if p.giftManager(m.Gift) == nil {
			return nil
		}
		ids = append(ids, giftID(m.Gift))
	}
	return ids
}

// updateGiftDrag takes the drag over the gifts pinned, whose cells are of
// size cell: a gift opened by a tap, an order let go. It returns the
// gifts pinned, in the list's order.
func (p *chatInfo) updateGiftDrag(gtx layout.Context, cell image.Point) []string {
	d := &p.giftDrag
	if d.motion == nil || d.cell != cell || d.chat != p.chat.ID {
		d.motion, d.cell, d.chat = map[string]*linkMotion{}, cell, p.chat.ID
	}
	ids := p.pinnedGiftIDs()
	// While a call on them goes on, the gifts stay where they are.
	movable := ids
	if p.gift != nil || p.giftMenu.open || p.giftOps.busy() {
		d.drag.cancel()
		movable = nil
	}
	tap, dropped := d.drag.update(gtx, movable, len(movable))
	if tap != "" && p.gift == nil {
		if i := slices.IndexFunc(p.messages, func(m model.Message) bool { return m.Gift != nil && giftID(m.Gift) == tap }); i >= 0 {
			p.openGift(p.messages[i])
		}
	}
	if dropped != nil && !slices.Equal(dropped, ids) {
		p.reorderPinnedGifts(dropped)
		ids = p.pinnedGiftIDs()
	}
	return ids
}

// shown are messages as the grid draws them: the gifts pinned, of ids, in
// the order of the drag while one is taken.
func (d *giftDrag) shown(messages []model.Message, ids []string) []model.Message {
	if d.drag.dragging == "" || len(ids) > len(messages) {
		return messages
	}
	order := d.drag.shown(ids)
	out := make([]model.Message, 0, len(messages))
	for _, id := range order {
		if i := slices.IndexFunc(messages[:len(ids)], func(m model.Message) bool { return giftID(m.Gift) == id }); i >= 0 {
			out = append(out, messages[i])
		}
	}
	if len(out) != len(ids) {
		return messages
	}
	return append(out, messages[len(ids):]...)
}

// position is where the gift pinned id is drawn, from the top of the grid,
// sliding to target, its cell.
func (d *giftDrag) position(gtx layout.Context, id string, target image.Point) image.Point {
	m := d.motion[id]
	if m == nil {
		m = new(linkMotion)
		d.motion[id] = m
	}
	x := m.x.AnimateFor(gtx, wdk.AnimationMenu, float32(target.X))
	y := m.y.AnimateFor(gtx, wdk.AnimationMenu, float32(target.Y))
	return image.Pt(int(math.Round(float64(x))), int(math.Round(float64(y))))
}

// giftDragAreas lays out where a press takes a gift pinned: its cell,
// slot(k) from the top of the grid, where the list's rows, row px high
// each, have scrolled it. The card under it takes its own clicks still:
// a right click, and those a drag does not grab.
func (p *chatInfo) giftDragAreas(gtx layout.Context, ids []string, slot func(int) image.Rectangle, row int) {
	d := &p.giftDrag
	d.drag.beginDraw()
	if len(ids) < 2 || p.gift != nil || p.giftMenu.open || p.giftOps.busy() {
		return
	}
	scrolled := image.Pt(0, p.list.Position.First*row+p.list.Position.Offset)
	view := image.Rectangle{Max: gtx.Constraints.Max}
	for k, id := range d.drag.shown(ids) {
		rect := slot(k).Sub(scrolled)
		if d.drag.dragging == "" {
			d.drag.place(id, rect)
		}
		rect = rect.Intersect(view)
		if rect.Empty() {
			continue
		}
		func() {
			defer pointer.PassOp{}.Push(gtx.Ops).Pop()
			d.drag.area(gtx, id, rect, true)
		}()
	}
}

// reorderPinnedGifts puts the gifts pinned in order, of their ids, at
// once, and asks Telegram for it.
func (p *chatInfo) reorderPinnedGifts(order []string) {
	var previous []model.Gift
	byID := map[string]model.Gift{}
	for _, m := range p.messages {
		if m.Gift == nil || !m.Gift.PinnedToTop {
			break
		}
		previous = append(previous, *m.Gift)
		byID[giftID(m.Gift)] = *m.Gift
	}
	pinned := make([]model.Gift, 0, len(order))
	for _, id := range order {
		g, ok := byID[id]
		if !ok {
			return
		}
		pinned = append(pinned, g)
	}
	if len(pinned) == 0 {
		return
	}
	ops := p.giftManager(&pinned[0])
	if ops == nil || ops.busy() {
		return
	}
	p.placeGifts(model.Gift{}, pinned, true)
	ops.reorder(pinned, previous, p.invalidate)
	p.invalidate()
}
