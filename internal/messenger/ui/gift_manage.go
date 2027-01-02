// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The gifts of a profile the account manages are shown, hidden and pinned
// as Telegram Desktop's (FillUniqueGiftMenu): the menu of a gift, under
// the dots of its dialog and at a right click on it in the list, pins a
// unique gift shown to the top of the profile or unpins it, and the
// list's menu shows or hides it too (SavedStarGiftMenuType::List). The
// dialog's action shows the gift on the profile or hides it from there:
// where Telegram Desktop has a link that hides it under the table and an
// OK, the dialog has one button of both, across its width.

// giftAction is a call on a gift of a profile the account manages.
type giftAction int

const (
	giftPin giftAction = iota
	giftUnpin
	giftShow
	giftHide
	giftActions
	// giftReorder puts the gifts pinned in another order, by a drag
	// (gift_reorder.go): no item of a menu.
	giftReorder = giftActions
	// giftToStars gives the gift back for its Stars (gift_convert.go).
	giftToStars = giftActions + 1
)

// label is the action's item in a gift's menu.
func (a giftAction) label(l localization.Catalog) string {
	return l.T([giftActions]string{"gift.pin", "gift.unpin", "gift.menu_show", "gift.menu_hide"}[a])
}

func (a giftAction) icon() wdk.IconWidget {
	switch a {
	case giftShow:
		return iconVisibility
	case giftHide:
		return iconVisibilityOff
	}
	return iconPinMenu
}

// iconPinMenu is the thumbtack in a row of a menu, as large as the icons
// beside it: iconPinChat fills what it is given, the row's height there.
var iconPinMenu wdk.IconWidget = func(gtx layout.Context, color token.MatColor) layout.Dimensions {
	box, pin := gtx.Dp(24), gtx.Dp(20)
	return exact(gtx, image.Pt(box, box), func(gtx layout.Context) layout.Dimensions {
		offset(gtx, image.Pt((box-pin)/2, (box-pin)/2), func(gtx layout.Context) layout.Dimensions {
			return drawPin(gtx, pin, color)
		})
		return layout.Dimensions{Size: image.Pt(box, box)}
	})
}

// done is the toast of the action done, as Telegram Desktop's: of a
// channel's gift, the channel's text.
func (a giftAction) done(l localization.Catalog, channel bool) string {
	key := ""
	switch a {
	case giftPin:
		return l.T("gift.pinned")
	case giftShow:
		key = "gift.display_done"
	case giftHide:
		key = "gift.display_done_hide"
	default:
		return ""
	}
	if channel {
		key += "_channel"
	}
	return l.T(key)
}

// giftMenuActions are the items of the menu of g: pin or unpin a unique
// gift shown, and in the list, show or hide it.
func giftMenuActions(g model.Gift, list bool) []giftAction {
	var out []giftAction
	switch {
	case !g.CanPin():
	case g.PinnedToTop:
		out = append(out, giftUnpin)
	default:
		out = append(out, giftPin)
	}
	switch {
	case !list:
	case g.Unsaved:
		out = append(out, giftShow)
	default:
		out = append(out, giftHide)
	}
	return out
}

// giftManage shows, hides and pins the gifts of a profile the account
// manages, a call at a time.
type giftManage struct {
	store model.GiftManager
	chat  int64
	// channel tells a channel's gifts, whose texts are the channel's.
	channel bool
	// done is what the call going on does; nil while none does.
	done chan giftDone
}

// giftDone is what a call of giftManage did.
type giftDone struct {
	action     giftAction
	gift       model.Gift
	pinned     []model.Gift
	pinChanged bool
	// previous are the gifts pinned before a reorder, put back when
	// Telegram refuses it.
	previous []model.Gift
	err      error
}

// busy tells whether a call goes on.
func (m *giftManage) busy() bool { return m != nil && m.done != nil }

// do starts a on g, off the frame, unless a call goes on; invalidate asks
// for the frame that takes what it did.
func (m *giftManage) do(a giftAction, g model.Gift, invalidate func()) {
	m.start(giftDone{action: a, gift: g}, invalidate, func(ctx context.Context, store model.GiftManager) giftDone {
		return giftCall(ctx, store, m.chat, a, g)
	})
}

// reorder sends Telegram the gifts pinned in their new order, which were
// in previous before, unless a call goes on.
func (m *giftManage) reorder(pinned, previous []model.Gift, invalidate func()) {
	failed := giftDone{action: giftReorder, previous: previous}
	m.start(failed, invalidate, func(ctx context.Context, store model.GiftManager) giftDone {
		err := store.ReorderPinnedGifts(ctx, m.chat, pinned)
		return giftDone{action: giftReorder, pinned: pinned, pinChanged: true, previous: previous, err: err}
	})
}

