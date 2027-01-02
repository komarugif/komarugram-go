// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"crypto/rand"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

var _ model.GiftMarket = (*Store)(nil)

// demoMarket is what others sell in the demo, and the Grams Telegram keeps for
// its account: nothing reaches Telegram, and nothing is paid.
type demoMarket struct {
	open     bool
	listings []demoListing
	grams    uint64
	// raised is set once the price of demoRaisedListing went up.
	raised bool
	quote  model.GiftWalletQuote
}

type demoListing struct {
	model.GiftListing
	collection string
	attributes [model.GiftAttributeKinds]int64
}

const (
	// demoRaisedListing is the listing whose price goes up as it is first
	// bought, for the buyer to agree to the new one.
	demoRaisedListing = "DemoCap-104"
	demoMarketPage    = 18
	demoMarketFee     = 4_317_205
	demoMarketGas     = 50_000_000
)

var (
	demoCollections = []struct{ id, title, slug string }{{"203", "Плюшевый мишка", "DemoBear"}, {"202", "Кепка", "DemoCap"}, {"201", "Кольцо", "DemoRing"}}
	demoModels      = []struct {
		name   string
		rarity int
	}{{"Космонавт", 12}, {"Полярник", 20}, {"Золотой", model.RarityLegendary}, {"Карамель", 15}, {"Полночь", model.RarityRare}}
	demoSymbols   = []string{"Звезда", "Якорь", "Клевер", "Молния"}
	demoBackdrops = []struct {
		name                        string
		center, edge, pattern, text uint32
	}{
		{"Сапфир", 0x5b8fd6, 0x2a4d8c, 0x1b3366, 0xc8dcff},
		{"Мята", 0x7fd0a8, 0x2f7d5b, 0x1d5a3f, 0xd5ffe9},
		{"Закат", 0xf0a06a, 0xb0493a, 0x7c2b25, 0xffe3d0},
		{"Лаванда", 0xbba2e0, 0x765caa, 0xe5cfff, 0xffffff},
		{"Уголь", 0x6b6f78, 0x2c2f36, 0x17191d, 0xdfe3ea},
	}
)

// market is the demo's market, opened when first asked for; s.mu is held.
func (s *Store) market() *demoMarket {
	m := &s.giftResale
	if m.open {
		return m
	}
	*m = demoMarket{open: true, grams: 25_000_000_000}
	sticker := &model.MessageMedia{ID: "demo/tgs", MIMEType: "application/x-tgsticker", Width: 512, Height: 512, StickerSet: demoSetRef(1)}
	for i := range 45 {
		c, kind := demoCollections[i%3], i%len(demoModels)
		symbol, backdrop := i%len(demoSymbols), i*2%len(demoBackdrops)
		b := demoBackdrops[backdrop]
		number := 100 + i*i%61*7 + i
		if i == 4 {
			number = 104
		}
		g := model.Gift{ID: strconv.Itoa(9000 + i), Title: c.title, Slug: fmt.Sprintf("%s-%d", c.slug, number), Number: number, Unique: true,
			Issued: 3000 + 100*(i%3), Total: 5000, Model: demoModels[kind].name, ModelRarity: demoModels[kind].rarity,
			Symbol: demoSymbols[symbol], SymbolRarity: 8 + symbol, Backdrop: b.name, BackdropRarity: 15 + backdrop, HasBackdrop: true,
			CenterColor: b.center, EdgeColor: b.edge, PatternColor: b.pattern, TextColor: b.text, Sticker: sticker, Pattern: sticker,
			OwnerID: 2, OwnerPeer: "Анна Смирнова"}
		l := demoListing{collection: c.id, GiftListing: model.GiftListing{Gift: g}}
		l.attributes = [...]int64{model.GiftModels: int64(c.id[2])*10 + int64(kind), model.GiftBackdrops: int64(backdrop), model.GiftSymbols: int64(symbol)}
		stars := int64(150 + i*i*i%997*4)
		grams := uint64(stars) * 8_250_000
		switch i % 6 {
		case 0, 4:
			l.Stars = stars
		case 1:
			l.Stars, l.Nanograms = stars, grams
		case 2:
			l.Nanograms, l.GramsOnly = grams, true
		case 3:
			l.Nanograms, l.OnChain = 300_000_000+uint64(i)*41_000_000, true
			l.Gift.OwnerID, l.Gift.OwnerPeer = 0, ""
			l.Gift.OwnerAddress, l.Gift.GiftAddress = demoWalletAddresses[0].Address, demoWalletAddresses[1].Address
		case 5:
			l.Nanograms, l.OnChain, l.FixedSale = 250_000_000+uint64(i)*17_000_000, true, true
			l.Gift.GiftAddress = demoWalletAddresses[1].Address
		}
		if i == 12 {
			l.Mine, l.Gift.OwnerID, l.Gift.OwnerPeer = true, s.me.ID, strings.TrimSpace(s.me.FirstName+" "+s.me.LastName)
		}
		m.listings = append(m.listings, l)
	}
	return m
}

