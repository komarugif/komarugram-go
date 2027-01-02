// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/checkbox"
	"gio-mw/widget/scroll"

	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

// The Gift Market is a section of the window, as Telegram Desktop's of the
// settings: the unique gifts others sell, in a grid under a search, the
// filters (gift_market_filter.go) and the currencies. A click on one opens
// its dialog, which sells it (gift_market_listing.go), over the whole window.

const (
	// marketWidth is how wide the grid gets, and marketCard how wide a card
	// is at least.
	marketWidth = unit.Dp(920)
	marketCard  = unit.Dp(156)
	marketGap   = unit.Dp(12)
	// marketSearchDelay is how long the search waits for the typing to end.
	marketSearchDelay = 500 * time.Millisecond
)

// giftMarketPage is the section, and the dialogs over the window it opens.
type giftMarketPage struct {
	store      model.GiftMarket
	me         func() model.Profile
	invalidate func()
	// page draws the gifts' pictures.
	page *chatPage
	// chats are those a gift may be bought for, taker what each takes as
	// known by now, askTaker asks it, and avatar draws them.
	chats    func() []model.Chat
	taker    func(int64) model.GiftTaker
	askTaker func(context.Context, int64) (model.GiftTaker, error)
	avatar   avatarLayout
	// openWallet opens the account's wallet, nil where it has none.
	openWallet func(layout.Context)

	filter model.GiftMarketFilter
	// shown is what the listings came for.
	shown       model.GiftMarketFilter
	listings    []model.GiftListing
	next        string
	count       int
	unlisted    int
	attributes  [model.GiftAttributeKinds][]model.GiftAttribute
	collections []model.GiftCollection
	balances    model.GiftBalances
	opened      bool
	loaded      bool
	err         error
	// first brings the listings of the filter, more the page after them;
	// each has the call that drops it.
	first, more         <-chan privacyResult[model.GiftMarketPage]
	stopFirst, stopMore context.CancelFunc
	moreErr             error
	catalog             <-chan privacyResult[[]model.GiftCollection]
	money               <-chan privacyResult[model.GiftBalances]

	search widget.Editor
	clear  searchClear
	// query is what the search has, since typed.
	query   string
	typed   time.Time
	list    scroll.List
	chips   scroll.List
	buttons [marketChips]folderChip
	cards   map[string]*marketRow
	frame   uint64
	// headHeight is how high what is over the chips is.
	headHeight int
	retry      surface
	view       surface
	loader     loadingIndicator
	toast      toast

	sort   marketSortMenu
	picker marketPicker
	// listing is the dialog of a gift, and buying those that pay for it and
	// choose who it is for.
	listing *giftDialog
	buying  giftBuying
	// layingOut tells RecoverFrame that a panic was in these dialogs.
	layingOut bool
}

// The chips over the grid.
const (
	chipSort = iota
	chipCollection
	chipModel
	chipBackdrop
	chipSymbol
	chipAny
	chipStars
	chipGrams
	marketChips
)

// marketRow is what a card of the grid keeps.
type marketRow struct {
	gift  giftRow
	hover wdk.ColorTween
}

func newGiftMarketPage(source model.ConversationStore, store model.GiftMarket, me func() model.Profile, images *imageOps, invalidate func()) *giftMarketPage {
	page := &chatPage{source: source, media: chatmedia.New(source, invalidate), images: images, invalidate: invalidate, rows: map[model.MessageID]*messageRow{},
		linkSite: checkbox.NewCheckboxes([]string{"site"}, nil, nil)}
	return &giftMarketPage{store: store, me: me, invalidate: invalidate, page: page, cards: map[string]*marketRow{},
		search: widget.Editor{SingleLine: true, Submit: true},
		list:   scroll.List{List: layout.List{Axis: layout.Vertical}}, chips: scroll.List{List: layout.List{Axis: layout.Horizontal}}}
}

