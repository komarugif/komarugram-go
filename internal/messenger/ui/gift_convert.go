// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"
	"time"

	"gio-mw/token"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// giftConvert gives a gift the account got back to Telegram for its Stars,
// as Telegram Desktop's ConvertStarGift: the pill beside the gift's price
// in the table of its dialog, and a dialog over that one to confirm it, as
// it cannot be undone.
type giftConvert struct {
	// manage makes the call; nil where the gift is not the account's.
	manage         *giftManage
	sell           surface
	modal          modal
	cancel, accept surface
}

// giftConvertLeft is how long the gift of m may still be converted.
func (d *giftDialog) giftConvertLeft(now time.Time) time.Duration {
	c, g := &d.convert, d.message.Gift
	if c.manage == nil || g == nil || !g.CanConvert() {
		return 0
	}
	return max(0, d.message.Date.Add(c.manage.store.ConvertPeriod()).Sub(now))
}

// offerConvert puts the pill that converts the gift beside its price, in
// fields, while it may be.
func (d *giftDialog) offerConvert(gtx layout.Context, fields []infoRow, l localization.Catalog) {
	if d.giftConvertLeft(gtx.Now) == 0 {
		return
	}
	value := l.T("gift.value")
	if i := slices.IndexFunc(fields, func(r infoRow) bool { return r.label == value }); i >= 0 {
		fields[i].badge = l.Count("gift.sell", int(d.message.Gift.ConvertStars), nil)
		fields[i].action = &d.convert.sell
	}
}

// updateConvert takes the clicks on the pill and in the dialog it opens.
func (d *giftDialog) updateConvert(gtx layout.Context, page *chatPage) {
	c := &d.convert
	left := d.giftConvertLeft(gtx.Now)
	if c.sell.Clicked(gtx) && left > 0 && !c.manage.busy() && !d.modal.closing {
		c.modal.Open()
	}
	if !c.modal.Shown() {
		return
	}
	// Before the dialog under it, for the Escape.
	c.modal.Update(gtx, false)
	accepted := c.accept.Clicked(gtx)
	if c.modal.closing {
		return
	}
	if c.cancel.Clicked(gtx) || left == 0 || accepted {
		c.modal.Close()
	}
	if accepted && left > 0 {
		c.manage.do(giftToStars, *d.message.Gift, page.invalidate)
	}
}

// layoutConvert asks whether to convert the gift, over its dialog.
func (d *giftDialog) layoutConvert(gtx layout.Context, l localization.Catalog) {
	c, g := &d.convert, d.message.Gift
	if !c.modal.Shown() || g == nil {
		return
	}
	const day = 24 * time.Hour
	days := int((d.giftConvertLeft(gtx.Now) + day - 1) / day)
	sure := l.Count("gift.convert_sure", int(g.ConvertStars), nil)
	if g.SenderName != "" && !c.manage.channel {
		sure = l.Count("gift.convert_sure_from", int(g.ConvertStars), map[string]string{"user": g.SenderName})
	}
	// An Enter held since the dialog before does not give the gift away.
	c.modal.confirmsPayment(&c.accept.click)
	c.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
		return c.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			text := func(text string, color token.MatColor) layout.FlexChild {
				return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, text, token.TypestyleBodyMedium, color, 0)
				})
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("gift.convert_title"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
				}),
				vspace(12), text(sure, sc.Surface.OnColor),
				vspace(8), text(l.T("gift.convert_caution"), sc.Surface.OnColor),
				vspace(8), text(l.Count("gift.convert_days", max(1, days), nil), sc.SurfaceVariant.OnColor),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return folderDialogActions(gtx, &c.cancel, l.T("account.cancel"), &c.accept, l.T("gift.convert"))
				}),
			)
		}, defaultCardPadding)
	})
}

// giftConvertedText tells the Stars a gift gave.
func giftConvertedText(g model.Gift, channel bool, l localization.Catalog) string {
	if channel {
		return l.Count("gift.converted_channel", int(g.ConvertStars), nil)
	}
	return l.Count("gift.history_converted", int(g.ConvertStars), nil)
}

func giftConvertError(err error, l localization.Catalog) string {
	if text := simErrorText(err, l); text != "" {
		return text
	}
	return l.Format("gift.convert_failed", map[string]string{"error": mediaErrorText(err)})
}

// giftConverted takes a gift converted out of the profile, with its dialog.
func (p *chatInfo) giftConverted(g model.Gift, channel bool, l localization.Catalog) {
	if d := p.gift; d != nil && d.message.Gift != nil && d.message.Gift.SameSaved(g) {
		d.modal.Close()
	}
	before := len(p.messages)
	p.messages = slices.DeleteFunc(p.messages, func(m model.Message) bool { return m.Gift != nil && m.Gift.SameSaved(g) })
	if n, ok := p.counts[model.SharedGifts]; ok && len(p.messages) < before {
		p.counts[model.SharedGifts] = max(0, n-1)
	}
	p.modal.Toast(giftConvertedText(g, channel, l))
	p.loadProfile()
	p.invalidate()
}

// giftManager is what converts g, a gift of the history; nil for one that
// is not the account's to convert.
func (p *chatPage) giftManager(g *model.Gift) *giftManage {
	store, ok := p.source.(model.GiftManager)
	if !ok || g == nil || !g.CanConvert() {
		return nil
	}
	if p.giftOps == nil || p.giftOps.chat != p.chat && !p.giftOps.busy() {
		p.giftOps = &giftManage{store: store, chat: p.chat}
	}
	if p.giftOps.chat != p.chat {
		// A call in the chat before goes on.
		return nil
	}
	return p.giftOps
}

// updateGiftConvert tells what became of a gift of the history converted:
// its card says so on its own, once the store has changed the message.
func (p *chatPage) updateGiftConvert(l localization.Catalog) {
	m := p.giftOps
	if !m.busy() {
		return
	}
	var r giftDone
	select {
	case r = <-m.done:
	default:
		return
	}
	m.done = nil
	d := p.gift
	if d != nil && (d.message.Gift == nil || !d.message.Gift.SameSaved(r.gift)) {
		d = nil
	}
	switch {
	case r.err != nil && d != nil:
		d.modal.Toast(giftConvertError(r.err, l))
	case r.err != nil:
		p.toast.Show(giftConvertError(r.err, l))
	default:
		if d != nil {
			d.modal.Close()
		}
		p.toast.Show(giftConvertedText(r.gift, m.channel, l))
	}
}
