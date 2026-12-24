// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"math"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/widget/checkbox"
	"gio-mw/widget/scroll"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// Gifts are sent as Telegram Desktop's SendGiftBox sends them: a dialog of
// the gifts the peer takes (this file), and over it, at a click on one, the
// dialog that sends it (gift_send_order.go). Both are over the whole window,
// opened from a chat's menu, its info, a channel's footer and the message
// field (App.openGiftSend).

const (
	giftSendWidth   = unit.Dp(420)
	giftSendHeight  = unit.Dp(640)
	giftOrderHeight = unit.Dp(720)
	giftSendPadding = unit.Dp(16)
	giftSendGap     = unit.Dp(8)
	// giftSendColumns is how many gifts a row has, as Telegram Desktop's.
	giftSendColumns = 3
	// giftOfferTimeout is how long the gifts are waited for.
	giftOfferTimeout = 45 * time.Second
	// giftPayTimeout is how long a payment may go on: the store gives the
	// form and the payment a time each, shorter than this.
	giftPayTimeout = 2 * time.Minute
)

// giftStarColor is the gold of the star before a price.
var giftStarColor = token.NewMatColorFromHexRGB(0xf5a623)

// giftSend is the two dialogs that send a gift, and what they wait for.
type giftSend struct {
	store      model.GiftSender
	me         func() model.Profile
	invalidate func()
	// page draws the gifts' pictures and the preview of the message.
	page *chatPage
	// openChat opens the chat a gift went to; toast tells what became of one
	// over the window, once the dialogs are closed.
	openChat func(model.Chat)
	toast    func(string)

	chat model.Chat
	// modal is the dialog of the gifts.
	modal        modal
	offer        model.GiftOffer
	loaded       bool
	err          error
	loader       loadingIndicator
	list         scroll.List
	tabs         tabRow
	tab          int
	cards        map[string]*surface
	close, retry surface
	// offers brings the gifts asked for last; stop drops the request.
	offers chan giftOffered
	stop   context.CancelFunc
	// checks brings whether a gift locked until a date may be sent.
	checks chan giftChecked

	// order is the dialog that sends a gift.
	order giftOrderDialog
	// paid brings what became of the payment going on, nil while none does:
	// it is read whether a dialog is shown or not.
	paid chan giftPaid

	// buying: the page that sells Stars was opened, and the balance is asked
	// for again once the window has the focus back; bought, that request,
	// after which a refusal for too few Stars may no longer hold.
	buying, bought bool

	// layingOut tells RecoverFrame that a panic was in these dialogs.
	layingOut bool
}

// giftOffered is an answer to what may be sent.
type giftOffered struct {
	offer model.GiftOffer
	err   error
}

// giftChecked is why the gift may not be sent yet, empty when it may.
type giftChecked struct {
	option model.GiftOption
	reason string
	err    error
}

func newGiftSend(source model.ConversationStore, store model.GiftSender, me func() model.Profile, images *imageOps, invalidate func()) *giftSend {
	page := &chatPage{source: source, media: chatmedia.New(source, invalidate), images: images, invalidate: invalidate, rows: map[model.MessageID]*messageRow{},
		linkSite: checkbox.NewCheckboxes([]string{"site"}, nil, nil)}
	return &giftSend{store: store, me: me, invalidate: invalidate, page: page}
}

// shown tells whether a dialog is over the window, which then takes no input.
func (g *giftSend) shown() bool { return g != nil && (g.modal.Shown() || g.order.modal.Shown()) }

// open shows the gifts chat takes.
func (g *giftSend) open(chat model.Chat) {
	g.chat = chat
	g.offer, g.loaded, g.err = model.GiftOffer{}, false, nil
	g.tab, g.tabs, g.cards = 0, tabRow{}, map[string]*surface{}
	g.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	g.checks = nil
	g.modal.Open()
	g.load()
}