// GiftMarketTerms implements model.GiftMarket.
func (s *Store) GiftMarketTerms() model.GiftMarketTerms {
	return model.GiftMarketTerms{Available: true, Stars: true, Grams: true, Collections: 2, MessageLimit: model.DefaultGiftMessageLimit}
}

// GiftCollections implements model.GiftMarket.
func (s *Store) GiftCollections(ctx context.Context) ([]model.GiftCollection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.market()
	out := make([]model.GiftCollection, len(demoCollections))
	for i, c := range demoCollections {
		out[i] = model.GiftCollection{ID: c.id, Title: c.title, New: i == 0}
		for _, l := range m.listings {
			if l.collection != c.id {
				continue
			}
			out[i].Listed++
			out[i].Sticker = l.Gift.Sticker
			if l.Stars > 0 && (out[i].Stars == 0 || l.Stars < out[i].Stars) {
				out[i].Stars = l.Stars
			}
		}
	}
	return out, ctx.Err()
}

// matches tells whether the filter of f but for its attributes of a kind has
// l, as the counts beside the attributes are of the other kinds' choice.
func (l demoListing) matches(f model.GiftMarketFilter, but model.GiftAttributeKind) bool {
	if len(f.Collections) > 0 && !slices.Contains(f.Collections, l.collection) ||
		f.Currency == model.GiftForStars && (l.Stars == 0 || l.GramsOnly) || f.Currency == model.GiftForGrams && l.Nanograms == 0 {
		return false
	}
	for kind := range model.GiftAttributeKinds {
		chosen := f.Chosen(kind)
		if kind != but && len(chosen) > 0 && !slices.Contains(chosen, model.GiftAttributeID{Kind: kind, ID: l.attributes[kind]}) {
			return false
		}
	}
	text := strings.ToLower(fmt.Sprintf("%s #%d %s %s %s", l.Gift.Title, l.Gift.Number, l.Gift.Model, l.Gift.Symbol, l.Gift.Backdrop))
	for _, word := range strings.Fields(strings.ToLower(f.Query)) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

// asked orders prices in both currencies.
func (l demoListing) asked() int64 {
	if l.Stars > 0 {
		return l.Stars
	}
	return int64(l.Nanograms / 8_250_000)
}

// GiftListings implements model.GiftMarket. Of a single collection, a few
// gifts are not for sale.
func (s *Store) GiftListings(ctx context.Context, f model.GiftMarketFilter, offset string) (model.GiftMarketPage, error) {
	var page model.GiftMarketPage
	if err := ctx.Err(); err != nil {
		return page, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.market()
	counts := map[model.GiftAttributeID]int{}
	var found []demoListing
	for _, l := range m.listings {
		if l.matches(f, -1) {
			found = append(found, l)
		}
		for kind := range model.GiftAttributeKinds {
			if l.matches(f, kind) {
				counts[model.GiftAttributeID{Kind: kind, ID: l.attributes[kind]}]++
			}
		}
	}
	slices.SortStableFunc(found, func(a, b demoListing) int {
		switch f.Sort {
		case model.GiftSortPrice:
			return int(a.asked() - b.asked())
		case model.GiftSortPriceDown:
			return int(b.asked() - a.asked())
		case model.GiftSortNumber:
			return a.Gift.Number - b.Gift.Number
		}
		return 0
	})
	if f.Unlisted {
		for i := range found {
			found[i].Stars, found[i].Nanograms, found[i].OnChain, found[i].FixedSale, found[i].Mine = 0, 0, false, false, false
			found[i].Gift.Number += 1000
			found[i].Gift.Slug += "-kept"
		}
		found = found[:min(len(found), 7)]
	}
	start, _ := strconv.Atoi(offset)
	end := min(start+demoMarketPage, len(found))
	for _, l := range found[min(start, end):end] {
		page.Listings = append(page.Listings, l.GiftListing)
	}
	page.Count = len(found)
	if end < len(found) {
		page.Next = strconv.Itoa(end)
	} else if !f.Unlisted {
		page.Unlisted = 7
	}
	attribute := func(kind model.GiftAttributeKind, id int64, a model.GiftAttribute) {
		a.GiftAttributeID = model.GiftAttributeID{Kind: kind, ID: id}
		a.Count = counts[a.GiftAttributeID]
		page.Attributes[kind] = append(page.Attributes[kind], a)
	}
	sticker := m.listings[0].Gift.Sticker
	if len(f.Collections) == 1 {
		for i, a := range demoModels {
			attribute(model.GiftModels, int64(f.Collections[0][2])*10+int64(i), model.GiftAttribute{Name: a.name, Rarity: a.rarity, Sticker: sticker})
		}
	}
	for i, name := range demoSymbols {
		attribute(model.GiftSymbols, int64(i), model.GiftAttribute{Name: name, Rarity: 8 + i, Sticker: sticker})
	}
	for i, b := range demoBackdrops {
		attribute(model.GiftBackdrops, int64(i), model.GiftAttribute{Name: b.name, Rarity: 15 + i, CenterColor: b.center, EdgeColor: b.edge})
	}
	for kind := range page.Attributes {
		slices.SortStableFunc(page.Attributes[kind], func(a, b model.GiftAttribute) int { return b.Count - a.Count })
	}
	return page, nil
}

// GiftBalances implements model.GiftMarket.
func (s *Store) GiftBalances(context.Context) model.GiftBalances {
	s.mu.Lock()
	defer s.mu.Unlock()
	return model.GiftBalances{Stars: s.giftShop().balance, StarsKnown: true, Nanograms: s.market().grams, GramsKnown: true}
}

// demoPurchase is the listing p buys as the market has it now; s.mu is held.
func (s *Store) demoPurchase(ctx context.Context, p model.GiftPurchase) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, &model.GiftError{Err: err}
	}
	text := p.Message.Trimmed().Text
	if problem, ok := DemoGiftRefusals[text]; ok {
		return 0, &model.GiftError{Problem: problem, Err: fmt.Errorf("the demo refuses: %s", text)}
	}
	m := s.market()
	i := slices.IndexFunc(m.listings, func(l demoListing) bool { return l.Gift.Slug == p.Listing.Gift.Slug })
	if i < 0 || m.listings[i].Mine || !slices.Contains(m.listings[i].Payments(), p.Payment) || text == "STARGIFT_NOT_FOUND" {
		return 0, &model.GiftError{Problem: model.GiftNotForSale}
	}
	l := &m.listings[i]
	if l.Gift.Slug == demoRaisedListing && !m.raised {
		m.raised = true
		l.Stars += 100
	}
	if price := l.Price(p.Payment); price != p.Price() {
		return 0, &model.GiftError{Problem: model.GiftPriceChanged, Price: price}
	}
	return i, nil
}

