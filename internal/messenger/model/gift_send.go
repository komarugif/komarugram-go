// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// GiftOption is a gift of Telegram's catalog (starGift), which the account
// may buy for another with Telegram Stars.
type GiftOption struct {
	// Gift is the gift as the history will show it: its picture (Sticker),
	// its price, the Stars it converts to, how many are sold.
	Gift Gift
	// SoldOut, Birthday and RequirePremium are the catalog's flags: none is
	// left, it is offered first on a birthday, only an account with Premium
	// buys it.
	SoldOut, Birthday, RequirePremium bool
	// UpgradeStars is what paying the gift's upgrade to a unique one costs
	// over its price, 0 for a gift that has none.
	UpgradeStars int64
	// PerUserTotal is how many of the gift an account may buy, 0 for any
	// number, and PerUserRemains how many this one still may.
	PerUserTotal, PerUserRemains int
	// LockedUntil is when the gift may surely be sent, zero for now: before
	// it, Telegram is asked (GiftSender.CheckGift).
	LockedUntil time.Time
	// LastSale tells of one sold out when the last was sold.
	LastSale time.Time
}

// Left is how many of a limited gift are left.
func (o GiftOption) Left() int { return max(0, o.Gift.Total-o.Gift.Issued) }

// Gone tells a gift none is left of.
func (o GiftOption) Gone() bool { return o.SoldOut || o.Gift.Limited() && o.Left() == 0 }

// Price is what the gift costs, with its upgrade when it is paid too.
func (o GiftOption) Price(upgrade bool) int64 {
	if upgrade {
		return o.Gift.Stars + o.UpgradeStars
	}
	return o.Gift.Stars
}

// GiftTaker is what a user or a channel takes as gifts.
type GiftTaker struct {
	// Known: Telegram told what the peer takes; until then only Offered is
	// set, by what the peer is.
	Known bool
	// Offered: gifts may be offered to the peer at all, as Telegram
	// Desktop's menu does: a user who is not the account, a bot, deleted or
	// a service chat, where the account may buy Premium; a channel that
	// takes gifts.
	Offered bool
	// Channel tells a channel, which takes fewer kinds of gifts.
	Channel bool
	// Button: the message field shows the button of gifts: the peer or the
	// account asked for it, or it is the peer's birthday today.
	Button bool
	// NoUnlimited, NoLimited and NoUnique are the kinds of gifts a user
	// refuses (disallowedGiftsSettings).
	NoUnlimited, NoLimited, NoUnique bool
	// NoMessage: messages to the peer are paid, so gifts go without words.
	NoMessage bool
	// Birthday: the peer's birthday is today, yesterday or tomorrow.
	Birthday bool
}

// Takes tells whether o may be sent to the peer, as Telegram Desktop's
// AllowedToSend.
func (t GiftTaker) Takes(o GiftOption) bool {
	switch {
	case t.Channel:
		return !o.RequirePremium && !o.Gift.Limited()
	case !o.Gift.Limited():
		return !t.NoUnlimited
	}
	return !t.NoLimited || o.UpgradeStars > 0 && !t.NoUnique
}

// TakesNothing tells a user who refuses every kind of gift the client sends.
func (t GiftTaker) TakesNothing() bool {
	return !t.Channel && t.NoUnlimited && t.NoLimited && t.NoUnique
}

// OffersUpgrade tells whether the sender chooses to pay the upgrade of o to
// a unique gift, and ForcesUpgrade that the peer takes o only with it.
func (t GiftTaker) OffersUpgrade(o GiftOption) bool {
	return o.UpgradeStars > 0 && !t.NoLimited && !t.NoUnique
}

func (t GiftTaker) ForcesUpgrade(o GiftOption) bool {
	return o.UpgradeStars > 0 && t.NoLimited && !t.NoUnique
}

// Options are those of all that the peer takes, in the order they are shown:
// the birthday's first near the peer's birthday, those sold out last.
func (t GiftTaker) Options(all []GiftOption) []GiftOption {
	out := make([]GiftOption, 0, len(all))
	for _, o := range all {
		if t.Takes(o) {
			out = append(out, o)
		}
	}
	rank := func(o GiftOption) int {
		switch {
		case o.Gone():
			return 2
		case t.Birthday && o.Birthday:
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b GiftOption) int { return rank(a) - rank(b) })
	return out
}