// start runs call off the frame, unless a call goes on; failed is what a
// panic in it did.
func (m *giftManage) start(failed giftDone, invalidate func(), call func(context.Context, model.GiftManager) giftDone) {
	if m.done != nil {
		return
	}
	done := make(chan giftDone, 1)
	m.done = done
	store := m.store
	go func() {
		defer crash.Recover("gift", func(e *crash.Panic) {
			failed.err = e
			done <- failed
			invalidate()
		})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		done <- call(ctx, store)
		invalidate()
	}()
}

// giftCall asks Telegram for a on g, of the profile of chat.
func giftCall(ctx context.Context, store model.GiftManager, chat int64, a giftAction, g model.Gift) giftDone {
	next := g
	if a == giftToStars {
		next.Converted = true
		return giftDone{action: a, gift: next, err: store.ConvertGift(ctx, chat, g)}
	}
	if a == giftShow || a == giftHide {
		show := a == giftShow
		err := store.ShowGift(ctx, chat, g, show)
		next.Unsaved = !show
		// A gift hidden leaves the top of the profile with it.
		next.PinnedToTop = g.PinnedToTop && show
		return giftDone{action: a, gift: next, pinChanged: g.PinnedToTop && !show, err: err}
	}
	pin := a == giftPin
	pinned, err := store.PinGift(ctx, chat, g, pin)
	next.PinnedToTop = pin
	return giftDone{action: a, gift: next, pinned: pinned, pinChanged: true, err: err}
}

// giftManager is what shows, hides and pins g on the profile shown; nil
// where the account does not manage its gifts, as Telegram Desktop's
// canManageGifts: its own, a channel's it owns.
func (p *chatInfo) giftManager(g *model.Gift) *giftManage {
	store, ok := p.collection.(model.GiftManager)
	if !ok || g == nil || !g.CanManage() || p.own == nil && !p.profile.ManageUsernames {
		return nil
	}
	if p.giftOps == nil || p.giftOps.chat != p.chat.ID {
		p.giftOps = &giftManage{store: store, chat: p.chat.ID, channel: p.chat.Kind == model.KindChannel}
	}
	return p.giftOps
}

// updateGiftManage takes what a call on a gift did: tells it, as Telegram
// Desktop's toasts do, and puts it in the list and the dialog.
func (p *chatInfo) updateGiftManage(l localization.Catalog) {
	m := p.giftOps
	if m == nil || m.done == nil {
		return
	}
	var r giftDone
	select {
	case r = <-m.done:
	default:
		return
	}
	m.done = nil
	toast := p.modal.Toast
	if p.gift != nil {
		toast = p.gift.modal.Toast
	}
	if r.err != nil {
		if r.action == giftToStars {
			toast(giftConvertError(r.err, l))
			return
		}
		toast(mediaErrorText(r.err))
		if r.action == giftReorder && m.chat == p.chat.ID {
			// The order shown at the drop goes back to Telegram's.
			p.giftChanged(model.Gift{}, r.previous, true)
		}
		return
	}
	if m.chat != p.chat.ID {
		return
	}
	if r.action == giftToStars {
		p.giftConverted(r.gift, m.channel, l)
		return
	}
	if text := r.action.done(l, m.channel); text != "" {
		toast(text)
	}
	if d := p.gift; d != nil && d.message.Gift != nil && d.message.Gift.SameSaved(r.gift) {
		g := r.gift
		d.message.Gift = &g
	}
	if r.action == giftHide && r.pinChanged {
		// The others pinned stay so, in their order.
		for _, m := range p.messages {
			if m.Gift != nil && m.Gift.PinnedToTop && !m.Gift.SameSaved(r.gift) {
				r.pinned = append(r.pinned, *m.Gift)
			}
		}
	}
	p.giftChanged(r.gift, r.pinned, r.pinChanged)
}

// updateManage takes the click on the dialog's action, which shows the
// gift on the profile or hides it.
func (d *giftDialog) updateManage(gtx layout.Context, page *chatPage) {
	if d.manage == nil || d.message.Gift == nil || !d.toggleShow.Clicked(gtx) || d.manage.busy() {
		return
	}
	a := giftHide
	if d.message.Gift.Unsaved {
		a = giftShow
	}
	d.manage.do(a, *d.message.Gift, page.invalidate)
}

