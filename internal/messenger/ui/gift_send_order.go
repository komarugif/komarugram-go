// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"strings"

	"gio-mw/token"
	"gio-mw/widget/scroll"
	"gio-mw/widget/toggle"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// giftOrderDialog sends one gift: how the receiver will see it, the words
// with it, the sender's name hidden, its upgrade paid, and a button with all
// of the price. While the payment goes on the dialog is locked, and once its
// outcome is not known it pays no more: another payment could be a second.
type giftOrderDialog struct {
	modal   modal
	list    scroll.List
	option  model.GiftOption
	message *textField
	// follow keeps message in view, which lies from messageTop to
	// messageBottom of what the list scrolls.
	follow                    fieldFollower
	messageTop, messageBottom int
	hide                      *toggle.Toggle[string]
	upgrade                   *toggle.Toggle[string]
	// row keeps the preview's card.
	row              messageRow
	close, pay, open surface
	// buy opens the page that sells Stars.
	buy surface
	// paying: the payment going on (giftSend.paid) is this dialog's.
	paying bool
	// over: the gift cannot be sent any more, as Telegram told; unknown: it
	// may have been sent.
	over, unknown bool
	// short: Telegram told that the Stars are too few.
	short bool
	// note is why the gift was not sent, over the button: a toast would lie
	// on the button in a low window, and on the new price there.
	note string
}

// giftPaid is what became of a payment.
type giftPaid struct {
	chat    model.Chat
	order   model.GiftOrder
	receipt model.GiftReceipt
	err     error
}

const giftToggleOn = "on"

// choose opens the dialog that sends o.
func (g *giftSend) choose(o model.GiftOption) {
	d := giftOrderDialog{
		option: o, message: newTextField(0, ""), list: scroll.List{List: layout.List{Axis: layout.Vertical}},
		hide:    toggle.NewToggle([]string{giftToggleOn}, nil, nil),
		upgrade: toggle.NewToggle([]string{giftToggleOn}, nil, nil),
	}
	d.message.editor.MaxLen = g.offer.MessageLimit
	d.modal.Open()
	g.order = d
}

// ordered is the gift as the dialog has it now, at the price it shows.
func (g *giftSend) ordered() model.GiftOrder {
	d := &g.order
	o := model.GiftOrder{Option: d.option, HideName: len(d.hide.GetValues()) > 0}
	if !g.offer.Taker.NoMessage {
		o.Message = model.RichText{Text: strings.TrimSpace(d.message.Text())}
	}
	taker := g.offer.Taker
	o.Upgrade = taker.ForcesUpgrade(d.option) || taker.OffersUpgrade(d.option) && len(d.upgrade.GetValues()) > 0
	o.Price = d.option.Price(o.Upgrade)
	return o
}

// orderPrice is what the gift costs as the dialog has it, 0 with no dialog.
func (g *giftSend) orderPrice() int64 {
	if !g.order.modal.Shown() {
		return 0
	}
	return g.ordered().Price
}

// tooFew tells whether the balance is known not to be enough for the gift.
func (g *giftSend) tooFew() bool {
	return g.order.short || g.offer.BalanceKnown && g.offer.Balance < g.orderPrice()
}

// send pays for the gift, off the frame, unless a payment goes on already.
// The payment has a time of its own: it does not end with the dialog.
func (g *giftSend) send(l localization.Catalog) {
	d := &g.order
	if d.paying || d.over || d.unknown {
		return
	}
	if g.paid != nil {
		d.note = l.T("gift_send.busy")
		return
	}
	d.note, d.short = "", false
	paid := make(chan giftPaid, 1)
	g.paid, d.paying = paid, true
	store, chat, order, invalidate := g.store, g.chat, g.ordered(), g.invalidate
	go func() {
		defer crash.Recover("send gift", func(e *crash.Panic) {
			// Where it panicked is not known, so neither is whether it paid.
			paid <- giftPaid{chat: chat, order: order, err: &model.GiftError{Problem: model.GiftUnknown, Err: e}}
			invalidate()
		})
		ctx, cancel := context.WithTimeout(context.Background(), giftPayTimeout)
		defer cancel()
		receipt, err := store.SendGift(ctx, chat.ID, order)
		paid <- giftPaid{chat, order, receipt, err}
		invalidate()
	}()
}

// settle takes what became of the payment: the chat with the gift, or why
// it was not sent.
func (g *giftSend) settle(r giftPaid, l localization.Catalog) {
	d := &g.order
	here := d.paying && d.modal.Shown()
	d.paying = false
	if r.err == nil {
		if here {
			d.modal.Close()
			g.modal.Close()
			g.openChat(r.chat)
		}
		g.toast(giftSentText(r, l))
		return
	}
	problem := model.GiftProblemOf(r.err)
	text := giftProblemText(problem, r.chat.Kind == model.KindChannel, l)
	if !here {
		g.toast(text)
		return
	}
	d.note = text
	reload := false
	switch problem.Problem {
	case model.GiftPriceChanged:
		if problem.Price <= 0 {
			d.over, reload = true, true
			break
		}
		// The new price is on the button, for another click to agree to.
		d.option.Gift.Stars += problem.Price - r.order.Price
		reload = true
	case model.GiftSoldOut, model.GiftLimitReached, model.GiftRefused:
		d.over, reload = true, true
	case model.GiftNoStars:
		d.short, reload = true, true
	case model.GiftClientRefused, model.GiftUnconfirmed:
		d.over = true
	case model.GiftUnknown:
		d.unknown = true
	}
	if reload {
		g.load()
	}
}

