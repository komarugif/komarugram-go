// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// giftServer answers as Telegram sells gifts. No test of gifts reaches
// Telegram: the calls below pay.
type giftServer struct {
	t  *testing.T
	mu sync.Mutex
	// balance and price are the account's Stars and the form's price.
	balance, price int64
	user           tg.UserFull
	channel        tg.ChannelFull
	catalog        []tg.StarGiftClass
	// pay answers the payment; nil sends the gift.
	pay func(*tg.PaymentsSendStarsFormRequest) (bin.Encoder, error)

	forms    []*tg.PaymentsGetPaymentFormRequest
	payments []*tg.PaymentsSendStarsFormRequest
	hashes   []int
}

const (
	giftTestUser    = int64(42)
	giftTestChannel = int64(77)
)

func (g *giftServer) answer(in bin.Encoder) (bin.Encoder, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch r := in.(type) {
	case *tg.UsersGetFullUserRequest:
		return &tg.UsersUserFull{FullUser: g.user}, nil
	case *tg.ChannelsGetFullChannelRequest:
		full := g.channel
		full.ID, full.ChatPhoto = giftTestChannel, &tg.PhotoEmpty{}
		return &tg.MessagesChatFull{FullChat: &full}, nil
	case *tg.PaymentsGetStarsStatusRequest:
		return &tg.PaymentsStarsStatus{Balance: &tg.StarsAmount{Amount: g.balance}}, nil
	case *tg.PaymentsGetStarGiftsRequest:
		g.hashes = append(g.hashes, r.Hash)
		if r.Hash != 0 {
			return &tg.PaymentsStarGiftsNotModified{}, nil
		}
		return &tg.PaymentsStarGifts{Hash: 9, Gifts: g.catalog}, nil
	case *tg.PaymentsGetPaymentFormRequest:
		g.forms = append(g.forms, r)
		return &tg.PaymentsPaymentFormStarGift{FormID: int64(500 + len(g.forms)), Invoice: tg.Invoice{Currency: "XTR", Prices: []tg.LabeledPrice{{Label: "Gift", Amount: g.price}}}}, nil
	case *tg.PaymentsSendStarsFormRequest:
		g.payments = append(g.payments, r)
		if g.pay != nil {
			return g.pay(r)
		}
		g.balance -= g.price
		return g.sent(r), nil
	}
	return nil, fmt.Errorf("unexpected %T", in)
}

// sent is the answer to a payment: updates with the gift's message inside.
func (g *giftServer) sent(r *tg.PaymentsSendStarsFormRequest) bin.Encoder {
	invoice := r.Invoice.(*tg.InputInvoiceStarGift)
	action := &tg.MessageActionStarGift{Gift: g.catalog[0], ConvertStars: 13}
	if words, ok := invoice.GetMessage(); ok {
		action.SetMessage(words)
	}
	message := &tg.MessageService{ID: 31, Out: true, PeerID: &tg.PeerUser{UserID: giftTestUser}, Date: int(time.Now().Unix()), Action: action}
	return &tg.PaymentsPaymentResult{Updates: &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewMessage{Message: message, Pts: 5, PtsCount: 1}}}}
}

func giftTestSticker(id int64) *tg.Document {
	return &tg.Document{ID: id, AccessHash: 1, FileReference: []byte{1}, MimeType: "application/x-tgsticker", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeSticker{Alt: "🧸", Stickerset: &tg.InputStickerSetEmpty{}}}}
}

// newGiftServer is a store of an account with 100 Stars, which knows a user
// and a channel, and the server that sells it a gift for 15.
func newGiftServer(t *testing.T) (*Store, *giftServer) {
	s := testStore(t)
	s.mu.Lock()
	s.me = model.Profile{ID: 7, FirstName: "Me"}
	s.premium = model.PremiumFromConfig(false, map[string]any{"premium_purchase_blocked": false})
	s.mu.Unlock()
	s.rememberPeers([]tg.UserClass{&tg.User{ID: giftTestUser, AccessHash: 4, FirstName: "Ann"}},
		[]tg.ChatClass{&tg.Channel{ID: giftTestChannel, AccessHash: 7, Broadcast: true, Title: "News", Photo: &tg.ChatPhotoEmpty{}}})
	g := &giftServer{t: t, balance: 100, price: 15, catalog: []tg.StarGiftClass{
		&tg.StarGift{ID: 5, Stars: 15, ConvertStars: 13, Sticker: giftTestSticker(71)},
	}}
	g.user = tg.UserFull{ID: giftTestUser}
	s.history.api = composerAPI(g.answer)
	return s, g
}

