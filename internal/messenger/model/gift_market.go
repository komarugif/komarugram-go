// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

// GiftMarketSort is the order listings come in.
type GiftMarketSort int

const (
	// GiftSortPrice: the cheapest first.
	GiftSortPrice GiftMarketSort = iota
	// GiftSortPriceDown: the dearest first.
	GiftSortPriceDown
	// GiftSortDate: those put up for sale last first.
	GiftSortDate
	// GiftSortNumber: the lowest numbers first.
	GiftSortNumber
	GiftSorts
)

// GiftMarketCurrency is what the listings shown are sold for.
type GiftMarketCurrency int

const (
	GiftForAny GiftMarketCurrency = iota
	GiftForStars
	GiftForGrams
	GiftCurrencies
)

// GiftAttributeKind is what of a unique gift an attribute is.
type GiftAttributeKind int

const (
	GiftModels GiftAttributeKind = iota
	GiftBackdrops
	GiftSymbols
	GiftAttributeKinds
)

// GiftAttributeID names an attribute to Telegram: the document of a model or
// a symbol, the number of a backdrop.
type GiftAttributeID struct {
	Kind GiftAttributeKind
	ID   int64
}

// GiftAttribute is an attribute the listings may be filtered by.
type GiftAttribute struct {
	GiftAttributeID
	Name string
	// Rarity is as Gift's ModelRarity; Count, how many gifts for sale have
	// it.
	Rarity, Count int
	// Sticker is the picture of a model or a symbol, CenterColor and
	// EdgeColor the colors of a backdrop.
	Sticker                *MessageMedia
	CenterColor, EdgeColor uint32
}

// GiftCollection is a gift of the catalog whose unique ones are for sale.
type GiftCollection struct {
	ID, Title string
	Sticker   *MessageMedia
	// Stars is the lowest price, and Listed how many are for sale.
	Stars  int64
	Listed int
	New    bool
}

// GiftMarketFilter is which listings are asked for.
type GiftMarketFilter struct {
	Query string
	// Collections are IDs of GiftCollection, none for all. Models and
	// symbols are of a collection, backdrops of them all.
	Collections []string
	Attributes  []GiftAttributeID
	Sort        GiftMarketSort
	Currency    GiftMarketCurrency
	// Unlisted asks for the gifts of Collections that are not for sale, with
	// the number in Query, if any.
	Unlisted bool
}

// Chosen are the attributes of kind in the filter.
func (f GiftMarketFilter) Chosen(kind GiftAttributeKind) []GiftAttributeID {
	var out []GiftAttributeID
	for _, a := range f.Attributes {
		if a.Kind == kind {
			out = append(out, a)
		}
	}
	return out
}

// SameCollections tells whether both filters are of the same collections.
func (f GiftMarketFilter) SameCollections(o GiftMarketFilter) bool {
	return slices.Equal(slices.Sorted(slices.Values(f.Collections)), slices.Sorted(slices.Values(o.Collections)))
}

// WithCollections is the filter with other collections: the models and
// symbols chosen were of those before, and go with them.
func (f GiftMarketFilter) WithCollections(ids []string) GiftMarketFilter {
	if !f.SameCollections(GiftMarketFilter{Collections: ids}) {
		f.Attributes = f.Chosen(GiftBackdrops)
	}
	f.Collections = slices.Clone(ids)
	return f
}

// WithAttributes is the filter with other attributes of kind.
func (f GiftMarketFilter) WithAttributes(kind GiftAttributeKind, ids []GiftAttributeID) GiftMarketFilter {
	var kept []GiftAttributeID
	for _, a := range f.Attributes {
		if a.Kind != kind {
			kept = append(kept, a)
		}
	}
	f.Attributes = append(kept, ids...)
	return f
}

// Number is the number of a gift the query is, alone: "42" or "#42"; ok for an
// empty query too, and false for one with words.
func (f GiftMarketFilter) Number() (number int, ok bool) {
	query := strings.TrimPrefix(strings.TrimSpace(f.Query), "#")
	if query == "" {
		return 0, strings.TrimSpace(f.Query) == ""
	}
	number, err := strconv.Atoi(query)
	return number, err == nil && number > 0
}

// ShowsUnlisted tells whether the gifts not for sale may be asked for:
// Telegram takes their collections, attributes and number, but no words.
func (f GiftMarketFilter) ShowsUnlisted() bool {
	_, ok := f.Number()
	return ok && len(f.Collections) > 0
}

// Narrowed tells a filter that leaves listings out.
func (f GiftMarketFilter) Narrowed() bool {
	return len(f.Collections) > 0 || len(f.Attributes) > 0
}

// GiftPayment is how a listing is paid.
type GiftPayment int

const (
	// PayStars: from the account's Stars.
	PayStars GiftPayment = iota
	// PayGramBalance: from the Grams Telegram keeps for the account.
	PayGramBalance
	// PayWallet: by a transfer of the account's own wallet, which it signs:
	// the gift is on the blockchain.
	PayWallet
)

// Grams tells a payment in Grams, whose amounts are in nanograms.
func (p GiftPayment) Grams() bool { return p != PayStars }