// GiftOffer is what may be sent to a peer now.
type GiftOffer struct {
	Taker GiftTaker
	// Options are the gifts the peer takes, those sold out among them.
	Options []GiftOption
	// Balance is how many Stars the account has, when BalanceKnown.
	Balance      int64
	BalanceKnown bool
	// Premium: the account has Telegram Premium, which some gifts need.
	Premium bool
	// MessageLimit is how many characters a gift's words may have.
	MessageLimit int
}

// DefaultGiftMessageLimit is stargifts_message_length_max before Telegram's
// configuration tells one.
const DefaultGiftMessageLimit = 255

// GiftOrder is a gift to send.
type GiftOrder struct {
	Option GiftOption
	// Message are the words sent with the gift, empty for none.
	Message RichText
	// HideName hides the account's name from the visitors of the profile.
	HideName bool
	// Upgrade pays the gift's upgrade to a unique one.
	Upgrade bool
	// Price is the price the user was shown and agreed to: nothing is paid
	// when Telegram asks for another.
	Price int64
}

// GiftReceipt is what a gift sent leaves.
type GiftReceipt struct {
	// Spent are the Stars paid.
	Spent int64
	// Balance is how many Stars are left, when BalanceKnown.
	Balance      int64
	BalanceKnown bool
}

// GiftProblem is why a gift was not sent, or is not known to be.
type GiftProblem int

const (
	// GiftFailed is a refusal of no kind of its own, Err's; nothing was paid.
	GiftFailed GiftProblem = iota
	// GiftRefused: the peer does not take gifts of the kind.
	GiftRefused
	// GiftWordsRefused: the peer takes gifts without words only.
	GiftWordsRefused
	// GiftSoldOut: none is left.
	GiftSoldOut
	// GiftLimitReached: the account may not buy more of the gift.
	GiftLimitReached
	// GiftNoStars: Missing Stars are missing.
	GiftNoStars
	// GiftFormExpired: the form of the payment is too old.
	GiftFormExpired
	// GiftPriceChanged: the price is Price now, not the one agreed to.
	GiftPriceChanged
	// GiftClientRefused: Telegram does not let this client send gifts
	// (API_GIFT_RESTRICTED_UPDATE_APP).
	GiftClientRefused
	// GiftUnconfirmed: Telegram asks for a confirmation of the payment this
	// client has no way to give; nothing was paid.
	GiftUnconfirmed
	// GiftBusy: another gift is being paid.
	GiftBusy
	// GiftUnknown: the payment went out and its answer did not come, or
	// Telegram has the same payment already: the gift may have been sent,
	// and paying again may pay twice.
	GiftUnknown
	// GiftNotForSale: a listing of the market was sold or taken off it.
	GiftNotForSale
	// GiftSaleUnsupported: the sale asks the wallet for a transfer this
	// client cannot make; nothing was paid.
	GiftSaleUnsupported
)

// GiftError is why a gift was not sent.
type GiftError struct {
	Problem GiftProblem
	// Price is the new price of GiftPriceChanged; Missing, what GiftNoStars
	// misses, 0 when Telegram did not tell how much. Both are Stars, or
	// nanograms of a listing bought for Grams.
	Price, Missing int64
	Err            error
}

func (e *GiftError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("gift: problem %d: %v", e.Problem, e.Err)
	}
	return fmt.Sprintf("gift: problem %d", e.Problem)
}

func (e *GiftError) Unwrap() error { return e.Err }

// GiftProblemOf is the GiftError in err, one of GiftFailed for another error.
func GiftProblemOf(err error) *GiftError {
	var e *GiftError
	if errors.As(err, &e) {
		return e
	}
	return &GiftError{Err: err}
}

// GiftSender sends gifts to users and channels, paid with the Telegram Stars
// on the account's balance. SendGift spends them.
type GiftSender interface {
	// GiftTaker is what chat takes, as known by now: quick, for a frame.
	GiftTaker(chat int64) GiftTaker
	// GiftOffer asks what may be sent to chat, and the balance.
	GiftOffer(ctx context.Context, chat int64) (GiftOffer, error)
	// CheckGift asks whether a gift locked until a date may be sent before
	// it: the reason why not, in Telegram's words, empty when it may.
	CheckGift(ctx context.Context, o GiftOption) (reason string, err error)
	// SendGift pays for order and sends it to chat, one at a time; an error
	// is a *GiftError. It never pays again by itself.
	SendGift(ctx context.Context, chat int64, order GiftOrder) (GiftReceipt, error)
}
