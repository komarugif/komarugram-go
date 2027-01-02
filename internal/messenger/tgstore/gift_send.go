// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// Gifts are sent as Telegram Desktop sends them (SendGiftBox, then
// Payments::CheckoutProcess with an InvoiceStarGift): the form of the
// payment is asked for (payments.getPaymentForm), the balance is compared
// with its price, and the form is paid (payments.sendStarsForm), whose
// answer brings the message with the gift.

var _ model.GiftSender = (*Store)(nil)

const (
	// starsCurrency is the currency of an invoice in Telegram Stars.
	starsCurrency = "XTR"
	// giftCatalogFresh is how long the catalog is taken as it is, as
	// Telegram for Android's StarsController does.
	giftCatalogFresh = time.Minute
	// repliesChat is the service chat of replies to channels' comments.
	repliesChat = 1271266957
)

// giftSending is what the session knows of what may be sent to whom.
type giftSending struct {
	// mu guards takers and ownButton, which frames ask for.
	mu     sync.Mutex
	takers map[int64]giftTaker
	// ownButton: the account wants the button of gifts in its chats
	// (display_gifts_button).
	ownButton bool
	// paying: a gift is being paid.
	paying atomic.Bool

	// catalogMu is held while the catalog is read, and guards what follows.
	catalogMu sync.Mutex
	catalog   []model.GiftOption
	// market are the gifts of the catalog whose unique ones are for sale.
	market []model.GiftCollection
	hash   int
	// at is when the catalog was last known to be Telegram's; renewed, when
	// the references of its pictures were.
	at, renewed time.Time
	// media are the catalog's pictures, by media ID.
	media sync.Map
}

// giftTaker is what a full user or channel told of the gifts it takes.
type giftTaker struct {
	button, noUnlimited, noLimited, noUnique, paidMessages bool
	birthDay, birthMonth                                   int
	// available: a channel takes gifts (stargifts_available).
	available bool
}

// rememberGiftTaker keeps what full, of the user chat, tells of gifts.
func (s *Store) rememberGiftTaker(chat int64, full *tg.UserFull) {
	d, _ := full.GetDisallowedGifts()
	stars, _ := full.GetSendPaidMessagesStars()
	t := giftTaker{
		button: full.DisplayGiftsButton, noUnlimited: d.DisallowUnlimitedStargifts,
		noLimited: d.DisallowLimitedStargifts, noUnique: d.DisallowUniqueStargifts,
		paidMessages: stars > 0,
	}
	if b, ok := full.GetBirthday(); ok {
		t.birthDay, t.birthMonth = b.Day, b.Month
	}
	s.setGiftTaker(chat, t)
}

// rememberGiftChannel keeps whether the channel chat takes gifts.
func (s *Store) rememberGiftChannel(chat int64, full *tg.ChannelFull) {
	stars, _ := full.GetSendPaidMessagesStars()
	s.setGiftTaker(chat, giftTaker{available: full.StargiftsAvailable, paidMessages: stars > 0})
}

func (s *Store) setGiftTaker(chat int64, t giftTaker) {
	g := &s.giftSending
	g.mu.Lock()
	old, known := g.takers[chat]
	if g.takers == nil {
		g.takers = map[int64]giftTaker{}
	}
	g.takers[chat] = t
	g.mu.Unlock()
	if !known || old != t {
		s.changed()
	}
}

// setOwnGiftButton keeps whether the account wants the button of gifts.
func (s *Store) setOwnGiftButton(on bool) {
	g := &s.giftSending
	g.mu.Lock()
	changed := g.ownButton != on
	g.ownButton = on
	g.mu.Unlock()
	if changed {
		s.changed()
	}
}