// giftSentText tells of a gift sent: what it cost, and how many more of it
// may be sent.
func giftSentText(r giftPaid, l localization.Catalog) string {
	text := l.Count("gift_send.sent", int(r.receipt.Spent), nil)
	o := r.order.Option
	if o.PerUserTotal <= 0 {
		return text
	}
	if left := o.PerUserRemains - 1; left > 0 {
		return text + " " + l.Count("gift_send.remains", left, nil)
	}
	return text + " " + l.Count("gift_send.finished", o.PerUserTotal, nil)
}

// giftProblemText is why a gift was not sent, and whether it was paid.
func giftProblemText(e *model.GiftError, channel bool, l localization.Catalog) string {
	switch e.Problem {
	case model.GiftRefused:
		if channel {
			return l.T("gift_send.refused_channel")
		}
		return l.T("gift_send.refused")
	case model.GiftWordsRefused:
		return l.T("gift_send.words_refused")
	case model.GiftSoldOut:
		return l.T("gift_send.none_left")
	case model.GiftLimitReached:
		return l.T("gift_send.limit_reached")
	case model.GiftNoStars:
		if e.Missing > 0 {
			return l.Count("gift_send.no_stars_missing", int(e.Missing), nil)
		}
		return l.T("gift_send.no_stars")
	case model.GiftFormExpired:
		return l.T("gift_send.expired")
	case model.GiftPriceChanged:
		if e.Price > 0 {
			return l.Format("gift_send.price_changed", map[string]string{"cost": l.Count("service.gift_for_stars", int(e.Price), nil)})
		}
		return l.T("gift_send.price_changed_unknown")
	case model.GiftClientRefused:
		return l.T("gift_send.client_refused")
	case model.GiftUnconfirmed:
		return l.T("gift_send.unconfirmed")
	case model.GiftBusy:
		return l.T("gift_send.busy")
	case model.GiftUnknown:
		return l.T("gift_send.unknown")
	}
	reason := ""
	if e.Err != nil {
		reason = mediaErrorText(e.Err)
	}
	return strings.TrimSpace(l.Format("gift_send.failed", map[string]string{"error": reason}))
}

func (g *giftSend) updateOrder(gtx layout.Context, l localization.Catalog) {
	d := &g.order
	if d.modal.closing {
		return
	}
	// Enter in the field sends nothing: a payment is the button's alone.
	d.message.Submitted(gtx)
	if d.close.Clicked(gtx) && !d.paying {
		d.modal.Close()
	}
	if d.open.Clicked(gtx) && d.unknown {
		d.modal.Close()
		g.modal.Close()
		g.openChat(g.chat)
	}
	if d.buy.Clicked(gtx) && g.tooFew() {
		g.buyStars()
	}
	g.page.errorMu.Lock()
	problem := g.page.mediaError
	g.page.mediaError = nil
	g.page.errorMu.Unlock()
	if problem != nil {
		d.modal.Toast(mediaErrorText(problem))
	}
	if d.pay.Clicked(gtx) {
		g.send(l)
	}
}

// layoutOrder draws the dialog that sends a gift, over the one of the gifts.
func (g *giftSend) layoutOrder(gtx layout.Context, l localization.Catalog, animate bool) {
	d := &g.order
	g.updateOrder(gtx, l)
	d.modal.confirmsPayment(&d.open.click, &d.pay.click)
	shown := d.modal.Layout(gtx, d.paying, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(giftSendWidth)), min(gtx.Constraints.Max.Y, gtx.Dp(giftOrderHeight)))
		gtx.Constraints = layout.Constraints{Min: image.Pt(size.X, 0), Max: size}
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			if d.paying {
				gtx = gtx.Disabled()
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return giftSendHead(gtx, g.chat.Title, &d.close, l)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					// As high as what it holds, up to the room there is.
					gtx.Constraints.Min.Y = 0
					dims := d.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						return layout.Inset{Left: giftSendPadding, Right: giftSendPadding, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return g.layoutOrderBody(gtx, l, animate)
						})
					})
					if !g.offer.Taker.NoMessage {
						d.follow.Layout(gtx, &d.list, d.message, d.messageTop, d.messageBottom, dims.Size.Y)
					}
					return dims
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: giftSendPadding, Right: giftSendPadding, Top: 8, Bottom: giftSendPadding}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return g.layoutPay(gtx, l)
					})
				}),
			)
		}, 0)
	})
	if !shown {
		g.order = giftOrderDialog{}
	}
}

