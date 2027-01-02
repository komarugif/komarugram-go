// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"image"
	"strings"

	"gio-mw/token"
	"gio-mw/widget/scroll"
	"gio-mw/widget/toggle"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// giftOffer is what sells the gift of a giftDialog: its prices in the table,
// and the buttons that buy it for the account or for another, in place of
// those of a gift the account has.
type giftOffer struct {
	listing   model.GiftListing
	buy, gift surface
}

// fields are the prices, each way the gift is sold.
func (o *giftOffer) fields(l localization.Catalog) []infoRow {
	var rows []infoRow
	for i, way := range o.listing.Payments() {
		row := infoRow{value: marketCost(way, o.listing.Price(way), l)}
		if row.label = l.T("gift_market.price"); i > 0 {
			row.label = l.T("gift_market.price_or")
		}
		rows = append(rows, row)
	}
	return rows
}

func (o *giftOffer) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return layout.Inset{Left: 24, Right: 24, Top: 8, Bottom: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		ways := o.listing.Payments()
		told := ""
		switch {
		case o.listing.Mine:
			told = l.T("gift_market.mine")
		case len(ways) == 0:
			told = l.T("gift_market.not_for_sale")
		}
		if told != "" {
			return centeredLabel(gtx, told, token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
		}
		cost := marketCost(ways[0], o.listing.Price(ways[0]), l)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return filledButton(gtx, &o.buy, l.Format("gift_market.buy", map[string]string{"cost": cost}))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !o.listing.ForOthers() {
					return layout.Dimensions{}
				}
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					return textButton(gtx, &o.gift, l.T("gift_market.buy_as_gift"))
				})
			}),
		)
	})
}

// openListing opens the dialog of a gift of the market.
func (p *giftMarketPage) openListing(g model.GiftListing) {
	p.listing = newGiftDialog(g.Message())
	p.listing.offer = &giftOffer{listing: g}
}

// updateListing takes the input of the dialog of a gift; true once it closed.
func (p *giftMarketPage) updateListing(gtx layout.Context, d *giftDialog, l localization.Catalog) bool {
	o := d.offer
	bought, given := o.buy.Clicked(gtx), o.gift.Clicked(gtx)
	if (bought || given) && !d.modal.closing && !p.buying.shown() {
		switch {
		case o.listing.RequirePremium && !p.me().Premium:
			d.modal.Toast(l.T("gift_send.premium_needed"))
		case p.buying.paid != nil:
			d.modal.Toast(l.T("gift_send.busy"))
		case given:
			p.buying.chooseTaker(gtx, p, o.listing)
		default:
			p.buying.open(p, o.listing, model.Chat{})
		}
	}
	return d.update(gtx, p.page)
}

// The steps of a purchase.
type giftBuyingStage int

const (
	// buyCompose: who gets the gift, with what words, paid how.
	buyCompose giftBuyingStage = iota
	// buyQuoting: the transfer of the wallet and its fee are asked for.
	buyQuoting
	// buyReview: all it costs, to agree to.
	buyReview
	// buyPassword: the account's password, which unlocks the wallet.
	buyPassword
	// buyPaying: the payment goes on, and the dialog is locked.
	buyPaying
)

// giftBuying buys one gift of the market, over its dialog: first how, then,
// as Telegram Desktop's confirmation, all it costs. Once the outcome of the
// payment is not known it pays no more: another could be a second one.
type giftBuying struct {
	modal   modal
	list    scroll.List
	stage   giftBuyingStage
	listing model.GiftListing
	// to is who gets the gift, with no ID for the account itself; taker, what
	// they take, which taking brings: till then the gift is not paid.
	to      model.Chat
	taker   model.GiftTaker
	taking  <-chan privacyResult[model.GiftTaker]
	ways    []model.GiftPayment
	way     int
	tabs    tabRow
	art     giftRow
	message *textField
	follow  fieldFollower
	// messageTop and messageBottom are where the field is in the list.
	messageTop, messageBottom int
	hide                      *toggle.Toggle[string]
	quote                     model.GiftWalletQuote
	password                  *textField
	// note is why the gift was not bought; over, that it cannot be any more;
	// unknown, that it may have been; short, that the money is too little.
	note                 string
	over, unknown, short bool

	next, confirm, back, close, stars, wallet surface

	quotes <-chan privacyResult[model.GiftWalletQuote]
	stop   context.CancelFunc
	// paid brings what became of the payment going on, nil while none does:
	// it is read whether the dialog is shown or not.
	paid <-chan giftBought

	// takers chooses who the gift is for.
	takers struct {
		chatPickerList
		modal   modal
		listing model.GiftListing
		// chats are those that may take it, as the choice was opened.
		chats  []model.Chat
		cancel surface
	}
}