// open asks for the listings again, as the section is entered: what was for
// sale a while ago may be sold.
func (p *giftMarketPage) open() {
	if !p.opened {
		p.opened = true
		p.filter.Currency = p.store.GiftMarketTerms().Currency
	}
	p.catalog, _ = privacyRequest(p.invalidate, p.store.GiftCollections)
	p.askBalances()
	p.reload()
}

func (p *giftMarketPage) askBalances() {
	p.money, _ = privacyRequest(p.invalidate, func(ctx context.Context) (model.GiftBalances, error) { return p.store.GiftBalances(ctx), nil })
}

// leave drops what the section waits for and its dialogs, but a payment going
// on, which goes on.
func (p *giftMarketPage) leave() {
	if p == nil {
		return
	}
	p.stop()
	p.sort.open = false
	p.picker.modal.Hide()
	p.listing = nil
	p.buying.dismiss()
	p.page.link = ""
	p.page.media.Release()
	p.cards = map[string]*marketRow{}
}

func (p *giftMarketPage) stop() {
	for _, stop := range []context.CancelFunc{p.stopFirst, p.stopMore} {
		if stop != nil {
			stop()
		}
	}
	p.first, p.more, p.stopFirst, p.stopMore = nil, nil, nil, nil
}

// reload asks for the first page of the filter; the listings shown stay till
// it comes.
func (p *giftMarketPage) reload() {
	p.stop()
	p.err, p.moreErr = nil, nil
	filter := p.filter
	p.first, p.stopFirst = privacyRequest(p.invalidate, func(ctx context.Context) (model.GiftMarketPage, error) {
		return p.store.GiftListings(ctx, filter, "")
	})
}

// loadMore asks for the page after those shown.
func (p *giftMarketPage) loadMore() {
	if p.more != nil || p.first != nil || p.next == "" || p.moreErr != nil {
		return
	}
	filter, next := p.shown, p.next
	p.more, p.stopMore = privacyRequest(p.invalidate, func(ctx context.Context) (model.GiftMarketPage, error) {
		return p.store.GiftListings(ctx, filter, next)
	})
}

// apply shows the listings of another filter.
func (p *giftMarketPage) apply(f model.GiftMarketFilter) {
	if !f.SameCollections(p.filter) {
		// The attributes are of the collections before.
		p.attributes = [model.GiftAttributeKinds][]model.GiftAttribute{}
	}
	p.filter = f
	p.reload()
}

// take takes what came.
func (p *giftMarketPage) take() {
	select {
	case r := <-p.first:
		p.first, p.stopFirst = nil, nil
		if p.err = r.err; r.err != nil {
			p.listings, p.next, p.count, p.unlisted, p.loaded = nil, "", 0, 0, false
			break
		}
		p.loaded, p.shown = true, p.filter
		p.listings, p.next, p.count, p.unlisted = r.value.Listings, r.value.Next, r.value.Count, r.value.Unlisted
		if !p.shown.Unlisted {
			p.attributes = r.value.Attributes
		}
		p.list.Position = layout.Position{}
	default:
	}
	select {
	case r := <-p.more:
		p.more, p.stopMore = nil, nil
		if p.moreErr = r.err; r.err != nil {
			break
		}
		// Sold or listed meanwhile, a gift may come twice.
		known := map[string]bool{}
		for _, g := range p.listings {
			known[g.Gift.Slug] = true
		}
		for _, g := range r.value.Listings {
			if !known[g.Gift.Slug] {
				p.listings = append(p.listings, g)
			}
		}
		p.next = r.value.Next
		if r.value.Count > 0 {
			p.count = r.value.Count
		}
		p.unlisted = r.value.Unlisted
	default:
	}
	select {
	case r := <-p.catalog:
		if p.catalog = nil; r.err == nil {
			p.collections = r.value
		}
	default:
	}
	select {
	case r := <-p.money:
		if p.money = nil; r.err == nil {
			p.balances = r.value
		}
	default:
	}
}

