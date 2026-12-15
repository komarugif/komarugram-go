// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"time"

	"gio-mw/token"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The gift's dialog of a profile the account manages shows, hides and
// pins the gift, as Telegram Desktop's box of a saved gift: under its
// table, whether the profile shows it, with the link that changes that,
// and, of a unique gift shown there, the button that pins it to the top
// of the profile or unpins it.

// updateManage takes what the calls of the dialog did and its links'
// clicks, which start them.
func (d *giftDialog) updateManage(gtx layout.Context, page *chatPage) {
	if d.manage == nil || d.message.Gift == nil {
		return
	}
	select {
	case r := <-d.done:
		d.done = nil
		if r.err != nil {
			d.modal.Toast(mediaErrorText(r.err))
			break
		}
		g := r.gift
		d.message.Gift = &g
		if r.pinChanged && g.PinnedToTop {
			d.modal.Toast(d.pinnedText)
		}
		d.manage.changed(g, r.pinned, r.pinChanged)
	default:
	}
	if d.done != nil {
		return
	}
	g := *d.message.Gift
	if d.toggleShow.Clicked(gtx) {
		show := g.Unsaved
		d.start(page, func(ctx context.Context, store model.GiftManager) giftDone {
			err := store.ShowGift(ctx, d.manage.chat, g, show)
			next := g
			next.Unsaved = !show
			// A gift hidden leaves the top of the profile with it.
			pinChanged := !show && g.PinnedToTop
			next.PinnedToTop = next.PinnedToTop && show
			return giftDone{gift: next, pinChanged: pinChanged, err: err}
		})
	}
	if d.togglePin.Clicked(gtx) && g.CanPin() {
		pin := !g.PinnedToTop
		d.start(page, func(ctx context.Context, store model.GiftManager) giftDone {
			pinned, err := store.PinGift(ctx, d.manage.chat, g, pin)
			next := g
			next.PinnedToTop = pin
			return giftDone{gift: next, pinned: pinned, pinChanged: true, err: err}
		})
	}
}

// start runs call off the frame, its result for updateManage.
func (d *giftDialog) start(page *chatPage, call func(context.Context, model.GiftManager) giftDone) {
	done := make(chan giftDone, 1)
	d.done = done
	store, invalidate := d.manage.store, page.invalidate
	go func() {
		defer crash.Recover("gift", func(e *crash.Panic) { done <- giftDone{err: e} })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		done <- call(ctx, store)
		invalidate()
	}()
}

// layoutManage draws whether the profile shows the gift, with the link
// that shows or hides it, that only its owner sees a hidden sender, and
// the button that pins a unique gift shown.
func (d *giftDialog) layoutManage(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	g := d.message.Gift
	sc := scheme(gtx)
	d.pinnedText = l.T("gift.pinned")
	if d.done != nil {
		gtx = gtx.Disabled()
	}
	hint, link := "gift.visible_hint", "gift.hide"
	switch {
	case g.Unsaved && g.Unique:
		hint, link = "gift.hidden_unique", "gift.show"
	case g.Unsaved:
		hint, link = "gift.hidden_hint", "gift.show"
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
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &d.toggleShow, l.T(link))
			})
		}),
	}
	// As Telegram Desktop adds it to the hint, of a gift not unique.
	if g.SenderHidden && g.SenderID != 0 && !g.Unique {
		rows = append(rows, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centeredLabel(gtx, l.T(anonymous), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
		}))
	}
	if g.CanPin() {
		text := "gift.pin"
		if g.PinnedToTop {
			text = "gift.unpin"
		}
		rows = append(rows, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &d.togglePin, l.T(text))
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}