// GiftListing is a unique gift of the market, its picture in Gift.Sticker.
type GiftListing struct {
	Gift Gift
	// Stars and Nanograms are its prices, 0 where it is not sold so.
	Stars     int64
	Nanograms uint64
	// GramsOnly: the seller takes no Stars, whatever Stars tells.
	GramsOnly bool
	// OnChain: it is bought on the blockchain; FixedSale, by a contract of
	// Telegram's, which may give it to another than who pays.
	OnChain, FixedSale bool
	// Mine: the account's own, which it cannot buy.
	Mine bool
	// RequirePremium: only an account with Premium buys it.
	RequirePremium bool
}

// Payments are the ways to pay for the gift, the first offered first; none
// for one that is not for sale.
func (g GiftListing) Payments() []GiftPayment {
	if g.OnChain {
		if g.Nanograms > 0 {
			return []GiftPayment{PayWallet}
		}
	} else if g.FixedSale {
		// A sale of a contract that is not on the blockchain is none, as
		// Telegram Desktop's SaleFlagsInvalid.
		return nil
	}
	var out []GiftPayment
	if g.Stars > 0 && !g.GramsOnly {
		out = append(out, PayStars)
	}
	if g.Nanograms > 0 && !g.OnChain {
		out = append(out, PayGramBalance)
	}
	return out
}

// Price is what the gift costs paid by p: Stars or nanograms.
func (g GiftListing) Price(p GiftPayment) int64 {
	if p.Grams() {
		return int64(g.Nanograms)
	}
	return g.Stars
}

// ForOthers tells whether the gift may be bought for another: one on the
// blockchain goes to the wallet that pays, but of a fixed sale.
func (g GiftListing) ForOthers() bool { return !g.OnChain || g.FixedSale }

// Message is the listing as a message its picture is drawn from: of no chat,
// which a key of zeros tells the store.
func (g GiftListing) Message() Message {
	gift := g.Gift
	return Message{Kind: MessageSticker, Media: gift.Sticker, Gift: &gift}
}

// GiftMarketPage is a page of listings.
type GiftMarketPage struct {
	Listings []GiftListing
	// Next is where the next page starts, empty after the last.
	Next string
	// Count is how many listings there are, and Unlisted, told with the last
	// page, how many gifts besides are not for sale.
	Count, Unlisted int
	// Attributes are those to filter by, by kind: models only of a single
	// collection.
	Attributes [GiftAttributeKinds][]GiftAttribute
}

// GiftMarketTerms is what Telegram's configuration tells of the market.
type GiftMarketTerms struct {
	Available bool
	// Stars and Grams tell which listings the account may see.
	Stars, Grams bool
	// Currency is what the market shows first.
	Currency GiftMarketCurrency
	// Collections is how many of them one filter may have.
	Collections int
	// MessageLimit is how many characters a gift's words may have.
	MessageLimit int
}

// GiftBalances is what the account has to pay with, each when Known.
type GiftBalances struct {
	Stars                  int64
	Nanograms              uint64
	StarsKnown, GramsKnown bool
}

// GiftPurchase is a listing to buy.
type GiftPurchase struct {
	// Listing is as the user saw it: nothing is paid when its price is
	// another by now.
	Listing GiftListing
	Payment GiftPayment
	// To is who gets the gift, 0 for the account itself.
	To int64
	// Message are the words with the gift, and HideName hides the account's
	// name from the visitors of the profile the gift is on.
	Message  RichText
	HideName bool
}

// Price is the price agreed to.
func (p GiftPurchase) Price() int64 { return p.Listing.Price(p.Payment) }

// GiftWalletQuote is a purchase paid by the wallet, before it is signed: all
// that leaves the wallet, in nanograms.
type GiftWalletQuote struct {
	ID       string
	Purchase GiftPurchase
	// Price is the gift's, Gas what the sale's contract takes besides and Fee
	// what the network does; Total, all of them.
	Price, Gas, Fee, Total uint64
	// Balance is the wallet's.
	Balance uint64
}

// GiftMarket sells the unique gifts of others. BuyGift and PayGiftQuote
// spend what the account has.
type GiftMarket interface {
	// GiftMarketTerms is quick, for a frame.
	GiftMarketTerms() GiftMarketTerms
	GiftCollections(ctx context.Context) ([]GiftCollection, error)
	// GiftListings asks for the page of listings at offset, the first for an
	// empty one.
	GiftListings(ctx context.Context, filter GiftMarketFilter, offset string) (GiftMarketPage, error)
	GiftBalances(ctx context.Context) GiftBalances
	// BuyGift pays for a listing with PayStars or PayGramBalance, one at a
	// time; an error is a *GiftError. It never pays again by itself.
	BuyGift(ctx context.Context, purchase GiftPurchase) (GiftReceipt, error)
	// QuoteGift asks Telegram for the transfer that buys a listing with
	// PayWallet, and the network for its fee: nothing is signed.
	QuoteGift(ctx context.Context, purchase GiftPurchase) (GiftWalletQuote, error)
	// PayGiftQuote signs and sends the transfer of quote, the last one given.
	// The password is the account's, asked for with ErrWalletPhrasePassword;
	// the caller clears it.
	PayGiftQuote(ctx context.Context, quote GiftWalletQuote, password []byte) (WalletTransferPhase, error)
}