// giftBought is what became of a purchase.
type giftBought struct {
	purchase model.GiftPurchase
	to       model.Chat
	phase    model.WalletTransferPhase
	err      error
}

const (
	giftBuyingWidth  = unit.Dp(420)
	giftBuyingHeight = unit.Dp(640)
)

func (b *giftBuying) shown() bool { return b.modal.Shown() || b.takers.modal.Shown() }

// dismiss drops the dialogs at once; a payment going on goes on.
func (b *giftBuying) dismiss() {
	if b.stop != nil {
		b.stop()
	}
	if b.password != nil {
		b.password.Clear()
	}
	paid := b.paid
	*b = giftBuying{paid: paid}
}

func (b *giftBuying) open(p *giftMarketPage, g model.GiftListing, to model.Chat) {
	b.dismiss()
	b.listing, b.to, b.ways = g, to, g.Payments()
	b.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	b.message = newTextField(0, "")
	b.message.editor.MaxLen = p.store.GiftMarketTerms().MessageLimit
	b.hide = toggle.NewToggle([]string{giftToggleOn}, nil, nil)
	if to.ID == 0 {
		// As Telegram Desktop has it for a gift to oneself.
		b.hide.SetValues([]string{giftToggleOn})
	} else {
		b.taker = p.taker(to.ID)
		b.taking, b.stop = privacyRequest(p.invalidate, func(ctx context.Context) (model.GiftTaker, error) { return p.askTaker(ctx, to.ID) })
	}
	b.modal.Open()
}

// chooseTaker asks who a gift is for.
func (b *giftBuying) chooseTaker(gtx layout.Context, p *giftMarketPage, g model.GiftListing) {
	b.dismiss()
	t := &b.takers
	t.reset()
	t.search.Submit = true
	t.listing, t.chats = g, p.takerChats()
	t.modal.field = &t.search
	t.modal.Open()
	gtx.Execute(op.InvalidateCmd{})
}

// takerChats are the chats that may take a unique gift.
func (p *giftMarketPage) takerChats() []model.Chat {
	var out []model.Chat
	for _, c := range p.chats() {
		if t := p.taker(c.ID); t.Offered && !t.NoUnique {
			out = append(out, c)
		}
	}
	return out
}

// payment is how the gift is paid as the dialog has it.
func (b *giftBuying) payment() model.GiftPayment {
	if b.way < len(b.ways) {
		return b.ways[b.way]
	}
	return model.PayStars
}

// noWords tells whether the gift goes without words.
func (b *giftBuying) noWords() bool { return b.to.ID != 0 && b.taker.NoMessage }

// purchase is the gift as the dialog has it now, at the price it shows.
func (b *giftBuying) purchase() model.GiftPurchase {
	out := model.GiftPurchase{Listing: b.listing, Payment: b.payment(), To: b.to.ID, HideName: len(b.hide.GetValues()) > 0}
	if !b.noWords() {
		out.Message = model.RichText{Text: strings.TrimSpace(b.message.Text())}
	}
	return out
}

// tooFew tells whether what the gift is paid from is known not to be enough.
func (b *giftBuying) tooFew(p *giftMarketPage) bool {
	price := b.listing.Price(b.payment())
	switch b.payment() {
	case model.PayStars:
		return b.short || p.balances.StarsKnown && p.balances.Stars < price
	case model.PayGramBalance:
		return b.short || p.balances.GramsKnown && int64(p.balances.Nanograms) < price
	}
	return b.short
}