// GiftTaker implements model.GiftSender.
func (s *Store) GiftTaker(chat int64) model.GiftTaker {
	s.history.mu.Lock()
	peer, ok := s.history.peers[chat]
	s.history.mu.Unlock()
	if !ok || s.Freeze().Frozen() {
		return model.GiftTaker{}
	}
	g := &s.giftSending
	g.mu.Lock()
	raw, known := g.takers[chat]
	ownButton := g.ownButton
	g.mu.Unlock()
	switch {
	case peer.Kind == "channel":
		// A subscriber who may not write there (Muted) sends gifts all the
		// same.
		return model.GiftTaker{Known: known, Channel: true, NoMessage: raw.paidMessages,
			Offered: known && raw.available && peer.Rights.Broadcast}
	case peer.Kind != "user" || peer.Rights.Self || peer.Rights.Bot || peer.Rights.Muted, // Muted: a deleted user.
		peer.ID == serviceNotifications, peer.ID == verificationCodes, peer.ID == repliesChat,
		!s.Premium().Purchasable:
		return model.GiftTaker{}
	}
	now := time.Now()
	t := model.GiftTaker{
		Known: known, Offered: true, NoUnlimited: raw.noUnlimited, NoLimited: raw.noLimited, NoUnique: raw.noUnique,
		NoMessage: raw.paidMessages, Birthday: nearBirthday(raw, now, 1),
	}
	t.Button = known && !t.TakesNothing() && (raw.button || ownButton || nearBirthday(raw, now, 0))
	return t
}

// nearBirthday tells whether the birthday of t is within days of now.
func nearBirthday(t giftTaker, now time.Time, days int) bool {
	if t.birthDay == 0 || t.birthMonth == 0 {
		return false
	}
	for d := -days; d <= days; d++ {
		at := now.AddDate(0, 0, d)
		if at.Day() == t.birthDay && int(at.Month()) == t.birthMonth {
			return true
		}
	}
	return false
}

// refreshGiftTaker asks what peer takes now.
func (s *Store) refreshGiftTaker(ctx context.Context, api *tg.Client, chat int64, peer peerRecord) error {
	switch peer.Kind {
	case "user":
		full, err := api.UsersGetFullUser(ctx, &tg.InputUser{UserID: peer.ID, AccessHash: peer.Hash})
		if err != nil {
			return err
		}
		s.rememberPeers(full.Users, full.Chats)
		s.rememberGiftTaker(chat, &full.FullUser)
	case "channel":
		full, err := s.fullChannel(ctx, api, &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash})
		if err != nil {
			return err
		}
		s.rememberPeers(full.Users, full.Chats)
		f, ok := full.FullChat.(*tg.ChannelFull)
		if !ok {
			return errUnknownPeer
		}
		s.rememberGiftChannel(chat, f)
	default:
		return errUnknownPeer
	}
	return nil
}

// GiftOffer implements model.GiftSender. What the peer takes and the balance
// are asked for beside the catalog; without the balance the gifts are
// offered all the same, as it is compared again before a payment.
func (s *Store) GiftOffer(ctx context.Context, chat int64) (model.GiftOffer, error) {
	var offer model.GiftOffer
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return offer, err
	}
	defer done()
	taken, stars := make(chan error, 1), make(chan error, 1)
	go func() {
		defer crash.Recover("gift taker", func(e *crash.Panic) { taken <- e })
		taken <- s.refreshGiftTaker(ctx, api, chat, peer)
	}()
	balance := int64(0)
	go func() {
		defer crash.Recover("stars balance", func(e *crash.Panic) { stars <- e })
		var err error
		balance, err = starsBalance(ctx, api)
		stars <- err
	}()
	catalog, err := s.giftCatalog(ctx, api)
	takerErr, balanceErr := <-taken, <-stars
	if err = errors.Join(err, takerErr); err != nil {
		return offer, err
	}
	offer.Taker = s.GiftTaker(chat)
	offer.Options = offer.Taker.Options(catalog)
	offer.Balance, offer.BalanceKnown = balance, balanceErr == nil
	s.mu.RLock()
	offer.Premium, offer.MessageLimit = s.me.Premium, s.giftMessageLimit
	s.mu.RUnlock()
	if offer.MessageLimit <= 0 {
		offer.MessageLimit = model.DefaultGiftMessageLimit
	}
	return offer, nil
}

// starsBalance is how many whole Stars the account has.
func starsBalance(ctx context.Context, api *tg.Client) (int64, error) {
	status, err := api.PaymentsGetStarsStatus(ctx, &tg.PaymentsGetStarsStatusRequest{Peer: &tg.InputPeerSelf{}})
	if err != nil {
		return 0, err
	}
	amount, ok := status.Balance.(*tg.StarsAmount)
	if !ok {
		return 0, fmt.Errorf("a balance in %T", status.Balance)
	}
	if amount.Nanos < 0 {
		return amount.Amount - 1, nil
	}
	return amount.Amount, nil
}