// gone takes the gift of slug out of the listings: it is sold.
func (p *giftMarketPage) gone(slug string) {
	kept := make([]model.GiftListing, 0, len(p.listings))
	for _, g := range p.listings {
		if g.Gift.Slug != slug {
			kept = append(kept, g)
		}
	}
	if len(kept) < len(p.listings) {
		p.count = max(0, p.count-1)
	}
	p.listings = kept
}

// dialogShown tells whether a dialog of the market is over the window.
func (p *giftMarketPage) dialogShown() bool {
	return p != nil && (p.listing != nil || p.picker.modal.Shown() || p.buying.shown())
}

// Update takes the input of the page.
func (p *giftMarketPage) Update(gtx layout.Context, l localization.Catalog) {
	p.take()
	p.sort.update(gtx, p)
	if p.dialogShown() {
		return
	}
	submitted := false
	for {
		ev, ok := p.search.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
	p.clear.update(gtx, &p.search)
	query := strings.TrimSpace(p.search.Text())
	if query != p.query {
		p.query, p.typed = query, gtx.Now
	}
	if query == p.filter.Query {
		// Nothing new to look for.
	} else if at := p.typed.Add(marketSearchDelay); submitted || query == "" || !gtx.Now.Before(at) {
		f := p.filter
		f.Query, f.Unlisted = query, false
		p.apply(f)
	} else {
		gtx.Execute(op.InvalidateCmd{At: at})
	}
	for i := range p.buttons {
		if p.buttons[i].Clicked(gtx) {
			p.press(gtx, i)
		}
	}
	if p.retry.Clicked(gtx) {
		if p.err != nil {
			p.reload()
		} else {
			p.moreErr = nil
			p.loadMore()
		}
	}
	if p.view.Clicked(gtx) && p.first == nil {
		f := p.shown
		f.Unlisted = !f.Unlisted
		p.apply(f)
	}
	for _, g := range p.listings {
		if r := p.cards[g.Gift.Slug]; r != nil && r.gift.click.Clicked(gtx) {
			p.openListing(g)
		}
	}
}

// press takes a click on chip i.
func (p *giftMarketPage) press(gtx layout.Context, i int) {
	switch i {
	case chipSort:
		p.sort.show(gtx)
	case chipCollection:
		p.picker.openCollections(p)
	case chipModel, chipBackdrop, chipSymbol:
		p.picker.openAttributes(p, model.GiftAttributeKind(i-chipModel))
	default:
		f := p.filter
		f.Currency, f.Unlisted = model.GiftMarketCurrency(i-chipAny), false
		if f.Currency != p.filter.Currency || p.filter.Unlisted {
			p.apply(f)
		}
	}
}

// Layout draws the section.
func (p *giftMarketPage) Layout(gtx layout.Context, l localization.Catalog, private, animate bool) layout.Dimensions {
	size := gtx.Constraints.Max
	fillRect(gtx, scheme(gtx).SurfaceContainerLow, size)
	p.frame++
	side := max(gtx.Dp(16), (size.X-gtx.Dp(marketWidth))/2)
	body := gtx
	if p.sort.open {
		body = body.Disabled()
	}
	layout.Flex{Axis: layout.Vertical}.Layout(body,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			dims := inMarketColumn(gtx, side, func(gtx layout.Context) layout.Dimensions { return p.layoutHead(gtx, l, private) })
			p.headHeight = dims.Size.Y
			return dims
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutChips(gtx, l, side) }),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			area := gtx.Constraints.Max
			defer clip.Rect{Max: area}.Push(gtx.Ops).Pop()
			p.layoutBody(gtx, l, side, animate)
			p.toast.Layout(gtx, image.Rectangle{Max: area})
			return layout.Dimensions{Size: area}
		}),
	)
	p.sort.layout(gtx, l, p)
	return layout.Dimensions{Size: size}
}