// load asks for the gifts, off the frame.
func (g *giftSend) load() {
	if g.stop != nil {
		g.stop()
	}
	ctx, cancel := context.WithTimeout(context.Background(), giftOfferTimeout)
	offers := make(chan giftOffered, 1)
	g.offers, g.stop, g.err = offers, cancel, nil
	store, chat, invalidate := g.store, g.chat.ID, g.invalidate
	go func() {
		defer crash.Recover("gifts to send", func(e *crash.Panic) {
			offers <- giftOffered{err: e}
			invalidate()
		})
		defer cancel()
		offer, err := store.GiftOffer(ctx, chat)
		offers <- giftOffered{offer, err}
		invalidate()
	}()
}

// dismiss drops the dialogs at once. A payment going on goes on, and what
// became of it is told over the window.
func (g *giftSend) dismiss() {
	if g.stop != nil {
		g.stop()
		g.stop = nil
	}
	g.offers, g.checks, g.buying, g.bought = nil, nil, false, false
	g.modal.Hide()
	g.order = giftOrderDialog{}
	g.page.link = ""
	g.page.media.Release()
}

// starsShop is where Telegram sells Stars: Fragment, a site the client
// trusts, whose page logs in with the account in the browser of the Mini Apps
// (App.openTrustedSite); a site not trusted is asked about first.
const starsShop = "https://fragment.com/stars/buy"

// buyStars opens the page that sells Stars.
func (g *giftSend) buyStars() {
	g.buying = true
	g.page.askLink(starsShop)
}

// returned asks for the balance again when the window has the focus back
// from the page that sells Stars.
func (g *giftSend) returned() {
	if g == nil || !g.buying || !g.shown() || g.order.paying {
		return
	}
	g.buying, g.bought = false, true
	g.load()
}

// recoverFrame closes the dialogs whose layout panicked.
func (g *giftSend) recoverFrame() bool {
	if g == nil || !g.layingOut {
		return false
	}
	g.layingOut = false
	g.dismiss()
	return true
}

// options are the gifts of the tab shown.
func (g *giftSend) options() []model.GiftOption {
	if g.tab == 0 {
		return g.offer.Options
	}
	return giftCollectibles(g.offer.Options)
}

// giftCollectibles are the gifts to be made unique ones, as Telegram
// Desktop's tab of collectibles has them.
func giftCollectibles(all []model.GiftOption) []model.GiftOption {
	var out []model.GiftOption
	for _, o := range all {
		if o.Gift.Limited() && o.UpgradeStars > 0 && !o.Gone() {
			out = append(out, o)
		}
	}
	return out
}

// drain takes what came for the dialogs.
func (g *giftSend) drain(l localization.Catalog) {
	select {
	case r := <-g.offers:
		g.offers, g.stop = nil, nil
		if r.err != nil && g.loaded {
			// The gifts shown stay: they were asked for again after a
			// refusal.
			break
		}
		g.offer, g.err, g.loaded = r.offer, r.err, r.err == nil
		if d := &g.order; g.bought && d.short && r.offer.BalanceKnown && r.offer.Balance >= g.orderPrice() {
			// The Stars missing are there now.
			d.short, d.note = false, ""
		}
		g.bought = false
		if g.loaded && len(giftCollectibles(g.offer.Options)) == 0 {
			g.tab = 0
		}
	default:
	}
	select {
	case r := <-g.checks:
		g.checks = nil
		switch {
		case !g.modal.Shown() || g.modal.closing:
		case r.err != nil:
			g.modal.Toast(mediaErrorText(r.err))
		case r.reason != "":
			g.modal.Toast(r.reason)
		default:
			g.choose(r.option)
		}
	default:
	}
	select {
	case r := <-g.paid:
		g.paid = nil
		g.settle(r, l)
	default:
	}
}

// refusedText is that the peer takes no gifts.
func (g *giftSend) refusedText(l localization.Catalog) string {
	if g.chat.Kind == model.KindChannel {
		return l.T("gift_send.refused_channel")
	}
	return l.T("gift_send.refused")
}