func giftOrder(price int64) model.GiftOrder {
	return model.GiftOrder{Option: model.GiftOption{Gift: model.Gift{ID: "5", Stars: price}}, Price: price}
}

func (g *giftServer) counts() (forms, payments int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.forms), len(g.payments)
}

// The payment is of the form asked for the same invoice, with what the user
// chose, and the message of the gift, inside the answer, reaches the chat.
func TestSendGiftRequests(t *testing.T) {
	s, g := newGiftServer(t)
	s.history.histories[giftTestUser] = &model.History{}
	order := giftOrder(15)
	order.HideName, order.Upgrade = true, true
	order.Message = model.RichText{Text: " Happy birthday "}
	receipt, err := s.SendGift(context.Background(), giftTestUser, order)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Spent != 15 || !receipt.BalanceKnown || receipt.Balance != 85 {
		t.Errorf("receipt %+v", receipt)
	}
	if len(g.forms) != 1 || len(g.payments) != 1 {
		t.Fatalf("%d forms, %d payments", len(g.forms), len(g.payments))
	}
	if g.payments[0].FormID != 501 {
		t.Errorf("the form paid is %d", g.payments[0].FormID)
	}
	for name, raw := range map[string]tg.InputInvoiceClass{"form": g.forms[0].Invoice, "payment": g.payments[0].Invoice} {
		invoice, ok := raw.(*tg.InputInvoiceStarGift)
		if !ok {
			t.Fatalf("%s: the invoice is %T", name, raw)
		}
		peer, _ := invoice.Peer.(*tg.InputPeerUser)
		words, _ := invoice.GetMessage()
		if peer == nil || peer.UserID != giftTestUser || invoice.GiftID != 5 || !invoice.HideName || !invoice.IncludeUpgrade || words.Text != "Happy birthday" {
			t.Errorf("%s: invoice %+v", name, invoice)
		}
	}
	got := s.History(giftTestUser).Messages
	if len(got) != 1 || got[0].Gift == nil || !got[0].Outgoing || got[0].Gift.Message == nil || got[0].Gift.Message.Text != "Happy birthday" {
		t.Fatalf("the history has %+v", got)
	}
}

// Where messages are paid, a gift goes without words; no option is set that
// was not chosen.
func TestSendGiftWithoutWords(t *testing.T) {
	s, g := newGiftServer(t)
	g.user.SetSendPaidMessagesStars(10)
	offer, err := s.GiftOffer(context.Background(), giftTestUser)
	if err != nil {
		t.Fatal(err)
	}
	if !offer.Taker.NoMessage {
		t.Fatalf("taker %+v", offer.Taker)
	}
	order := giftOrder(15)
	order.Message = model.RichText{Text: "Hello"}
	if _, err := s.SendGift(context.Background(), giftTestUser, order); err != nil {
		t.Fatal(err)
	}
	invoice := g.payments[0].Invoice.(*tg.InputInvoiceStarGift)
	if _, ok := invoice.GetMessage(); ok || invoice.HideName || invoice.IncludeUpgrade {
		t.Errorf("invoice %+v", invoice)
	}
}

// Another price, or too few Stars, stops before the payment.
func TestSendGiftNotPaid(t *testing.T) {
	s, g := newGiftServer(t)
	g.price = 20
	_, err := s.SendGift(context.Background(), giftTestUser, giftOrder(15))
	if p := model.GiftProblemOf(err); p.Problem != model.GiftPriceChanged || p.Price != 20 {
		t.Errorf("a changed price: %v", err)
	}
	g.balance = 5
	_, err = s.SendGift(context.Background(), giftTestUser, giftOrder(20))
	if p := model.GiftProblemOf(err); p.Problem != model.GiftNoStars || p.Missing != 15 {
		t.Errorf("too few Stars: %v", err)
	}
	if _, payments := g.counts(); payments != 0 {
		t.Fatalf("%d payments", payments)
	}
}

// Telegram's own refusal of the price asks what it is now, and pays no more.
func TestSendGiftPriceRefused(t *testing.T) {
	s, g := newGiftServer(t)
	g.pay = func(*tg.PaymentsSendStarsFormRequest) (bin.Encoder, error) {
		g.price = 25
		return nil, tgerr.New(400, "STARS_FORM_AMOUNT_MISMATCH")
	}
	_, err := s.SendGift(context.Background(), giftTestUser, giftOrder(15))
	if p := model.GiftProblemOf(err); p.Problem != model.GiftPriceChanged || p.Price != 25 {
		t.Errorf("problem %v", err)
	}
	if forms, payments := g.counts(); forms != 2 || payments != 1 {
		t.Fatalf("%d forms, %d payments", forms, payments)
	}
}