// ask goes on from the first step: to what it costs, which for a payment by
// the wallet is asked for.
func (b *giftBuying) ask(p *giftMarketPage) {
	b.note, b.short = "", false
	if b.payment() != model.PayWallet {
		b.stage = buyReview
		return
	}
	b.stage = buyQuoting
	purchase := b.purchase()
	ctx, cancel := context.WithTimeout(context.Background(), giftPayTimeout)
	b.stop = cancel
	b.quotes = runPrivacyRequest(ctx, cancel, p.invalidate, func(ctx context.Context) (model.GiftWalletQuote, error) {
		return p.store.QuoteGift(ctx, purchase)
	})
}

// pay pays, off the frame, unless a payment goes on already. The payment has a
// time of its own: it does not end with the dialog. The password is cleared
// once used.
func (b *giftBuying) pay(p *giftMarketPage, password []byte) {
	if b.paid != nil || b.over || b.unknown {
		clear(password)
		return
	}
	b.note, b.stage = "", buyPaying
	purchase, quote, to := b.purchase(), b.quote, b.to
	ctx, cancel := context.WithTimeout(context.Background(), giftPayTimeout)
	out := make(chan giftBought, 1)
	b.paid = out
	store, invalidate := p.store, p.invalidate
	results := runPrivacyRequest(ctx, cancel, func() {}, func(ctx context.Context) (model.WalletTransferPhase, error) {
		defer clear(password)
		if purchase.Payment == model.PayWallet {
			return store.PayGiftQuote(ctx, quote, password)
		}
		_, err := store.BuyGift(ctx, purchase)
		return model.WalletTransferIdle, err
	})
	go func() {
		r := <-results
		var panicked *crash.Panic
		if errors.As(r.err, &panicked) {
			// Where it panicked is not known, so neither is whether it paid.
			r.err = &model.GiftError{Problem: model.GiftUnknown, Err: panicked}
		}
		out <- giftBought{purchase: purchase, to: to, phase: r.value, err: r.err}
		invalidate()
	}()
}

// take takes what came for the dialog.
func (b *giftBuying) take(p *giftMarketPage, l localization.Catalog) {
	select {
	case r := <-b.taking:
		b.taking, b.stop = nil, nil
		if r.err != nil {
			// Asked again with the purchase.
			break
		}
		b.taker = r.value
		if !b.taker.Offered || b.taker.NoUnique {
			b.refused(p, &model.GiftError{Problem: model.GiftRefused}, l)
		}
	default:
	}
	select {
	case r := <-b.quotes:
		b.quotes, b.stop = nil, nil
		if b.stage != buyQuoting {
			break
		}
		if r.err != nil {
			b.refused(p, r.err, l)
			break
		}
		b.quote, b.stage = r.value, buyReview
	default:
	}
	select {
	case r := <-b.paid:
		b.paid = nil
		b.settle(p, r, l)
	default:
	}
}

// settle takes what became of the payment.
func (b *giftBuying) settle(p *giftMarketPage, r giftBought, l localization.Catalog) {
	here := b.modal.Shown() && b.stage == buyPaying && b.listing.Gift.Slug == r.purchase.Listing.Gift.Slug
	p.askBalances()
	if r.err == nil && r.phase != model.WalletTransferUnknown {
		if here {
			b.modal.Close()
		}
		if p.listing != nil && p.listing.message.Gift.Slug == r.purchase.Listing.Gift.Slug {
			p.listing.modal.Close()
		}
		p.gone(r.purchase.Listing.Gift.Slug)
		p.toast.Show(giftBoughtText(r, l))
		return
	}
	if !here {
		if r.err == nil {
			p.toast.Show(l.T("gift_market.wallet_unknown"))
		} else {
			p.toast.Show(giftBuyingError(r.err, r.purchase, r.to.Kind == model.KindChannel, l))
		}
		return
	}
	if r.err == nil {
		b.stage, b.unknown, b.note = buyCompose, true, l.T("gift_market.wallet_unknown")
		return
	}
	if errors.Is(r.err, model.ErrWalletPhrasePassword) || errors.Is(r.err, model.ErrWalletPhrasePasswordInvalid) {
		b.stage, b.password = buyPassword, newTextField('•', "")
		b.modal.field, b.modal.focus = &b.password.editor, true
		if errors.Is(r.err, model.ErrWalletPhrasePasswordInvalid) {
			b.note = l.T("wallet.chat_password_invalid")
		}
		return
	}
	b.refused(p, r.err, l)
}