// giftCatalog is the gifts Telegram sells, but those of an auction, which
// the client has no way to buy at.
func (s *Store) giftCatalog(ctx context.Context, api *tg.Client) ([]model.GiftOption, error) {
	g := &s.giftSending
	g.catalogMu.Lock()
	defer g.catalogMu.Unlock()
	if time.Since(g.at) >= giftCatalogFresh {
		if err := s.readGiftCatalog(ctx, api, g.hash); err != nil {
			return nil, err
		}
	}
	return slices.Clone(g.catalog), nil
}

// expireGiftCatalog has the catalog asked for again when it is next needed:
// how many are left of a gift changed.
func (s *Store) expireGiftCatalog() {
	g := &s.giftSending
	g.catalogMu.Lock()
	g.at = time.Time{}
	g.catalogMu.Unlock()
}

// renewCatalogGift renews the reference of the picture id of the catalog;
// false for a picture that is not of it. The catalog is asked for whole: one
// not modified brings no references.
func (s *Store) renewCatalogGift(ctx context.Context, api *tg.Client, id string) (bool, error) {
	g := &s.giftSending
	if parts := strings.SplitN(id, "/", 3); len(parts) == 3 {
		// The thumbnail of a picture, "document/ID/size".
		id = parts[0] + "/" + parts[1]
	}
	if _, ok := g.media.Load(id); !ok {
		if renew, ok := s.giftMarket.media.Load(id); ok {
			return true, renew.(func(context.Context, *tg.Client) error)(ctx, api)
		}
		return false, nil
	}
	g.catalogMu.Lock()
	defer g.catalogMu.Unlock()
	if time.Since(g.renewed) < giftCatalogFresh {
		// Renewed for another picture while this one waited.
		return true, nil
	}
	return true, s.readGiftCatalog(ctx, api, 0)
}

// readGiftCatalog asks for the catalog; catalogMu is held.
func (s *Store) readGiftCatalog(ctx context.Context, api *tg.Client, hash int) error {
	g := &s.giftSending
	answer, err := api.PaymentsGetStarGifts(ctx, hash)
	if err != nil {
		return err
	}
	gifts, ok := answer.(*tg.PaymentsStarGifts)
	if !ok {
		g.at = time.Now()
		return nil
	}
	s.rememberPeers(gifts.Users, gifts.Chats)
	me := peerRecord{Kind: "user", ID: s.Me().ID}
	catalog := make([]model.GiftOption, 0, len(gifts.Gifts))
	market := marketCollections(gifts.Gifts, func(gift *tg.StarGift) *model.MessageMedia {
		return s.marketMedia(gift.Sticker, func(ctx context.Context, api *tg.Client) error {
			g.catalogMu.Lock()
			defer g.catalogMu.Unlock()
			return s.readGiftCatalog(ctx, api, 0)
		})
	})
	for _, raw := range gifts.Gifts {
		gift, ok := raw.(*tg.StarGift)
		if !ok || gift.Auction {
			continue
		}
		o := giftOption(gift)
		m, err := s.collectionMessage(ctx, me, &tg.Message{Media: &tg.MessageMediaDocument{Document: gift.Sticker}})
		if err != nil {
			return err
		}
		if m.Media != nil {
			o.Gift.Sticker = m.Media
			g.media.Store(m.Media.ID, struct{}{})
		}
		catalog = append(catalog, o)
	}
	now := time.Now()
	g.catalog, g.market, g.hash, g.at, g.renewed = catalog, market, gifts.Hash, now, now
	return nil
}

// giftOption is a gift of the catalog as the model has it, without its
// picture.
func giftOption(gift *tg.StarGift) model.GiftOption {
	g, _, _ := starGift(gift)
	g.ConvertStars = gift.ConvertStars
	when := func(at int) time.Time {
		if at == 0 {
			return time.Time{}
		}
		return time.Unix(int64(at), 0)
	}
	o := model.GiftOption{
		Gift: *g.Gift, SoldOut: gift.SoldOut, Birthday: gift.Birthday, RequirePremium: gift.RequirePremium,
		UpgradeStars: gift.UpgradeStars, LockedUntil: when(gift.LockedUntilDate),
		LastSale: when(gift.LastSaleDate),
	}
	if gift.LimitedPerUser {
		o.PerUserTotal, o.PerUserRemains = gift.PerUserTotal, gift.PerUserRemains
	}
	return o
}