func inMarketColumn(gtx layout.Context, side int, w layout.Widget) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, 0)
	gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-2*side)
	gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
	size.Y = offset(gtx, image.Pt(side, 0), w).Size.Y
	return layout.Dimensions{Size: size}
}

// countText is how many gifts the filter found, empty while it is not known.
func (p *giftMarketPage) countText(l localization.Catalog) string {
	switch {
	case !p.loaded || p.first != nil:
		return l.T("composer.loading")
	case p.shown.Unlisted:
		return l.T("gift_market.unlisted_title")
	case p.count == 0:
		return l.T("gift_market.count_none")
	}
	return l.Count("gift_market.count", p.count, nil)
}

// layoutHead draws the title with the count, what the account has, and the
// search.
func (p *giftMarketPage) layoutHead(gtx layout.Context, l localization.Catalog, private bool) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Inset{Top: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, l.T("nav.gift_market"), token.TypestyleHeadlineSmall, sc.Surface.OnColor, 1)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								text := p.countText(l)
								if p.err != nil {
									text = ""
								}
								return label(gtx, text, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if private {
							return layout.Dimensions{}
						}
						return p.layoutBalances(gtx, l)
					}),
				)
			}),
			vspace(10),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(searchFieldHeight)))
				return layoutSearchFieldHint(gtx, &p.search, &p.clear, l.T("gift_market.search"), l)
			}),
		)
	})
}

// layoutBalances draws the Stars and the Grams Telegram keeps for the
// account, one under the other.
func (p *giftMarketPage) layoutBalances(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	var rows []layout.FlexChild
	add := func(known bool, payment model.GiftPayment, amount int64) {
		if known {
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return marketAmount(gtx, payment, amount, token.TypestyleLabelLarge, scheme(gtx).Surface.OnColor, l)
			}))
		}
	}
	add(p.balances.StarsKnown, model.PayStars, p.balances.Stars)
	add(p.balances.GramsKnown, model.PayGramBalance, int64(p.balances.Nanograms))
	if len(rows) == 0 {
		return layout.Dimensions{}
	}
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx, rows...)
}

// marketNumber is an amount as its currency is written: whole Stars, or Grams
// with what of their fraction is not zeros.
func marketNumber(payment model.GiftPayment, amount int64) string {
	if !payment.Grams() {
		return settingrules.GroupDigits(int(amount))
	}
	const gram = 1_000_000_000
	_, fraction := walletGrams(uint64(amount))
	if amount%gram == 0 {
		fraction = ""
	}
	return settingrules.GroupDigits(int(amount/gram)) + fraction
}

// marketCost is an amount in words, for a sentence or a button.
func marketCost(payment model.GiftPayment, amount int64, l localization.Catalog) string {
	if payment.Grams() {
		return l.Format("gift_market.grams", map[string]string{"amount": marketNumber(payment, amount)})
	}
	return l.Count("service.gift_for_stars", int(amount), nil)
}

// marketAmount draws an amount after the mark of its currency.
func marketAmount(gtx layout.Context, payment model.GiftPayment, amount int64, style token.Typestyle, color token.MatColor, l localization.Catalog) layout.Dimensions {
	semantic.LabelOp(marketCost(payment, amount, l)).Add(gtx.Ops)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !payment.Grams() {
				return premiumStarIcon(gtx, giftStarColor, 16)
			}
			px := gtx.Dp(16)
			return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return walletGem(gtx, marketGramColor) })
		}),
		layout.Rigid(layout.Spacer{Width: 4}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, marketNumber(payment, amount), style, color, 1)
		}),
	)
}

// marketGramColor is the blue of the gem before a price.
var marketGramColor = token.NewMatColorFromHexRGB(0x2f8fe0)