// refused goes back to the first step with why the gift was not bought.
func (b *giftBuying) refused(p *giftMarketPage, err error, l localization.Catalog) {
	b.stage, b.quote, b.password = buyCompose, model.GiftWalletQuote{}, nil
	b.note = giftBuyingError(err, b.purchase(), b.to.Kind == model.KindChannel, l)
	if errors.Is(err, model.ErrWalletInsufficientFunds) {
		b.short = true
		return
	}
	var problem *model.GiftError
	if !errors.As(err, &problem) {
		return
	}
	switch problem.Problem {
	case model.GiftPriceChanged:
		if problem.Price <= 0 {
			b.over = true
			break
		}
		// The new price is on the button, for another click to agree to.
		if b.payment().Grams() {
			b.listing.Nanograms = uint64(problem.Price)
		} else {
			b.listing.Stars = problem.Price
		}
		for i := range p.listings {
			if p.listings[i].Gift.Slug == b.listing.Gift.Slug {
				p.listings[i] = b.listing
			}
		}
		if p.listing != nil {
			p.listing.offer.listing = b.listing
		}
	case model.GiftNotForSale:
		b.over = true
		p.gone(b.listing.Gift.Slug)
	case model.GiftNoStars:
		b.short = true
	case model.GiftRefused, model.GiftClientRefused, model.GiftUnconfirmed, model.GiftSaleUnsupported:
		b.over = true
	case model.GiftUnknown:
		b.unknown = true
	}
}

// giftBoughtText tells of a gift bought.
func giftBoughtText(r giftBought, l localization.Catalog) string {
	words := map[string]string{"gift": giftFullName(r.purchase.Listing.Gift), "user": r.to.Title}
	key := "gift_market.done"
	if r.purchase.Payment == model.PayWallet {
		key = "gift_market.done_wallet"
	}
	if r.to.ID == 0 {
		key += "_self"
	}
	return l.Format(key, words)
}

// giftBuyingError is why a gift was not bought, and whether it was paid.
func giftBuyingError(err error, purchase model.GiftPurchase, channel bool, l localization.Catalog) string {
	if text := simErrorText(err, l); text != "" {
		return text
	}
	var e *model.GiftError
	if !errors.As(err, &e) {
		switch {
		case errors.Is(err, model.ErrWalletInsufficientFunds):
			return l.T("gift_market.wallet_short")
		case errors.Is(err, model.ErrWalletChatUnavailable):
			return l.T("gift_market.wallet_unavailable")
		case errors.Is(err, model.ErrWalletChatBackup):
			return l.T("wallet.chat_backup")
		case errors.Is(err, model.ErrWalletChatPending):
			return l.T("wallet.chat_pending")
		case errors.Is(err, model.ErrWalletNotKept):
			return l.T("wallet.chat_not_kept")
		case errors.Is(err, model.ErrWalletChatQuote):
			return l.T("wallet.chat_quote_expired")
		}
		e = &model.GiftError{Err: err}
	}
	switch e.Problem {
	case model.GiftPriceChanged:
		if e.Price > 0 {
			return l.Format("gift_market.price_changed", map[string]string{"price": marketCost(purchase.Payment, e.Price, l)})
		}
		return l.T("gift_send.price_changed_unknown")
	case model.GiftNotForSale, model.GiftSoldOut:
		return l.T("gift_market.gone")
	case model.GiftSaleUnsupported:
		return l.T("gift_market.unsupported")
	case model.GiftNoStars:
		if purchase.Payment.Grams() {
			return l.T("gift_market.grams_short")
		}
	case model.GiftUnknown:
		return l.T("gift_market.unknown")
	case model.GiftClientRefused:
		return l.T("gift_market.client_refused")
	case model.GiftFailed:
		reason := ""
		if e.Err != nil {
			reason = mediaErrorText(e.Err)
		}
		return strings.TrimSpace(l.Format("gift_market.failed", map[string]string{"error": reason}))
	}
	return giftProblemText(e, channel, l)
}