// CheckGift implements model.GiftSender.
func (s *Store) CheckGift(ctx context.Context, o model.GiftOption) (string, error) {
	id, err := parseGiftID(o)
	if err != nil {
		return "", err
	}
	s.history.mu.Lock()
	api := s.history.api
	s.history.mu.Unlock()
	if api == nil {
		return "", errNotConnected
	}
	answer, err := api.PaymentsCheckCanSendGift(ctx, id)
	if err != nil {
		return "", err
	}
	if fail, ok := answer.(*tg.PaymentsCheckCanSendGiftResultFail); ok {
		if fail.Reason.Text == "" {
			return "", errors.New("the gift is locked for no reason told")
		}
		return fail.Reason.Text, nil
	}
	return "", nil
}

func parseGiftID(o model.GiftOption) (int64, error) {
	var id int64
	if _, err := fmt.Sscan(o.Gift.ID, &id); err != nil || id == 0 {
		return 0, fmt.Errorf("the gift %q is not of the catalog", o.Gift.ID)
	}
	return id, nil
}

// giftInvoice is what a payment for order, to peer, is for.
func giftInvoice(peer peerRecord, order model.GiftOrder, words bool) (*tg.InputInvoiceStarGift, error) {
	id, err := parseGiftID(order.Option)
	if err != nil {
		return nil, err
	}
	invoice := &tg.InputInvoiceStarGift{Peer: peer.input(), GiftID: id, HideName: order.HideName, IncludeUpgrade: order.Upgrade}
	if message := order.Message.Trimmed(); words && message.Text != "" {
		invoice.SetMessage(tg.TextWithEntities{Text: message.Text, Entities: inputEntities(message.Entities)})
	}
	return invoice, nil
}

// SendGift implements model.GiftSender. The form is asked for right before
// it is paid, so it is never old. Once the payment went out, no other form is
// asked for: what became of one whose answer did not come is not known.
func (s *Store) SendGift(ctx context.Context, chat int64, order model.GiftOrder) (model.GiftReceipt, error) {
	var receipt model.GiftReceipt
	g := &s.giftSending
	if !g.paying.CompareAndSwap(false, true) {
		return receipt, &model.GiftError{Problem: model.GiftBusy}
	}
	defer g.paying.Store(false)
	invoice, form, err := s.prepareGift(ctx, chat, order)
	if err != nil {
		return receipt, err
	}
	// A time of its own for the payment, whatever the form took.
	paid, api, _, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return receipt, &model.GiftError{Err: err}
	}
	defer done()
	answer, err := api.PaymentsSendStarsForm(paid, &tg.PaymentsSendStarsFormRequest{FormID: form, Invoice: invoice})
	if err != nil {
		problem := giftProblem(err, true)
		switch problem.Problem {
		case model.GiftPriceChanged:
			// What it costs now, for the user to agree to; nothing is paid.
			if _, price, err := askGiftForm(paid, api, invoice); err == nil {
				problem.Price = price
			}
			s.expireGiftCatalog()
		case model.GiftSoldOut, model.GiftLimitReached, model.GiftUnknown:
			s.expireGiftCatalog()
		}
		return receipt, problem
	}
	result, ok := answer.(*tg.PaymentsPaymentResult)
	if !ok {
		return receipt, &model.GiftError{Problem: model.GiftUnconfirmed}
	}
	receipt.Spent = order.Price
	s.expireGiftCatalog()
	// The update hook sees only an answer that is updates itself; these, with
	// the message of the gift, are inside another.
	_ = s.Handle(paid, result.Updates)
	if balance, err := starsBalance(paid, api); err == nil {
		receipt.Balance, receipt.BalanceKnown = balance, true
	}
	return receipt, nil
}