// Each refusal has its problem, and one whose outcome is not known is told
// apart: none is followed by another form or payment.
func TestSendGiftProblems(t *testing.T) {
	for _, c := range []struct {
		err  error
		want model.GiftProblem
	}{
		{tgerr.New(400, "USER_DISALLOWED_STARGIFTS"), model.GiftRefused},
		{tgerr.New(400, "STARGIFT_MESSAGE_INVALID"), model.GiftWordsRefused},
		{tgerr.New(400, "STARGIFT_USAGE_LIMITED"), model.GiftSoldOut},
		{tgerr.New(400, "STARGIFT_USER_USAGE_LIMITED"), model.GiftLimitReached},
		{tgerr.New(400, "BALANCE_TOO_LOW"), model.GiftNoStars},
		{tgerr.New(400, "FORM_EXPIRED"), model.GiftFormExpired},
		{tgerr.New(406, "API_GIFT_RESTRICTED_UPDATE_APP"), model.GiftClientRefused},
		{tgerr.New(400, "PEER_ID_INVALID"), model.GiftFailed},
		{tgerr.New(400, "FORM_SUBMIT_DUPLICATE"), model.GiftUnknown},
		{tgerr.New(500, "INTERNAL"), model.GiftUnknown},
		{errors.New("connection lost"), model.GiftUnknown},
		{context.DeadlineExceeded, model.GiftUnknown},
	} {
		s, g := newGiftServer(t)
		g.pay = func(*tg.PaymentsSendStarsFormRequest) (bin.Encoder, error) { return nil, c.err }
		_, err := s.SendGift(context.Background(), giftTestUser, giftOrder(15))
		if p := model.GiftProblemOf(err); p.Problem != c.want {
			t.Errorf("%v: problem %d, want %d", c.err, p.Problem, c.want)
		}
		if forms, payments := g.counts(); forms != 1 || payments != 1 {
			t.Errorf("%v: %d forms, %d payments", c.err, forms, payments)
		}
	}
}

// Before the payment nothing is unknown: a connection lost on the way to the
// form paid nothing.
func TestSendGiftFormLost(t *testing.T) {
	s, g := newGiftServer(t)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		if _, ok := in.(*tg.PaymentsGetPaymentFormRequest); ok {
			return nil, errors.New("connection lost")
		}
		return g.answer(in)
	})
	_, err := s.SendGift(context.Background(), giftTestUser, giftOrder(15))
	if p := model.GiftProblemOf(err); p.Problem != model.GiftFailed {
		t.Errorf("problem %v", err)
	}
}

// An account pays for one gift at a time, whichever window asks.
func TestSendGiftOneAtATime(t *testing.T) {
	s, g := newGiftServer(t)
	paying, release := make(chan struct{}), make(chan struct{})
	var payments atomic.Int32
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		if _, ok := in.(*tg.PaymentsSendStarsFormRequest); ok {
			payments.Add(1)
			close(paying)
			<-release
		}
		return g.answer(in)
	})
	first := make(chan error, 1)
	go func() {
		_, err := s.SendGift(context.Background(), giftTestUser, giftOrder(15))
		first <- err
	}()
	<-paying
	_, err := s.SendGift(context.Background(), giftTestUser, giftOrder(15))
	if p := model.GiftProblemOf(err); p.Problem != model.GiftBusy {
		t.Errorf("the second payment: %v", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Error(err)
	}
	if n := payments.Load(); n != 1 {
		t.Fatalf("%d payments", n)
	}
}