// pick takes a click on a gift: why it cannot be sent, or the dialog that
// sends it. The reasons go in Telegram Desktop's order.
func (g *giftSend) pick(o model.GiftOption, l localization.Catalog, now time.Time) {
	switch {
	case o.Gone():
		text := l.Count("gift_send.sold_out_all", o.Gift.Total, nil)
		if !o.LastSale.IsZero() {
			text += " " + l.Format("gift_send.sold_out_last", map[string]string{"date": o.LastSale.Local().Format("02.01.2006")})
		}
		g.modal.Toast(text)
	case o.RequirePremium && !g.offer.Premium:
		g.modal.Toast(l.T("gift_send.premium_needed"))
	case o.PerUserTotal > 0 && o.PerUserRemains <= 0:
		g.modal.Toast(l.Count("gift_send.finished", o.PerUserTotal, nil))
	case o.LockedUntil.After(now):
		g.check(o)
	default:
		g.choose(o)
	}
}

// check asks Telegram whether a gift locked until a date may be sent.
func (g *giftSend) check(o model.GiftOption) {
	if g.checks != nil {
		return
	}
	checks := make(chan giftChecked, 1)
	g.checks = checks
	store, invalidate := g.store, g.invalidate
	go func() {
		defer crash.Recover("check gift", func(e *crash.Panic) {
			checks <- giftChecked{option: o, err: e}
			invalidate()
		})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		reason, err := store.CheckGift(ctx, o)
		checks <- giftChecked{o, reason, err}
		invalidate()
	}()
}

// layout draws the dialogs over the window.
func (g *giftSend) layout(gtx layout.Context, l localization.Catalog, animate bool) {
	if g == nil {
		return
	}
	g.drain(l)
	if !g.shown() {
		return
	}
	g.layingOut = true
	// The dialog on top takes Escape first; the one under it, no input.
	under := gtx
	if g.order.modal.Shown() {
		under = gtx.Disabled()
	}
	g.update(under, l)
	wasShown := g.modal.Shown()
	shown := g.modal.Layout(under, false, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(giftSendWidth)), min(gtx.Constraints.Max.Y, gtx.Dp(giftSendHeight)))
		gtx.Constraints = layout.Exact(size)
		return g.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			// Under the other dialog, the pictures stand still.
			return g.layoutGifts(gtx, l, animate && !g.order.modal.Shown())
		}, 0)
	})
	if g.order.modal.Shown() {
		over := gtx
		if g.page.link != "" {
			g.page.linkModal.Update(gtx, false)
			over = gtx.Disabled()
		}
		g.layoutOrder(over, l, animate)
	}
	if g.page.link != "" {
		g.page.linkDialog(gtx, l)
	}
	if wasShown && !shown && !g.order.modal.Shown() {
		g.dismiss()
	}
	g.layingOut = false
}

func (g *giftSend) update(gtx layout.Context, l localization.Catalog) {
	if !g.modal.Shown() || g.modal.closing {
		return
	}
	if g.close.Clicked(gtx) {
		g.modal.Close()
	}
	if g.retry.Clicked(gtx) && g.err != nil && g.offers == nil {
		g.load()
	}
	if !g.loaded {
		return
	}
	if tab, ok := g.tabs.Clicked(gtx, g.tab, 2); ok {
		g.tab = tab
		g.list.Position = layout.Position{}
	}
	for _, o := range g.offer.Options {
		if c := g.cards[o.Gift.ID]; c != nil && c.Clicked(gtx) && !g.order.modal.Shown() {
			g.pick(o, l, gtx.Now)
		}
	}
}

