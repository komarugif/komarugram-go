// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// The market of unique gifts, as Telegram Desktop's Gift Market
// (settings_gift_market.cpp, star_gift_resale_box.cpp): the listings of all
// collections, or of some (payments.getResaleStarGiftsMerged), with the
// attributes to filter them by; the gifts that are not for sale
// (payments.getUnlistedStarGifts); and the purchase of a listing for Stars
// or for the Grams Telegram keeps, which is a form of payment as a gift of
// the catalog is. One of the blockchain is paid by the account's own wallet
// (gift_market_wallet.go).

var _ model.GiftMarket = (*Store)(nil)

const (
	// gramCurrency is the currency of an invoice in Grams.
	gramCurrency = "TON"
	// giftMarketPage is how many listings are asked for at a time.
	giftMarketPage = 50
	// defaultMarketCollections is stargifts_merged_resale_collections_limit
	// before Telegram's configuration tells one.
	defaultMarketCollections = 5
)

// giftMarket is what the session knows of the market.
type giftMarket struct {
	mu sync.Mutex
	// attributes are those of each choice of collections, by marketKey.
	attributes map[string]marketAttributes
	// media tells how to renew the reference of a picture of the market, by
	// its media ID: a func(context.Context, *tg.Client) error.
	media sync.Map

	// quote is the last transfer offered to be signed, request what the
	// wallet signs for it, and sender that wallet's address.
	quote   model.GiftWalletQuote
	request []byte
	sender  string
	at      time.Time
	// wallet and phrase replace the account's own in a test.
	wallet func(context.Context, *tg.Client, string, []byte, *chatWalletSecret) (giftWallet, error)
	phrase func(context.Context, *tg.Client, string, []byte, []byte) ([]byte, error)
}

// marketAttributes are the attributes Telegram told under hash, which it does
// not repeat to a client that has them.
type marketAttributes struct {
	hash int64
	list [model.GiftAttributeKinds][]model.GiftAttribute
}

func marketKey(collections []string) string {
	return strings.Join(slices.Sorted(slices.Values(collections)), ",")
}

// giftMarketFromConfig reads what Telegram's configuration tells of the
// market. Each currency is shown from the start, shown when asked for, or
// not at all (Telegram Desktop's GiftResaleFilterMode).
func giftMarketFromConfig(config map[string]any) model.GiftMarketTerms {
	enabled, told := config["stargifts_merged_resale_enabled"].(bool)
	t := model.GiftMarketTerms{Available: enabled || !told, Collections: defaultMarketCollections}
	if limit, ok := config["stargifts_merged_resale_collections_limit"].(float64); ok && limit >= 1 && limit <= 100 {
		t.Collections = int(limit)
	}
	mode := func(key string) (shown, first bool) {
		mode, _ := config[key].(string)
		return mode != "hidden", mode != "hidden" && mode != "visible"
	}
	var stars, grams bool
	t.Stars, stars = mode("stargifts_stars_resale")
	t.Grams, grams = mode("stargifts_ton_resale")
	switch {
	case stars && !grams:
		t.Currency = model.GiftForStars
	case grams && !stars:
		t.Currency = model.GiftForGrams
	}
	t.Available = t.Available && (t.Stars || t.Grams)
	return t
}

// GiftMarketTerms implements model.GiftMarket.
func (s *Store) GiftMarketTerms() model.GiftMarketTerms {
	s.mu.RLock()
	t := s.giftMarketTerms
	t.MessageLimit = s.giftMessageLimit
	s.mu.RUnlock()
	if t.MessageLimit <= 0 {
		t.MessageLimit = model.DefaultGiftMessageLimit
	}
	t.Available = t.Available && !s.Freeze().Frozen()
	return t
}

// accountOperation ties a call about the account itself to its session, and
// gives it the time of a request.
func (s *Store) accountOperation(ctx context.Context) (context.Context, *tg.Client, func(), error) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing || c.api == nil {
		return nil, nil, nil, errNotConnected
	}
	c.wg.Add(1)
	child, cancel := context.WithTimeout(ctx, requestTimeout)
	stop := context.AfterFunc(c.ctx, cancel)
	return child, c.api, func() { stop(); cancel(); c.wg.Done() }, nil
}