// prepareGift asks for the form of the payment for order, and compares its
// price with the one agreed to and with the balance: nothing is paid.
func (s *Store) prepareGift(ctx context.Context, chat int64, order model.GiftOrder) (tg.InputInvoiceClass, int64, error) {
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return nil, 0, &model.GiftError{Err: err}
	}
	defer done()
	taker := s.GiftTaker(chat)
	if !taker.Offered {
		return nil, 0, &model.GiftError{Problem: model.GiftRefused}
	}
	invoice, err := giftInvoice(peer, order, !taker.NoMessage)
	if err != nil {
		return nil, 0, &model.GiftError{Err: err}
	}
	form, price, err := askGiftForm(ctx, api, invoice)
	if err != nil {
		return nil, 0, giftProblem(err, false)
	}
	if price != order.Price {
		s.expireGiftCatalog()
		return nil, 0, &model.GiftError{Problem: model.GiftPriceChanged, Price: price}
	}
	balance, err := starsBalance(ctx, api)
	if err != nil {
		return nil, 0, giftProblem(err, false)
	}
	if balance < price {
		return nil, 0, &model.GiftError{Problem: model.GiftNoStars, Missing: price - balance}
	}
	return invoice, form, nil
}

// askGiftForm asks for the form of the payment for invoice, and its price.
func askGiftForm(ctx context.Context, api *tg.Client, invoice tg.InputInvoiceClass) (form, price int64, err error) {
	return askForm(ctx, api, invoice, starsCurrency)
}

// askForm asks for the form of a payment in currency, and its price.
func askForm(ctx context.Context, api *tg.Client, invoice tg.InputInvoiceClass, currency string) (form, price int64, err error) {
	answer, err := api.PaymentsGetPaymentForm(ctx, &tg.PaymentsGetPaymentFormRequest{Invoice: invoice})
	if err != nil {
		return 0, 0, err
	}
	f, ok := answer.(*tg.PaymentsPaymentFormStarGift)
	if !ok {
		return 0, 0, fmt.Errorf("a gift's form of payment is %T", answer)
	}
	if f.Invoice.Currency != currency {
		return 0, 0, fmt.Errorf("a gift's price is in %q", f.Invoice.Currency)
	}
	for _, p := range f.Invoice.Prices {
		price += p.Amount
	}
	return f.FormID, price, nil
}

// giftProblem tells what err, of a call for a gift, means: of the payment
// itself (paying), an error that is not Telegram's refusal leaves it unknown
// whether the gift was sent.
func giftProblem(err error, paying bool) *model.GiftError {
	out := &model.GiftError{Err: err}
	rpc, refused := tgerr.As(err)
	if !refused || rpc.Code >= 500 || rpc.Code < 0 {
		// A connection lost, no answer in time, Telegram's own failure.
		if paying {
			out.Problem = model.GiftUnknown
		}
		return out
	}
	switch {
	case rpc.IsType("USER_DISALLOWED_STARGIFTS"):
		out.Problem = model.GiftRefused
	case rpc.IsType("STARGIFT_MESSAGE_INVALID"):
		out.Problem = model.GiftWordsRefused
	case rpc.IsType("STARGIFT_USAGE_LIMITED"):
		out.Problem = model.GiftSoldOut
	case rpc.IsType("STARGIFT_USER_USAGE_LIMITED"):
		out.Problem = model.GiftLimitReached
	case rpc.IsType("BALANCE_TOO_LOW"):
		out.Problem = model.GiftNoStars
	case rpc.IsType("FORM_EXPIRED"):
		out.Problem = model.GiftFormExpired
	case rpc.IsOneOf("STARS_FORM_AMOUNT_MISMATCH", "STARGIFT_ONCHAIN_PRICE_CHANGED"):
		out.Problem = model.GiftPriceChanged
	case rpc.IsType("API_GIFT_RESTRICTED_UPDATE_APP"):
		out.Problem = model.GiftClientRefused
	case rpc.IsOneOf("STARGIFT_NOT_FOUND", "STARGIFT_RESELL_NOT_ALLOWED", "STARGIFT_ALREADY_BURNED",
		"STARGIFT_ONCHAIN_NOT_FOR_SALE", "STARGIFT_ONCHAIN_ITEM_NOT_FOUND", "STARGIFT_ONCHAIN_SALE_INACTIVE",
		"STARGIFT_ONCHAIN_SALE_DISABLED", "STARGIFT_ONCHAIN_SELF_PURCHASE"):
		out.Problem = model.GiftNotForSale
	case rpc.IsType("FORM_SUBMIT_DUPLICATE"):
		// The same form went twice, as after a connection lost before its
		// answer: Telegram has the payment.
		out.Problem = model.GiftUnknown
	}
	return out
}