// layoutManage draws, under the table, whether the profile shows the gift,
// and that only its owner sees a hidden sender.
func (d *giftDialog) layoutManage(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	g := d.message.Gift
	sc := scheme(gtx)
	hint := "gift.visible_hint"
	switch {
	case g.Unsaved && g.Unique:
		hint = "gift.hidden_unique"
	case g.Unsaved:
		hint = "gift.hidden_hint"
	}
	anonymous := "gift.anonymous_hint"
	if d.manage.channel {
		hint, anonymous = hint+"_channel", anonymous+"_channel"
		if g.Unique && g.Unsaved {
			hint = "gift.hidden_hint_channel"
		}
	}
	rows := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centeredLabel(gtx, l.T(hint), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
		}),
	}
	// As Telegram Desktop adds it to the hint, of a gift not unique.
	if g.SenderHidden && g.SenderID != 0 && !g.Unique {
		rows = append(rows, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centeredLabel(gtx, l.T(anonymous), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// layoutAction draws the dialog's action, of a gift the account manages:
// the button that shows it on the profile, or hides it from there.
func (d *giftDialog) layoutAction(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if d.offer != nil {
		return d.offer.layout(gtx, l)
	}
	if d.manage == nil || d.message.Gift == nil {
		return layout.Dimensions{}
	}
	g := d.message.Gift
	return layout.Inset{Left: 24, Right: 24, Top: 8, Bottom: 20}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if d.manage.busy() {
			gtx = gtx.Disabled()
		}
		if g.Unsaved {
			key := "gift.show_on_page"
			if d.manage.channel {
				key = "gift.show_on_channel"
			}
			return filledButton(gtx, &d.toggleShow, l.T(key))
		}
		key := "gift.hide_from_page"
		if d.manage.channel {
			key = "gift.hide_from_channel"
		}
		// A light button, as Telegram Desktop's that undo: the primary color
		// on a tint of it, a step under the filled one that shows the gift.
		text := l.T(key)
		primary := scheme(gtx).Primary.Color
		colors := token.MatColorSet{Color: primary.SetOpacity(.12), OnColor: primary}
		return captionButton(gtx, &d.toggleShow, text, 0, colors, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleLabelLarge, colors.OnColor, 1)
		})
	})
}

// giftMenu is the menu of a gift of a profile the account manages, as
// Telegram Desktop's: under the dots of the gift's dialog, or at a right
// click on the gift in the list.
type giftMenu struct {
	menu contextMenu
	open bool
	// dialog tells the menu of the dialog's dots, over the dialog.
	dialog bool
	gift   model.Gift
	at     image.Point
	shown  []giftAction
	items  [giftActions]surface
	// press takes the presses over the window, for where the menu opens;
	// dismiss, the clicks around the open menu; panel, those on it.
	press, dismiss, panel byte
	pressAt               image.Point
}

// openGiftMenu opens the menu of g where the pointer was pressed last: of
// the dialog's dots, or of the gift in the list.
func (p *chatInfo) openGiftMenu(gtx layout.Context, g *model.Gift, dialog bool) {
	if p.giftManager(g) == nil {
		return
	}
	shown := giftMenuActions(*g, !dialog)
	if len(shown) == 0 {
		return
	}
	m := &p.giftMenu
	m.open, m.dialog, m.gift, m.at, m.shown, m.menu = true, dialog, *g, m.pressAt, shown, contextMenu{}
	gtx.Execute(op.InvalidateCmd{})
}

// giftMenuUpdate does what was chosen in the menu of a gift, and closes it
// on a click around it; call it before the dialog is laid out.
func (p *chatInfo) giftMenuUpdate(gtx layout.Context) {
	m := &p.giftMenu
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.press, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			m.pressAt = e.Position.Round()
		}
	}
	if !m.open {
		return
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.dismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State != key.Press {
			continue
		}
		m.open = false
	}
	if m.dialog && p.gift == nil || !m.dialog && p.section != model.SharedGifts {
		m.open = false
	}
	for _, a := range m.shown {
		if m.open && m.items[a].Clicked(gtx) {
			m.open = false
			if ops := p.giftManager(&m.gift); ops != nil {
				ops.do(a, m.gift, p.invalidate)
			}
			gtx.Execute(op.InvalidateCmd{})
		}
	}
}

// giftCardInput opens the menu of g at a right click or a held finger on its card, of
// size, where the account manages it; call it after drawing the card.
func (p *chatInfo) giftCardInput(gtx layout.Context, r *giftRow, g *model.Gift, size image.Point) {
	for {
		if _, ok := r.hold.Update(gtx, &r.menu); !ok {
			break
		}
		if p.gift == nil {
			p.openGiftMenu(gtx, g, false)
		}
	}
	if p.giftManager(g) == nil {
		return
	}
	// The card takes its own clicks.
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &r.menu)
}

// layoutGiftMenu draws the menu of a gift over the window, and over the
// gift's dialog, while it is open or closing, and takes the presses for
// where it opens.
func (p *chatInfo) layoutGiftMenu(gtx layout.Context, l localization.Catalog) {
	m := &p.giftMenu
	size := gtx.Constraints.Max
	func() {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &m.press)
	}()
	if !m.open && m.menu.bounds.Empty() {
		return
	}
	items := make([]infoMenuItem, 0, len(m.shown))
	for _, a := range m.shown {
		items = append(items, infoMenuItem{item: &m.items[a], icon: a.icon(), text: a.label(l)})
	}
	// Over the dialog, the blur of the page under it is not what the menu
	// covers.
	bd := p.renderer.menuBackdrop()
	if m.dialog {
		bd = nil
	}
	if p.giftOps.busy() {
		gtx = gtx.Disabled()
	}
	layoutActionMenu(gtx, &m.menu, m.open, m.at, &m.dismiss, &m.panel, items, nil, 0, bd)
}