// GiftCollections implements model.GiftMarket: the gifts of the catalog with
// listings, the new ones first, then by age.
func (s *Store) GiftCollections(ctx context.Context) ([]model.GiftCollection, error) {
	ctx, api, done, err := s.accountOperation(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if _, err := s.giftCatalog(ctx, api); err != nil {
		return nil, err
	}
	g := &s.giftSending
	g.catalogMu.Lock()
	defer g.catalogMu.Unlock()
	return slices.Clone(g.market), nil
}

// marketCollections are the gifts of a catalog whose unique ones are for
// sale; picture gives the picture of each.
func marketCollections(gifts []tg.StarGiftClass, picture func(*tg.StarGift) *model.MessageMedia) []model.GiftCollection {
	type listed struct {
		model.GiftCollection
		id int64
	}
	var all []listed
	for _, raw := range gifts {
		gift, ok := raw.(*tg.StarGift)
		if !ok || gift.AvailabilityResale <= 0 {
			continue
		}
		all = append(all, listed{id: gift.ID, GiftCollection: model.GiftCollection{
			ID: strconv.FormatInt(gift.ID, 10), Title: gift.Title, Sticker: picture(gift),
			Stars: gift.ResellMinStars, Listed: int(gift.AvailabilityResale), New: gift.New,
		}})
	}
	slices.SortFunc(all, func(a, b listed) int {
		if a.New != b.New {
			if a.New {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.id, a.id)
	})
	out := make([]model.GiftCollection, len(all))
	for i, c := range all {
		out[i] = c.GiftCollection
	}
	return out
}

// marketGiftIDs are collections as Telegram takes them.
func marketGiftIDs(collections []string) ([]int64, error) {
	out := make([]int64, len(collections))
	for i, c := range collections {
		id, err := strconv.ParseInt(c, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("the collection %q is not of the catalog", c)
		}
		out[i] = id
	}
	return out, nil
}

func marketAttributeIDs(ids []model.GiftAttributeID) []tg.StarGiftAttributeIDClass {
	out := make([]tg.StarGiftAttributeIDClass, len(ids))
	for i, a := range ids {
		switch a.Kind {
		case model.GiftModels:
			out[i] = &tg.StarGiftAttributeIDModel{DocumentID: a.ID}
		case model.GiftSymbols:
			out[i] = &tg.StarGiftAttributeIDPattern{DocumentID: a.ID}
		default:
			out[i] = &tg.StarGiftAttributeIDBackdrop{BackdropID: int(a.ID)}
		}
	}
	return out
}

func marketAttributeID(raw tg.StarGiftAttributeIDClass) model.GiftAttributeID {
	switch a := raw.(type) {
	case *tg.StarGiftAttributeIDModel:
		return model.GiftAttributeID{Kind: model.GiftModels, ID: a.DocumentID}
	case *tg.StarGiftAttributeIDPattern:
		return model.GiftAttributeID{Kind: model.GiftSymbols, ID: a.DocumentID}
	case *tg.StarGiftAttributeIDBackdrop:
		return model.GiftAttributeID{Kind: model.GiftBackdrops, ID: int64(a.BackdropID)}
	}
	return model.GiftAttributeID{Kind: -1}
}

// GiftListings implements model.GiftMarket.
func (s *Store) GiftListings(ctx context.Context, filter model.GiftMarketFilter, offset string) (model.GiftMarketPage, error) {
	ctx, api, done, err := s.accountOperation(ctx)
	if err != nil {
		return model.GiftMarketPage{}, err
	}
	defer done()
	if filter.Unlisted {
		return s.unlistedGifts(ctx, api, filter, offset)
	}
	return s.marketListings(ctx, api, filter, offset, giftMarketPage, false)
}

// marketListings asks for a page of limit listings; whole has the attributes
// told again though they are known.
func (s *Store) marketListings(ctx context.Context, api *tg.Client, filter model.GiftMarketFilter, offset string, limit int, whole bool) (model.GiftMarketPage, error) {
	var page model.GiftMarketPage
	ids, err := marketGiftIDs(filter.Collections)
	if err != nil {
		return page, err
	}
	key := marketKey(filter.Collections)
	g := &s.giftMarket
	g.mu.Lock()
	known := g.attributes[key]
	g.mu.Unlock()
	if whole {
		known.hash = 0
	}
	terms := s.GiftMarketTerms()
	// Telegram leaves some listings out when neither currency is asked for,
	// so all of them are asked for with both (Telegram Desktop's
	// SetStarsOnly).
	both := filter.Currency == model.GiftForAny && terms.Stars && terms.Grams
	request := &tg.PaymentsGetResaleStarGiftsMergedRequest{
		SortByPrice: filter.Sort == model.GiftSortPrice || filter.Sort == model.GiftSortPriceDown,
		SortDesc:    filter.Sort == model.GiftSortPriceDown,
		SortByNum:   filter.Sort == model.GiftSortNumber,
		StarsOnly:   both || filter.Currency == model.GiftForStars,
		TonOnly:     both || filter.Currency == model.GiftForGrams,
		GiftIDs:     ids, Offset: offset, Limit: limit,
	}
	request.SetAttributesHash(known.hash)
	if len(filter.Attributes) > 0 {
		request.SetAttributes(marketAttributeIDs(filter.Attributes))
	}
	if query := strings.TrimSpace(filter.Query); query != "" {
		request.SetQuery(query)
	}
	answer, err := api.PaymentsGetResaleStarGiftsMerged(ctx, request)
	if err != nil {
		return page, err
	}
	s.rememberPeers(answer.Users, answer.Chats)
	page.Listings = s.giftListings(answer.Gifts)
	page.Next, page.Count = answer.NextOffset, answer.Count
	if page.Next == "" {
		page.Unlisted = answer.UnlistedCount
	}
	page.Attributes = s.keepMarketAttributes(key, known, answer)
	if len(filter.Collections) != 1 {
		// Of several collections Telegram may tell models, which only one of
		// them has.
		page.Attributes[model.GiftModels] = nil
	}
	return page, nil
}

// keepMarketAttributes keeps the attributes answer tells under key, over
// those known, and gives them with how many gifts have each, those most have
// first.
func (s *Store) keepMarketAttributes(key string, known marketAttributes, answer *tg.PaymentsResaleStarGifts) [model.GiftAttributeKinds][]model.GiftAttribute {
	now := known
	if hash, ok := answer.GetAttributesHash(); ok {
		now = marketAttributes{hash: hash}
		renew := func(ctx context.Context, api *tg.Client) error {
			var collections []string
			if key != "" {
				collections = strings.Split(key, ",")
			}
			_, err := s.marketListings(ctx, api, model.GiftMarketFilter{Collections: collections}, "", 1, true)
			return err
		}
		for _, raw := range answer.Attributes {
			a := model.GiftAttribute{}
			switch raw := raw.(type) {
			case *tg.StarGiftAttributeModel:
				a = model.GiftAttribute{Name: raw.Name, Rarity: giftRarity(raw.Rarity), Sticker: s.marketMedia(raw.Document, renew)}
				a.Kind, a.ID = model.GiftModels, documentID(raw.Document)
			case *tg.StarGiftAttributePattern:
				a = model.GiftAttribute{Name: raw.Name, Rarity: giftRarity(raw.Rarity), Sticker: s.marketMedia(raw.Document, renew)}
				a.Kind, a.ID = model.GiftSymbols, documentID(raw.Document)
			case *tg.StarGiftAttributeBackdrop:
				a = model.GiftAttribute{Name: raw.Name, Rarity: giftRarity(raw.Rarity),
					CenterColor: uint32(raw.CenterColor) & 0xffffff, EdgeColor: uint32(raw.EdgeColor) & 0xffffff}
				a.Kind, a.ID = model.GiftBackdrops, int64(raw.BackdropID)
			default:
				continue
			}
			now.list[a.Kind] = append(now.list[a.Kind], a)
		}
	}
	var counts map[model.GiftAttributeID]int
	if counters, ok := answer.GetCounters(); ok {
		counts = make(map[model.GiftAttributeID]int, len(counters))
		for _, c := range counters {
			counts[marketAttributeID(c.Attribute)] = c.Count
		}
	}
	for kind, list := range now.list {
		// What was given before is shown by now.
		list = slices.Clone(list)
		if counts != nil {
			for i := range list {
				list[i].Count = counts[list[i].GiftAttributeID]
			}
			slices.SortStableFunc(list, func(a, b model.GiftAttribute) int { return b.Count - a.Count })
		}
		now.list[kind] = list
	}
	g := &s.giftMarket
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.attributes == nil {
		g.attributes = map[string]marketAttributes{}
	}
	g.attributes[key] = now
	return now.list
}

func documentID(raw tg.DocumentClass) int64 {
	if d, ok := raw.(*tg.Document); ok {
		return d.ID
	}
	return 0
}

// unlistedGifts asks for the gifts that are not for sale.
func (s *Store) unlistedGifts(ctx context.Context, api *tg.Client, filter model.GiftMarketFilter, offset string) (model.GiftMarketPage, error) {
	var page model.GiftMarketPage
	ids, err := marketGiftIDs(filter.Collections)
	if err != nil {
		return page, err
	}
	request := &tg.PaymentsGetUnlistedStarGiftsRequest{GiftIDs: ids, Offset: offset, Limit: giftMarketPage}
	if len(filter.Attributes) > 0 {
		request.SetAttributes(marketAttributeIDs(filter.Attributes))
	}
	if number, ok := filter.Number(); ok && number > 0 {
		request.SetGiftNum(number)
	}
	answer, err := api.PaymentsGetUnlistedStarGifts(ctx, request)
	if err != nil {
		return page, err
	}
	s.rememberPeers(answer.Users, answer.Chats)
	page.Listings = s.giftListings(answer.Gifts)
	page.Next, page.Count = answer.NextOffset, answer.Count
	return page, nil
}

// giftListings are the unique gifts of raw as listings.
func (s *Store) giftListings(raw []tg.StarGiftClass) []model.GiftListing {
	out := make([]model.GiftListing, 0, len(raw))
	for _, gift := range raw {
		if unique, ok := gift.(*tg.StarGiftUnique); ok {
			out = append(out, s.giftListing(unique))
		}
	}
	return out
}

func (s *Store) giftListing(unique *tg.StarGiftUnique) model.GiftListing {
	g, doc, pattern := starGift(unique)
	slug := unique.Slug
	renew := func(ctx context.Context, api *tg.Client) error {
		_, err := s.readListing(ctx, api, slug)
		return err
	}
	g.Sticker, g.Pattern = s.marketMedia(doc, renew), s.marketMedia(pattern, renew)
	s.history.mu.Lock()
	g.namePeers(func(id int64) string { return s.history.peers[id].Name })
	s.history.mu.Unlock()
	l := model.GiftListing{
		GramsOnly: unique.ResaleTonOnly, OnChain: unique.OnchainSale, FixedSale: unique.FixedSale,
		Mine: unique.MySale || g.OwnerID != 0 && g.OwnerID == s.Me().ID, RequirePremium: unique.RequirePremium,
	}
	for _, price := range unique.ResellAmount {
		switch price := price.(type) {
		case *tg.StarsAmount:
			l.Stars = max(0, price.Amount)
		case *tg.StarsTonAmount:
			l.Nanograms = uint64(max(0, price.Amount))
		}
	}
	l.Gift = *g.Gift
	return l
}

// readListing asks for the gift of slug as it is now.
func (s *Store) readListing(ctx context.Context, api *tg.Client, slug string) (model.GiftListing, error) {
	answer, err := api.PaymentsGetUniqueStarGift(ctx, slug)
	if err != nil {
		return model.GiftListing{}, err
	}
	s.rememberPeers(answer.Users, answer.Chats)
	unique, ok := answer.Gift.(*tg.StarGiftUnique)
	if !ok || unique.Slug != slug {
		return model.GiftListing{}, fmt.Errorf("the gift %q came as %T", slug, answer.Gift)
	}
	return s.giftListing(unique), nil
}

// marketMedia is a picture of the market, whose reference renew renews: it is
// of no message, so nothing of it is kept but in memory.
func (s *Store) marketMedia(doc tg.DocumentClass, renew func(context.Context, *tg.Client) error) *model.MessageMedia {
	if doc == nil {
		return nil
	}
	raw := &tg.Message{PeerID: &tg.PeerUser{UserID: s.Me().ID}, Media: &tg.MessageMediaDocument{Document: doc}}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ref := convertMessage(c.account, raw, nil)
	if m.Media == nil {
		return nil
	}
	refs, _ := messageRefs(raw, m, ref)
	for id, r := range refs {
		c.refs[id] = r
	}
	s.giftMarket.media.Store(m.Media.ID, renew)
	return m.Media
}

// GiftBalances implements model.GiftMarket.
func (s *Store) GiftBalances(ctx context.Context) model.GiftBalances {
	var b model.GiftBalances
	ctx, api, done, err := s.accountOperation(ctx)
	if err != nil {
		return b
	}
	defer done()
	if stars, err := starsBalance(ctx, api); err == nil {
		b.Stars, b.StarsKnown = stars, true
	}
	if grams, err := gramBalance(ctx, api); err == nil {
		b.Nanograms, b.GramsKnown = grams, true
	}
	return b
}

// gramBalance is how many nanograms Telegram keeps for the account, which are
// not those of its wallet.
func gramBalance(ctx context.Context, api *tg.Client) (uint64, error) {
	status, err := api.PaymentsGetStarsStatus(ctx, &tg.PaymentsGetStarsStatusRequest{Peer: &tg.InputPeerSelf{}, Ton: true})
	if err != nil {
		return 0, err
	}
	amount, ok := status.Balance.(*tg.StarsTonAmount)
	if !ok {
		return 0, fmt.Errorf("a balance of Grams in %T", status.Balance)
	}
	return uint64(max(0, amount.Amount)), nil
}

// listingTaker is who gets the gift of a purchase: the input of the peer, and
// whether its words go with it.
func (s *Store) listingTaker(ctx context.Context, api *tg.Client, to int64) (tg.InputPeerClass, bool, error) {
	if to == 0 || to == s.Me().ID {
		return &tg.InputPeerSelf{}, true, nil
	}
	s.history.mu.Lock()
	peer, ok := s.history.peers[to]
	s.history.mu.Unlock()
	if !ok {
		return nil, false, errUnknownPeer
	}
	if err := s.refreshGiftTaker(ctx, api, to, peer); err != nil {
		return nil, false, err
	}
	taker := s.GiftTaker(to)
	if !taker.Offered || taker.NoUnique {
		return nil, false, &model.GiftError{Problem: model.GiftRefused}
	}
	return peer.input(), !taker.NoMessage, nil
}

// purchaseProblem tells what err, of a call for the purchase p, means. A
// refusal that tells nothing of its own, or only that the price changed, is
// looked into: the gift may be sold by now.
func (s *Store) purchaseProblem(ctx context.Context, api *tg.Client, p model.GiftPurchase, err error, paying bool) *model.GiftError {
	var told *model.GiftError
	if errors.As(err, &told) {
		return told
	}
	out := giftProblem(err, paying)
	if _, refused := tgerr.As(err); !refused || out.Problem != model.GiftFailed && out.Problem != model.GiftPriceChanged {
		return out
	}
	now, readErr := s.readListing(ctx, api, p.Listing.Gift.Slug)
	if readErr != nil {
		log.Printf("tgstore: a listing refused was not read: %v", readErr)
		return out
	}
	switch {
	case !slices.Contains(now.Payments(), p.Payment) || now.Mine:
		out.Problem = model.GiftNotForSale
	case now.Price(p.Payment) != p.Price():
		out.Problem, out.Price = model.GiftPriceChanged, now.Price(p.Payment)
	}
	return out
}

// BuyGift implements model.GiftMarket, as SendGift pays for a gift of the
// catalog: the form is asked for right before it is paid, and no other once
// the payment went out.
func (s *Store) BuyGift(ctx context.Context, p model.GiftPurchase) (model.GiftReceipt, error) {
	var receipt model.GiftReceipt
	if p.Payment == model.PayWallet || p.Price() <= 0 || p.Listing.Gift.Slug == "" {
		return receipt, &model.GiftError{Err: errors.New("the gift is not sold for what the account has")}
	}
	g := &s.giftSending
	if !g.paying.CompareAndSwap(false, true) {
		return receipt, &model.GiftError{Problem: model.GiftBusy}
	}
	defer g.paying.Store(false)
	invoice, form, err := s.preparePurchase(ctx, p)
	if err != nil {
		return receipt, err
	}
	// A time of its own for the payment, whatever the form took.
	paid, api, done, err := s.accountOperation(ctx)
	if err != nil {
		return receipt, &model.GiftError{Err: err}
	}
	defer done()
	answer, err := api.PaymentsSendStarsForm(paid, &tg.PaymentsSendStarsFormRequest{FormID: form, Invoice: invoice})
	if err != nil {
		return receipt, s.purchaseProblem(paid, api, p, err, true)
	}
	result, ok := answer.(*tg.PaymentsPaymentResult)
	if !ok {
		return receipt, &model.GiftError{Problem: model.GiftUnconfirmed}
	}
	receipt.Spent = p.Price()
	// The update hook sees only an answer that is updates itself.
	_ = s.Handle(paid, result.Updates)
	if p.Payment == model.PayStars {
		if balance, err := starsBalance(paid, api); err == nil {
			receipt.Balance, receipt.BalanceKnown = balance, true
		}
	}
	return receipt, nil
}

// preparePurchase asks for the form of the payment for p, and compares its
// price with the one agreed to and with the balance: nothing is paid.
func (s *Store) preparePurchase(ctx context.Context, p model.GiftPurchase) (tg.InputInvoiceClass, int64, error) {
	ctx, api, done, err := s.accountOperation(ctx)
	if err != nil {
		return nil, 0, &model.GiftError{Err: err}
	}
	defer done()
	fail := func(err error) (tg.InputInvoiceClass, int64, error) {
		return nil, 0, s.purchaseProblem(ctx, api, p, err, false)
	}
	to, words, err := s.listingTaker(ctx, api, p.To)
	if err != nil {
		return fail(err)
	}
	invoice := &tg.InputInvoiceStarGiftResale{
		Ton: p.Payment == model.PayGramBalance, ShowName: !p.HideName, Slug: p.Listing.Gift.Slug, ToID: to,
	}
	if message := p.Message.Trimmed(); words && message.Text != "" {
		invoice.SetMessage(tg.TextWithEntities{Text: message.Text, Entities: inputEntities(message.Entities)})
	}
	currency := starsCurrency
	if p.Payment == model.PayGramBalance {
		currency = gramCurrency
	}
	form, price, err := askForm(ctx, api, invoice, currency)
	if err != nil {
		return fail(err)
	}
	if price != p.Price() {
		return fail(&model.GiftError{Problem: model.GiftPriceChanged, Price: price})
	}
	var balance int64
	if p.Payment == model.PayGramBalance {
		var grams uint64
		grams, err = gramBalance(ctx, api)
		balance = int64(grams)
	} else {
		balance, err = starsBalance(ctx, api)
	}
	if err != nil {
		return fail(err)
	}
	if balance < price {
		return fail(&model.GiftError{Problem: model.GiftNoStars, Missing: price - balance})
	}
	return invoice, form, nil
}