// giftSendHead draws the header of a dialog: its title and its close button.
func giftSendHead(gtx layout.Context, title string, closer *surface, l localization.Catalog) layout.Dimensions {
	return layout.Inset{Left: giftSendPadding, Right: 8, Top: 8, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, title, token.TypestyleTitleLarge, scheme(gtx).Surface.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return navigationButton(gtx, closer, iconClear, l.T("viewer.close"))
			}),
		)
	})
}

// giftBalance draws how many Stars the account has.
func giftBalance(gtx layout.Context, balance int64, l localization.Catalog) layout.Dimensions {
	text := l.Format("gift_send.balance", map[string]string{"stars": l.Count("gift.stars", int(balance), nil)})
	return centeredLabel(gtx, text, token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 1)
}

func (g *giftSend) layoutGifts(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	sc := scheme(gtx)
	middle := func(gtx layout.Context, w layout.Widget) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return layout.UniformInset(24).Layout(gtx, w)
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return giftSendHead(gtx, l.T("gift_send.title"), &g.close, l)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			key := "gift_send.about"
			if g.chat.Kind == model.KindChannel {
				key = "gift_send.about_channel"
			}
			text := l.Format(key, map[string]string{"name": g.chat.Title})
			return layout.Inset{Left: giftSendPadding, Right: giftSendPadding, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, text, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 3)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !g.loaded || len(giftCollectibles(g.offer.Options)) == 0 {
				return layout.Dimensions{}
			}
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(44)))
			return g.tabs.Layout(gtx, []string{l.T("gift_send.tab_all"), l.T("gift_send.tab_collectibles")}, g.tab)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			told := ""
			switch {
			case g.err != nil:
				return middle(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return centeredLabel(gtx, mediaErrorText(g.err), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
						}),
						vspace(8),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return textButton(gtx, &g.retry, l.T("history.retry"))
						}),
					)
				})
			case !g.loaded:
				return middle(gtx, func(gtx layout.Context) layout.Dimensions { return g.loader.sized(gtx, l, 40) })
			case !g.offer.Taker.Offered || g.offer.Taker.TakesNothing():
				told = g.refusedText(l)
			case len(g.offer.Options) == 0:
				told = l.T("gift_send.empty")
			}
			if told != "" {
				return middle(gtx, func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, told, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				})
			}
			size := gtx.Constraints.Max
			defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
			g.tabs.Slide(gtx, image.Rectangle{Max: size}, func(gtx layout.Context) layout.Dimensions { return g.layoutGrid(gtx, l, animate) })
			return layout.Dimensions{Size: size}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !g.offer.BalanceKnown {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: 8, Bottom: 12, Left: giftSendPadding, Right: giftSendPadding}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return giftBalance(gtx, g.offer.Balance, l)
			})
		}),
	)
}

// layoutGrid draws the gifts of the tab shown.
func (g *giftSend) layoutGrid(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	options := g.options()
	side, gap := gtx.Dp(giftSendPadding), gtx.Dp(giftSendGap)
	width := max(1, (gtx.Constraints.Max.X-2*side-(giftSendColumns-1)*gap)/giftSendColumns)
	height := gtx.Dp(124)
	rows := (len(options) + giftSendColumns - 1) / giftSendColumns
	return g.list.Layout(gtx, rows, func(gtx layout.Context, row int) layout.Dimensions {
		for col := 0; col < giftSendColumns && row*giftSendColumns+col < len(options); col++ {
			o := options[row*giftSendColumns+col]
			at := image.Pt(side+col*(width+gap), gap/2)
			inRect(gtx, image.Rectangle{Min: at, Max: at.Add(image.Pt(width, height))}, func(gtx layout.Context) layout.Dimensions {
				return g.layoutCard(gtx, o, l, animate)
			})
		}
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, height+gap)}
	})
}

// giftOptionName names a gift to accessibility: Telegram gives few a title.
func giftOptionName(o model.GiftOption, l localization.Catalog) string {
	name := strings.TrimSpace(o.Gift.Title)
	if name == "" {
		name = l.T("gift.title")
	}
	return name + ", " + l.Count("gift.stars", int(o.Gift.Stars), nil)
}