func (b *giftBuying) update(gtx layout.Context, p *giftMarketPage, l localization.Catalog) {
	if b.modal.closing || b.stage == buyPaying {
		return
	}
	// Enter in the field buys nothing: a payment is the button's alone.
	b.message.Submitted(gtx)
	if b.close.Clicked(gtx) {
		b.modal.Close()
		return
	}
	if b.stars.Clicked(gtx) {
		p.page.askLink(starsShop)
	}
	if b.wallet.Clicked(gtx) && p.openWallet != nil {
		p.openWallet(gtx)
		return
	}
	if i, ok := b.tabs.Clicked(gtx, b.way, len(b.ways)); ok && b.stage == buyCompose {
		b.way, b.note, b.short = i, "", false
	}
	if b.back.Clicked(gtx) && b.stage != buyCompose {
		if b.password != nil {
			b.password.Clear()
			b.password = nil
		}
		b.stage, b.note = buyCompose, ""
		return
	}
	next, confirmed := b.next.Clicked(gtx), b.confirm.Clicked(gtx)
	switch b.stage {
	case buyCompose:
		if next && !b.over && !b.unknown && b.taking == nil {
			b.ask(p)
		}
	case buyReview:
		if confirmed {
			b.pay(p, nil)
		}
	case buyPassword:
		entered := b.password.Submitted(gtx)
		if (confirmed || entered) && b.password.editor.Len() > 0 {
			var password bytes.Buffer
			password.Grow(b.password.editor.Len())
			_, _ = b.password.editor.WriteTo(&password)
			b.password.Clear()
			b.pay(p, password.Bytes())
		}
	}
}

// layout draws the choice of who the gift is for, or the purchase.
func (b *giftBuying) layout(gtx layout.Context, p *giftMarketPage, l localization.Catalog, animate bool) {
	if b.takers.modal.Shown() {
		b.layoutTakers(gtx, p, l)
	}
	if !b.modal.Shown() {
		return
	}
	b.update(gtx, p, l)
	locked := b.stage == buyPaying
	b.modal.confirmsPayment(&b.confirm.click, &b.next.click)
	shown := b.modal.Layout(gtx, locked, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(giftBuyingWidth)), min(gtx.Constraints.Max.Y, gtx.Dp(giftBuyingHeight)))
		gtx.Constraints = layout.Constraints{Min: image.Pt(size.X, 0), Max: size}
		return b.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			if locked || b.stage == buyQuoting && !gtx.Enabled() {
				gtx = gtx.Disabled()
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					title := l.T("gift_market.buying")
					if b.to.ID != 0 {
						title = b.to.Title
					}
					return giftSendHead(gtx, title, &b.close, l)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					dims := b.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						return layout.Inset{Left: giftSendPadding, Right: giftSendPadding, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return b.layoutBody(gtx, p, l, animate)
						})
					})
					if b.stage == buyCompose && !b.noWords() {
						b.follow.Layout(gtx, &b.list, b.message, b.messageTop, b.messageBottom, dims.Size.Y)
					}
					return dims
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: giftSendPadding, Right: giftSendPadding, Top: 8, Bottom: giftSendPadding}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return b.layoutFoot(gtx, p, l)
					})
				}),
			)
		}, 0)
	})
	if !shown && b.stage != buyPaying {
		b.dismiss()
	}
}