// demoBought takes listing i off the market, for who p names; s.mu is held.
func (s *Store) demoBought(i int, p model.GiftPurchase) {
	m := s.market()
	g := m.listings[i].Gift
	m.listings = slices.Delete(m.listings, i, i+1)
	if p.To == 0 || p.To == s.me.ID {
		return
	}
	g.OwnerID, g.OwnerPeer = p.To, ""
	s.appendGiftLocked(p.To, model.GiftOption{Gift: g}, model.GiftOrder{HideName: p.HideName}, p.Message.Trimmed(), true)
}

// BuyGift implements model.GiftMarket in memory.
func (s *Store) BuyGift(ctx context.Context, p model.GiftPurchase) (model.GiftReceipt, error) {
	if p.To != 0 {
		if t := s.GiftTaker(p.To); !t.Offered || t.NoUnique {
			return model.GiftReceipt{}, &model.GiftError{Problem: model.GiftRefused}
		}
		s.History(p.To)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.demoPurchase(ctx, p)
	if err != nil {
		return model.GiftReceipt{}, err
	}
	m, shop, price := s.market(), s.giftShop(), p.Price()
	receipt := model.GiftReceipt{Spent: price}
	if p.Payment == model.PayStars {
		if price > shop.balance {
			return model.GiftReceipt{}, &model.GiftError{Problem: model.GiftNoStars, Missing: price - shop.balance}
		}
		shop.balance -= price
		receipt.Balance, receipt.BalanceKnown = shop.balance, true
	} else {
		if uint64(price) > m.grams {
			return model.GiftReceipt{}, &model.GiftError{Problem: model.GiftNoStars, Missing: price - int64(m.grams)}
		}
		m.grams -= uint64(price)
	}
	s.demoBought(i, p)
	return receipt, nil
}

// QuoteGift implements model.GiftMarket.
func (s *Store) QuoteGift(ctx context.Context, p model.GiftPurchase) (model.GiftWalletQuote, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.demoPurchase(ctx, p)
	if err != nil {
		return model.GiftWalletQuote{}, err
	}
	m := s.market()
	l := m.listings[i]
	if p.To != 0 && !l.ForOthers() {
		return model.GiftWalletQuote{}, &model.GiftError{Problem: model.GiftRefused}
	}
	q := model.GiftWalletQuote{ID: rand.Text(), Purchase: p, Price: l.Nanograms, Fee: demoMarketFee, Balance: demoWalletBalance - s.walletSpent}
	if l.FixedSale {
		q.Gas = demoMarketGas
	}
	if q.Total = q.Price + q.Gas + q.Fee; q.Total > q.Balance {
		return model.GiftWalletQuote{}, model.ErrWalletInsufficientFunds
	}
	m.quote = q
	return q, nil
}

// PayGiftQuote implements model.GiftMarket: any password is the demo's.
func (s *Store) PayGiftQuote(ctx context.Context, q model.GiftWalletQuote, password []byte) (model.WalletTransferPhase, error) {
	if q.Purchase.To != 0 {
		s.History(q.Purchase.To)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.market()
	if q.ID == "" || !reflect.DeepEqual(q, m.quote) {
		return model.WalletTransferFailed, model.ErrWalletChatQuote
	}
	if len(password) == 0 {
		return model.WalletTransferFailed, model.ErrWalletPhrasePassword
	}
	i, err := s.demoPurchase(ctx, q.Purchase)
	if err != nil {
		return model.WalletTransferFailed, err
	}
	m.quote = model.GiftWalletQuote{}
	s.walletSpent += q.Total
	s.walletSent = slices.Insert(s.walletSent, 0, model.WalletTransaction{
		ID: q.ID, Amount: strconv.FormatUint(q.Price+q.Gas, 10), Fee: strconv.FormatUint(q.Fee, 10), Date: time.Now(),
		Peer: model.WalletPeer{Address: m.listings[i].Gift.GiftAddress},
	})
	s.demoBought(i, q.Purchase)
	return model.WalletTransferSubmitted, nil
}