// chipTitle is what chip i says, and whether it is selected; shown is false
// for one there is nothing to choose with.
func (p *giftMarketPage) chipTitle(i int, l localization.Catalog) (title string, selected, shown bool) {
	terms := p.store.GiftMarketTerms()
	f := p.filter
	switch i {
	case chipSort:
		return marketSortTitle(f.Sort, l), false, !f.Unlisted
	case chipCollection:
		switch n := len(f.Collections); {
		case n == 1:
			for _, c := range p.collections {
				if c.ID == f.Collections[0] && c.Title != "" {
					return c.Title, true, true
				}
			}
			fallthrough
		case n > 1:
			return l.Count("gift_market.collections", n, nil), true, true
		}
		return l.T("gift_market.collection"), false, len(p.collections) > 0
	case chipModel, chipBackdrop, chipSymbol:
		kind := model.GiftAttributeKind(i - chipModel)
		name := marketKindKeys[kind]
		chosen := f.Chosen(kind)
		if len(chosen) == 1 {
			for _, a := range p.attributes[kind] {
				if a.GiftAttributeID == chosen[0] {
					return a.Name, true, true
				}
			}
		}
		if len(chosen) > 0 {
			return l.Count("gift_market."+name+"s", len(chosen), nil), true, true
		}
		return l.T("gift_market." + name), false, len(p.attributes[kind]) > 0
	}
	currency := model.GiftMarketCurrency(i - chipAny)
	key := [...]string{"gift_market.any", "gift_market.for_stars", "gift_market.for_grams"}[currency]
	return l.T(key), f.Currency == currency && !f.Unlisted, terms.Stars && terms.Grams
}

// marketKindKeys name the kinds of attributes in the keys of the texts.
var marketKindKeys = [model.GiftAttributeKinds]string{model.GiftModels: "model", model.GiftBackdrops: "backdrop", model.GiftSymbols: "symbol"}

func (p *giftMarketPage) layoutChips(gtx layout.Context, l localization.Catalog, side int) layout.Dimensions {
	var shown []int
	for i := range p.buttons {
		if _, _, ok := p.chipTitle(i, l); ok {
			shown = append(shown, i)
		}
	}
	height := gtx.Dp(folderChipHeight)
	top, bottom := gtx.Dp(8), gtx.Dp(8)
	size := image.Pt(gtx.Constraints.Max.X, top+height+bottom)
	inRect(gtx, image.Rect(0, top, size.X, top+height), func(gtx layout.Context) layout.Dimensions {
		return p.chips.Layout(gtx, len(shown), func(gtx layout.Context, k int) layout.Dimensions {
			i := shown[k]
			left, right := 0, gtx.Dp(folderChipGap)
			if k == 0 {
				left = side - gtx.Dp(folderChipPadding)
			}
			if k == len(shown)-1 {
				right = side
			}
			if i == chipAny {
				// The currencies are apart from the filters.
				left = gtx.Dp(16)
			}
			title, selected, _ := p.chipTitle(i, l)
			gtx.Constraints.Min = image.Point{}
			dims := offset(gtx, image.Pt(left, 0), func(gtx layout.Context) layout.Dimensions {
				return p.buttons[i].Layout(gtx, title, selected, 0)
			})
			return layout.Dimensions{Size: image.Pt(left+dims.Size.X+right, height)}
		})
	})
	if p.chips.Position.First == 0 {
		p.sort.at.X = side - gtx.Dp(folderChipPadding) - p.chips.Position.Offset
	}
	p.sort.at.Y = p.headHeight + top + height
	return layout.Dimensions{Size: size}
}