// giftOptionRibbon is what the ribbon of a gift's card tells, empty for none.
func giftOptionRibbon(o model.GiftOption, l localization.Catalog) string {
	switch {
	case o.Gone():
		return l.T("gift_send.sold_out")
	case o.RequirePremium:
		return l.T("gift_send.premium")
	case o.Gift.Limited():
		return l.T("gift_send.limited")
	}
	return ""
}

// catalogGift is a gift of the catalog as a message its picture is drawn
// from: it is of no chat, which a key of zeros tells the store.
func catalogGift(o model.GiftOption) model.Message {
	gift := o.Gift
	return model.Message{Kind: model.MessageSticker, Media: gift.Sticker, Gift: &gift}
}

func (g *giftSend) layoutCard(gtx layout.Context, o model.GiftOption, l localization.Catalog, animate bool) layout.Dimensions {
	card := g.cards[o.Gift.ID]
	if card == nil {
		card = &surface{}
		g.cards[o.Gift.ID] = card
	}
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	radius := gtx.Dp(12)
	style := surfaceStyle{radius: radius, background: sc.SurfaceContainerHigh, content: sc.Surface.OnColor, button: giftOptionName(o, l)}
	return card.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		func() {
			if o.Gone() {
				defer paint.PushOpacity(gtx.Ops, .45).Pop()
			}
			art := min(gtx.Dp(76), size.X)
			inRect(gtx, image.Rect((size.X-art)/2, gtx.Dp(8), (size.X+art)/2, gtx.Dp(8)+art), func(gtx layout.Context) layout.Dimensions {
				g.page.drawGiftArt(gtx, catalogGift(o), card, animate, card.click.Hovered())
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
			bottom := gtx.Dp(28)
			inRect(gtx, image.Rect(0, size.Y-bottom-gtx.Dp(6), size.X, size.Y-gtx.Dp(6)), func(gtx layout.Context) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					return giftPrice(gtx, o.Gift.Stars)
				})
			})
		}()
		if text := giftOptionRibbon(o, l); text != "" {
			colors := sc.Primary
			switch {
			case o.Gone():
				colors = sc.Error
			case o.RequirePremium:
				colors = sc.Tertiary
			}
			giftRibbon(gtx, size, text, colors.Color, colors.OnColor, 76, 50)
		}
		return layout.Dimensions{Size: size}
	})
}

// giftPrice draws a price in Stars: the star and the number on a plate.
func giftPrice(gtx layout.Context, stars int64) layout.Dimensions {
	sc := scheme(gtx)
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 8, Right: 10, Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return premiumStarIcon(gtx, giftStarColor, 16) }),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, groupDigits(int(stars)), token.TypestyleLabelLarge, sc.Surface.OnColor, 1)
			}),
		)
	})
	call := macro.Stop()
	fillRounded(gtx, sc.Surface.Color, dims.Size, dims.Size.Y/2)
	call.Add(gtx.Ops)
	return dims
}

// giftRibbon is a ribbon of text, length long, across the top right corner of
// a card of size, which the caller clips; its upper edge meets the card's top
// about inset from the corner.
func giftRibbon(gtx layout.Context, size image.Point, text string, back, fg token.MatColor, length, inset unit.Dp) {
	ribbon := image.Pt(gtx.Dp(length), gtx.Dp(18))
	rgtx := gtx
	rgtx.Constraints = layout.Exact(ribbon)
	offset(rgtx, image.Pt(size.X-gtx.Dp(inset), -gtx.Dp(4)), func(gtx layout.Context) layout.Dimensions {
		defer op.Affine(f32.Affine2D{}.Rotate(f32.Point{}, math.Pi/4)).Push(gtx.Ops).Pop()
		fillRect(gtx, back, ribbon)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleLabelSmall, fg, 1)
		})
	})
}