// layoutTakers draws the choice of who a gift is for.
func (b *giftBuying) layoutTakers(gtx layout.Context, p *giftMarketPage, l localization.Catalog) {
	t := &b.takers
	chats := t.targets(gtx, t.chats, nil, l)
	if !t.modal.closing {
		if c, ok := t.clicked(gtx, chats); ok {
			g := t.listing
			c.Title = l.ChatTitle(c)
			b.open(p, g, c)
			return
		}
		if t.cancel.Clicked(gtx) {
			t.modal.Close()
		}
	}
	t.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(420)), max(0, min(gtx.Constraints.Max.Y-gtx.Dp(48), gtx.Dp(560)))))
		return t.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("gift_market.taker"), token.TypestyleTitleLarge, scheme(gtx).Surface.OnColor, 1)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return t.searchField(gtx, l) }),
				vspace(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return t.layoutRows(gtx, l, chats, p.avatar) }),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &t.cancel, l.T("account.cancel")) })
				}),
			)
		}, defaultCardPadding)
	})
}

// layoutGift draws the gift being bought: its card and its name.
func (b *giftBuying) layoutGift(gtx layout.Context, p *giftMarketPage, animate bool) layout.Dimensions {
	side := gtx.Dp(148)
	gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(side, side), func(gtx layout.Context) layout.Dimensions {
					defer clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Max}, gtx.Dp(16)).Push(gtx.Ops).Pop()
					p.page.drawGiftCard(gtx, &b.art, b.listing.Message(), false, 0, animate)
					return layout.Dimensions{Size: gtx.Constraints.Max}
				})
			})
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centeredLabel(gtx, giftFullName(b.listing.Gift), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 2)
		}),
	)
}

func (b *giftBuying) layoutBody(gtx layout.Context, p *giftMarketPage, l localization.Catalog, animate bool) layout.Dimensions {
	sc := scheme(gtx)
	about := func(text string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 2, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, text, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
			})
		})
	}
	gift := layout.Rigid(func(gtx layout.Context) layout.Dimensions { return b.layoutGift(gtx, p, animate) })
	payment := b.payment()
	if b.stage != buyCompose && b.stage != buyQuoting {
		rows := []layout.FlexChild{gift, vspace(16)}
		if b.stage == buyPassword || b.password != nil {
			// The room is the password's, over the keyboard of a screen.
			rows = nil
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, append(rows, b.reviewRows(l)...)...)
	}
	var above []layout.FlexChild
	above = append(above, gift, vspace(12))
	if len(b.ways) > 1 {
		above = append(above, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			titles := make([]string, len(b.ways))
			for i, way := range b.ways {
				titles[i] = marketCost(way, b.listing.Price(way), l)
			}
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(44)))
			return b.tabs.Layout(gtx, titles, b.way)
		}), vspace(12))
	}
	switch {
	case payment == model.PayWallet:
		above = append(above, about(l.T("gift_market.wallet_about")))
	case payment == model.PayGramBalance && b.listing.GramsOnly:
		above = append(above, about(l.T("gift_market.only_grams")+" "+l.T("gift_market.grams_about")))
	case payment == model.PayGramBalance:
		above = append(above, about(l.T("gift_market.grams_about")))
	}
	rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx, above...)
		b.messageTop = dims.Size.Y
		return dims
	})}
	noWords := b.noWords()
	if noWords {
		rows = append(rows, about(l.T("gift_send.no_message")))
	} else {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			dims := b.message.Layout(gtx, l.T("gift_send.message"), false)
			b.messageBottom = b.messageTop + dims.Size.Y
			return dims
		}), vspace(8))
	}
	hidden := "gift_send.hide_name_about"
	switch {
	case b.to.ID == 0:
		hidden = "gift_market.hide_name_about_self"
	case b.to.Kind == model.KindChannel:
		hidden = "gift_send.hide_name_about_channel"
	case noWords:
		hidden = "gift_send.hide_name_about_paid"
	}
	rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return b.hide.Layout(gtx, map[string]string{giftToggleOn: l.T("gift_send.hide_name")})
	}), about(l.Format(hidden, map[string]string{"user": b.to.Title, "recipient": b.to.Title})))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// reviewRows ask whether to buy the gift, with all a transfer of the wallet