// The catalog is without what the client cannot sell, asked for with its
// hash, and what the peer refuses is left out.
func TestGiftOffer(t *testing.T) {
	s, g := newGiftServer(t)
	limited := &tg.StarGift{ID: 6, Limited: true, Stars: 50, Sticker: giftTestSticker(72)}
	limited.SetAvailabilityTotal(100)
	limited.SetAvailabilityRemains(40)
	limited.SetUpgradeStars(25)
	auction := &tg.StarGift{ID: 8, Auction: true, Stars: 1, Sticker: giftTestSticker(73)}
	g.catalog = append(g.catalog, limited, auction)
	offer, err := s.GiftOffer(context.Background(), giftTestUser)
	if err != nil {
		t.Fatal(err)
	}
	if len(offer.Options) != 2 || offer.Options[0].Gift.ID != "5" || offer.Options[1].Left() != 40 || offer.Options[1].UpgradeStars != 25 {
		t.Fatalf("options %+v", offer.Options)
	}
	if offer.Options[0].Gift.Sticker == nil || !offer.BalanceKnown || offer.Balance != 100 || offer.MessageLimit != model.DefaultGiftMessageLimit {
		t.Fatalf("offer %+v", offer)
	}
	// Fresh, it is not asked for again; after a sale, with its hash.
	if _, err := s.GiftOffer(context.Background(), giftTestUser); err != nil || len(g.hashes) != 1 {
		t.Fatalf("asked %v, %v", g.hashes, err)
	}
	s.expireGiftCatalog()
	offer, err = s.GiftOffer(context.Background(), giftTestUser)
	if err != nil || len(g.hashes) != 2 || g.hashes[1] != 9 || len(offer.Options) != 2 {
		t.Fatalf("asked %v, %v, %d options", g.hashes, err, len(offer.Options))
	}
	g.user.SetDisallowedGifts(tg.DisallowedGiftsSettings{DisallowUnlimitedStargifts: true})
	offer, err = s.GiftOffer(context.Background(), giftTestUser)
	if err != nil || len(offer.Options) != 1 || offer.Options[0].Gift.ID != "6" {
		t.Fatalf("options %+v, %v", offer.Options, err)
	}
}

// Gifts are offered to users, but not to the account itself, a bot or a
// service chat, and to channels that take them.
func TestGiftTaker(t *testing.T) {
	s, g := newGiftServer(t)
	channel := peerID(&tg.PeerChannel{ChannelID: giftTestChannel})
	s.rememberPeers([]tg.UserClass{
		&tg.User{ID: 7, Self: true, FirstName: "Me"}, &tg.User{ID: 8, AccessHash: 1, Bot: true, FirstName: "Bot"},
		&tg.User{ID: 9, AccessHash: 1, Deleted: true}, &tg.User{ID: serviceNotifications, AccessHash: 1, FirstName: "Telegram"},
	}, nil)
	if !s.GiftTaker(giftTestUser).Offered {
		t.Error("no gifts for a user")
	}
	for _, id := range []int64{7, 8, 9, serviceNotifications, 12345} {
		if s.GiftTaker(id).Offered {
			t.Errorf("gifts for %d", id)
		}
	}
	if taker := s.GiftTaker(channel); taker.Offered || taker.Known {
		t.Errorf("a channel not known to take gifts: %+v", taker)
	}
	if offer, err := s.GiftOffer(context.Background(), channel); err != nil || offer.Taker.Offered {
		t.Errorf("a channel that takes none: %+v, %v", offer.Taker, err)
	}
	if _, err := s.SendGift(context.Background(), channel, giftOrder(15)); model.GiftProblemOf(err).Problem != model.GiftRefused {
		t.Errorf("sent to a channel that takes none: %v", err)
	}
	g.channel.StargiftsAvailable = true
	s.bumpManagement(channel) // As its updateChannel does.
	offer, err := s.GiftOffer(context.Background(), channel)
	if err != nil || !offer.Taker.Offered || !offer.Taker.Channel {
		t.Fatalf("a channel that takes gifts: %+v, %v", offer.Taker, err)
	}
	if _, err := s.SendGift(context.Background(), channel, giftOrder(15)); err != nil {
		t.Fatal(err)
	}
	if peer, ok := g.payments[0].Invoice.(*tg.InputInvoiceStarGift).Peer.(*tg.InputPeerChannel); !ok || peer.ChannelID != giftTestChannel {
		t.Errorf("sent to %+v", g.payments[0].Invoice)
	}
	// The button of the message field: the user's birthday, or the account's
	// own setting.
	if s.GiftTaker(giftTestUser).Button {
		t.Error("the button is there for no reason")
	}
	now := time.Now()
	g.user.SetBirthday(tg.Birthday{Day: now.Day(), Month: int(now.Month())})
	if _, err := s.GiftOffer(context.Background(), giftTestUser); err != nil {
		t.Fatal(err)
	}
	if taker := s.GiftTaker(giftTestUser); !taker.Button || !taker.Birthday {
		t.Errorf("on a birthday: %+v", taker)
	}
	s.rememberGiftTaker(giftTestUser, &tg.UserFull{ID: giftTestUser})
	s.setOwnGiftButton(true)
	if !s.GiftTaker(giftTestUser).Button {
		t.Error("the account's own button is not there")
	}
}