// layoutBody draws the grid, or what there is in place of it.
func (p *giftMarketPage) layoutBody(gtx layout.Context, l localization.Catalog, side int, animate bool) {
	sc := scheme(gtx)
	middle := func(children ...layout.FlexChild) {
		gtx := gtx
		gtx.Constraints.Min = gtx.Constraints.Max
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return layout.UniformInset(24).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, children...)
			})
		})
	}
	text := func(text string, style token.Typestyle, color token.MatColor) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions { return centeredLabel(gtx, text, style, color, 0) })
	}
	switch {
	case p.err != nil:
		middle(text(mediaErrorText(p.err), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor), vspace(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &p.retry, l.T("history.retry")) }))
		return
	case !p.loaded || p.first != nil && len(p.listings) == 0:
		middle(layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.loader.sized(gtx, l, 40) }))
		return
	case len(p.listings) == 0:
		children := []layout.FlexChild{text(l.T("gift_market.no_matches"), token.TypestyleTitleMedium, sc.Surface.OnColor)}
		if p.footer() {
			children = append(children, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutUnlisted(gtx, l) }))
		}
		middle(children...)
		return
	}
	gap := gtx.Dp(marketGap)
	width := max(1, gtx.Constraints.Max.X-2*side)
	cols := max(2, (width+gap)/(gtx.Dp(marketCard)+gap))
	w := max(1, (width-gap*(cols-1))/cols)
	h := w + gtx.Dp(20)
	rows := (len(p.listings) + cols - 1) / cols
	if p.first != nil {
		// The listings of the filter before, till those of this one come.
		gtx = gtx.Disabled()
	}
	p.list.Layout(gtx, rows+1, func(gtx layout.Context, i int) layout.Dimensions {
		if i == rows {
			return layout.Inset{Top: 8, Bottom: 24, Left: 24, Right: 24}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					return p.layoutEnd(gtx, l)
				})
			})
		}
		for j := 0; j < cols && i*cols+j < len(p.listings); j++ {
			g := p.listings[i*cols+j]
			at := image.Pt(side+j*(w+gap), gap/2)
			inRect(gtx, image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}, func(gtx layout.Context) layout.Dimensions {
				return p.layoutCard(gtx, g, l, animate)
			})
		}
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h+gap)}
	})
	if p.list.Position.First+p.list.Position.Count >= rows-2 {
		p.loadMore()
	}
	p.trimCards()
}

// trimCards drops the pictures of the cards not drawn of late.
func (p *giftMarketPage) trimCards() {
	if len(p.cards) <= 160 {
		return
	}
	for slug, r := range p.cards {
		if r.gift.seen+60 < p.frame {
			delete(p.cards, slug)
		}
	}
}

// footer tells whether there is something to say of the gifts not for sale.
func (p *giftMarketPage) footer() bool {
	return p.shown.Unlisted || p.unlisted > 0 && p.next == ""
}

// layoutEnd draws what is under the last card.
func (p *giftMarketPage) layoutEnd(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	switch {
	case p.moreErr != nil:
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, mediaErrorText(p.moreErr), token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 0)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &p.retry, l.T("history.retry")) }),
		)
	case p.more != nil || p.next != "":
		return p.loader.sized(gtx, l, 32)
	case p.footer():
		return p.layoutUnlisted(gtx, l)
	}
	return layout.Dimensions{}
}

// layoutUnlisted tells of the gifts that are not for sale, with the way to
// them, and back to the listings.
func (p *giftMarketPage) layoutUnlisted(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	action := "gift_market.unlisted_back"
	var children []layout.FlexChild
	if !p.shown.Unlisted {
		key := "gift_market.unlisted_more"
		if len(p.listings) == 0 {
			key = "gift_market.unlisted"
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centeredLabel(gtx, l.Count(key, p.unlisted, nil), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
		}))
		action = "gift_market.unlisted_view"
		if !p.shown.ShowsUnlisted() {
			action = ""
		}
	}
	if action != "" {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &p.view, l.T(action)) }))
	}
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, children...)
}

// listingName names a gift to accessibility, with its price.
func listingName(g model.GiftListing, l localization.Catalog) string {
	name := giftFullName(g.Gift)
	if ways := g.Payments(); len(ways) > 0 {
		name += ", " + marketCost(ways[0], g.Price(ways[0]), l)
	}
	return name
}

// giftFullName is a unique gift's title with its number.
func giftFullName(g model.Gift) string { return g.Title + " #" + settingrules.GroupDigits(g.Number) }