// takes, and for the password where the wallet needs it.
func (b *giftBuying) reviewRows(l localization.Catalog) []layout.FlexChild {
	payment := b.payment()
	words := map[string]string{"gift": giftFullName(b.listing.Gift), "price": marketCost(payment, b.listing.Price(payment), l), "user": b.to.Title}
	key := "gift_market.sure"
	if b.to.ID == 0 {
		key = "gift_market.sure_self"
	}
	rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return centeredLabel(gtx, l.Format(key, words), token.TypestyleBodyLarge, scheme(gtx).Surface.OnColor, 0)
	})}
	if payment == model.PayWallet {
		grams := func(nano uint64) string { return marketCost(payment, int64(nano), l) }
		table := []infoRow{{label: l.T("gift_market.price"), value: grams(b.quote.Price)}}
		if b.quote.Gas > 0 {
			table = append(table, infoRow{label: l.T("gift_market.gas"), value: grams(b.quote.Gas)})
		}
		table = append(table, infoRow{label: l.T("gift_market.fee"), value: grams(b.quote.Fee)}, infoRow{label: l.T("gift_market.total"), value: grams(b.quote.Total)})
		rows = append(rows, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return infoTable(gtx, table, false) }))
	}
	if b.stage == buyPassword {
		rows = append(rows, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return b.password.Layout(gtx, l.T("wallet.dapp_password"), b.note != "")
		}))
	}
	return rows
}

// layoutFoot draws the button of the step, under why the gift was not bought.
func (b *giftBuying) layoutFoot(gtx layout.Context, p *giftMarketPage, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	payment := b.payment()
	buy := l.Format("gift_market.buy", map[string]string{"cost": marketCost(payment, b.listing.Price(payment), l)})
	middle := func(s *surface, text string) layout.Dimensions {
		gtx := gtx
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return textButton(gtx, s, text)
		})
	}
	note := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		if b.note == "" {
			return layout.Dimensions{}
		}
		return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, b.note, token.TypestyleBodyMedium, sc.Error.Color, 0)
		})
	})
	switch b.stage {
	case buyReview, buyPassword, buyPaying:
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, note,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if b.stage == buyPaying {
					return filledButton(gtx, &b.confirm, l.T("gift_market.paying"))
				}
				if payment == model.PayWallet {
					buy = l.Format("gift_market.buy", map[string]string{"cost": marketCost(payment, int64(b.quote.Total), l)})
				}
				return filledButton(gtx, &b.confirm, buy)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if b.stage == buyPaying {
					return layout.Dimensions{}
				}
				return middle(&b.back, l.T("settings.back"))
			}),
		)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, note,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			switch {
			case b.unknown:
				return layout.Dimensions{}
			case b.taking != nil:
				return filledButton(gtx.Disabled(), &b.next, l.T("composer.loading"))
			case b.stage == buyQuoting:
				return filledButton(gtx.Disabled(), &b.next, l.T("gift_market.quoting"))
			case b.over:
				colors := token.MatColorSet{Color: sc.SurfaceContainerHighest, OnColor: sc.SurfaceVariant.OnColor}
				return captionButton(gtx.Disabled(), &b.next, buy, 0, colors, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, buy, token.TypestyleLabelLarge, colors.OnColor, 1)
				})
			}
			return filledButton(gtx, &b.next, buy)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			text := ""
			switch {
			case b.unknown:
			case payment == model.PayStars && p.balances.StarsKnown:
				text = l.Format("gift_send.balance", map[string]string{"stars": l.Count("gift.stars", int(p.balances.Stars), nil)})
			case payment == model.PayGramBalance && p.balances.GramsKnown:
				text = l.Format("gift_market.grams_balance", map[string]string{"amount": marketCost(payment, int64(p.balances.Nanograms), l)})
			}
			if text == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, text, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			switch {
			case b.unknown || b.over || !b.tooFew(p):
			case payment == model.PayStars:
				return middle(&b.stars, l.T("gift_send.buy_stars"))
			case payment == model.PayWallet && p.openWallet != nil:
				return middle(&b.wallet, l.T("gift_market.open_wallet"))
			}
			return layout.Dimensions{}
		}),
	)
}