func (g *giftSend) layoutOrderBody(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	d := &g.order
	sc := scheme(gtx)
	taker := g.offer.Taker
	about := func(text string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 2, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, text, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
			})
		})
	}
	user := map[string]string{"user": g.chat.Title, "recipient": g.chat.Title}
	above := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.layoutPreview(gtx, l, animate) }),
		vspace(12),
	}
	if d.option.Gift.Limited() {
		above = append(above, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return giftStock(gtx, d.option, l) }), vspace(12))
	}
	rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx, above...)
		d.messageTop = dims.Size.Y
		return dims
	})}
	if taker.NoMessage {
		rows = append(rows, about(l.T("gift_send.no_message")))
	} else {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			dims := d.message.Layout(gtx, l.T("gift_send.message"), false)
			d.messageBottom = d.messageTop + dims.Size.Y
			return dims
		}), vspace(8))
	}
	switch {
	case taker.ForcesUpgrade(d.option):
		rows = append(rows, about(l.Format("gift_send.upgrade_forced", user)))
	case taker.OffersUpgrade(d.option):
		price := l.Count("service.gift_for_stars", int(d.option.UpgradeStars), nil)
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.upgrade.Layout(gtx, map[string]string{giftToggleOn: l.Format("gift_send.upgrade", map[string]string{"price": price})})
		}), about(l.Format("gift_send.upgrade_about", user)))
	}
	hidden := "gift_send.hide_name_about"
	switch {
	case taker.Channel:
		hidden = "gift_send.hide_name_about_channel"
	case taker.NoMessage:
		hidden = "gift_send.hide_name_about_paid"
	}
	rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return d.hide.Layout(gtx, map[string]string{giftToggleOn: l.T("gift_send.hide_name")})
	}), about(l.Format(hidden, user)))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// giftPreview is the message the receiver gets with the order.
func giftPreview(me model.Profile, order model.GiftOrder) model.Message {
	gift := order.Option.Gift
	gift.SenderID, gift.SenderName = me.ID, me.Name()
	gift.UpgradePaid = order.Upgrade
	if order.Message.Text != "" {
		gift.Message = &order.Message
	}
	return model.Message{Kind: model.MessageService, SenderID: me.ID, SenderName: me.Name(), Gift: &gift,
		Service: &model.ServiceAction{Kind: model.ServiceStarGift, Count: order.Price}}
}

// layoutPreview draws the gift as it will be in the receiver's chat.
func (g *giftSend) layoutPreview(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	me := g.me()
	// The receiver's chat is named after the sender, a channel's after it.
	g.page.kind, g.page.title = model.KindUser, me.Name()
	if g.offer.Taker.Channel {
		g.page.kind, g.page.title = model.KindChannel, g.chat.Title
	}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 12, Bottom: 12, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
		return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			// Only to be looked at.
			return g.page.layoutGiftMessage(gtx.Disabled(), &g.order.row, giftPreview(me, g.ordered()), l, animate)
		})
	})
	call := macro.Stop()
	fillRounded(gtx, scheme(gtx).SurfaceContainerHigh, dims.Size, gtx.Dp(16))
	call.Add(gtx.Ops)
	return dims
}

// giftStock draws how many of a limited gift are left and sold.
func giftStock(gtx layout.Context, o model.GiftOption, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	left, sold := o.Left(), o.Gift.Total-o.Left()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.Count("gift_send.left", left, nil), token.TypestyleLabelMedium, sc.Primary.Color, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.Count("gift_send.sold", sold, nil), token.TypestyleLabelMedium, sc.SurfaceVariant.OnColor, 1)
				}),
			)
		}),
		vspace(6),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(6))
			fillRounded(gtx, sc.SurfaceContainerHighest, size, size.Y/2)
			if width := size.X * left / max(1, o.Gift.Total); width > 0 {
				fillRounded(gtx, sc.Primary.Color, image.Pt(max(width, size.Y), size.Y), size.Y/2)
			}
			return layout.Dimensions{Size: size}
		}),
	)
}

// layoutPay draws the button with the price, under why the gift was not sent;
// once it is not known whether it was, the button leads to the chat.
func (g *giftSend) layoutPay(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	d := &g.order
	sc := scheme(gtx)
	cost := l.Count("service.gift_for_stars", int(g.ordered().Price), nil)
	text := l.Format("gift_send.button", map[string]string{"cost": cost})
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.note == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, d.note, token.TypestyleBodyMedium, sc.Error.Color, 0)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.unknown {
				return filledButton(gtx, &d.open, l.T("gift_send.open_chat"))
			}
			if d.paying {
				return filledButton(gtx, &d.pay, l.T("gift_send.sending"))
			}
			if d.over {
				colors := token.MatColorSet{Color: sc.SurfaceContainerHighest, OnColor: sc.SurfaceVariant.OnColor}
				return captionButton(gtx.Disabled(), &d.pay, text, 0, colors, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, text, token.TypestyleLabelLarge, colors.OnColor, 1)
				})
			}
			return filledButton(gtx, &d.pay, text)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !g.offer.BalanceKnown || d.unknown {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return giftBalance(gtx, g.offer.Balance, l)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.unknown || !g.tooFew() {
				return layout.Dimensions{}
			}
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return textButton(gtx, &d.buy, l.T("gift_send.buy_stars"))
			})
		}),
	)
}