// layoutCard draws a gift of the grid: its card, with the price at the bottom.
func (p *giftMarketPage) layoutCard(gtx layout.Context, g model.GiftListing, l localization.Catalog, animate bool) layout.Dimensions {
	r := p.cards[g.Gift.Slug]
	if r == nil {
		r = &marketRow{}
		p.cards[g.Gift.Slug] = r
	}
	r.gift.seen = p.frame
	size, radius := gtx.Constraints.Max, gtx.Dp(12)
	click := &r.gift.click
	return clickTarget(gtx, click, radius, func(gtx layout.Context) layout.Dimensions {
		wdk.Semantic{Class: semantic.Button, Label: listingName(g, l)}.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		p.page.drawGiftCard(gtx, &r.gift, g.Message(), click.Hovered(), gtx.Dp(12), animate)
		ways := g.Payments()
		plate := gtx.Dp(30)
		inRect(gtx, image.Rect(0, size.Y-plate-gtx.Dp(8), size.X, size.Y-gtx.Dp(8)), func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return p.layoutCardPrice(gtx, ways, g, l)
			})
		})
		layer := scheme(gtx).Surface.OnColor.SetOpacity(0)
		if click.Hovered() {
			layer = scheme(gtx).Surface.OnColor.SetOpacity(token.OpacityLevel2)
		}
		r.hover.Duration = token.DurationShort3
		if col := r.hover.Animate(gtx, layer); col.A > 0 {
			fillRect(gtx, col, size)
		}
		return layout.Dimensions{Size: size}
	})
}

// layoutCardPrice is the plate with what the gift is sold for first, or that
// it is not.
func (p *giftMarketPage) layoutCardPrice(gtx layout.Context, ways []model.GiftPayment, g model.GiftListing, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 10, Right: 12, Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if len(ways) == 0 {
			return label(gtx, l.T("gift_market.unlisted_mark"), token.TypestyleLabelMedium, sc.SurfaceVariant.OnColor, 1)
		}
		return marketAmount(gtx, ways[0], g.Price(ways[0]), token.TypestyleLabelLarge, sc.Surface.OnColor, l)
	})
	call := macro.Stop()
	fillRounded(gtx, sc.Surface.Color, dims.Size, dims.Size.Y/2)
	call.Add(gtx.Ops)
	return dims
}

// layoutDialogs draws the market's dialogs over the whole window.
func (p *giftMarketPage) layoutDialogs(gtx layout.Context, l localization.Catalog, animate bool) {
	if p == nil {
		return
	}
	p.buying.take(p, l)
	if !p.dialogShown() && p.page.link == "" {
		return
	}
	p.layingOut = true
	if f, ok := p.picker.layout(gtx, p, l, animate); ok {
		p.apply(f)
	}
	over := p.buying.shown()
	if d := p.listing; d != nil {
		under := gtx
		if over {
			under = gtx.Disabled()
		}
		if p.updateListing(under, d, l) || !d.layout(under, p.page, l, animate && !over) {
			p.listing = nil
		}
	}
	if over {
		top := gtx
		if p.page.link != "" {
			p.page.linkModal.Update(gtx, false)
			top = gtx.Disabled()
		}
		p.buying.layout(top, p, l, animate)
	}
	if p.page.link != "" {
		p.page.linkDialog(gtx, l)
	}
	p.layingOut = false
}

// returned asks for the balances again when the window has the focus back, as
// from the page that sells Stars: what was too little may be enough by now.
func (p *giftMarketPage) returned() {
	if p == nil || !p.buying.modal.Shown() || p.buying.paid != nil {
		return
	}
	if p.buying.payment() == model.PayStars {
		p.buying.short = false
	}
	p.askBalances()
}

// recoverFrame closes the dialogs whose layout panicked.
func (p *giftMarketPage) recoverFrame() bool {
	if p == nil || !p.layingOut {
		return false
	}
	p.layingOut = false
	p.picker.modal.Hide()
	p.listing = nil
	p.buying.dismiss()
	p.page.link = ""
	return true
}
