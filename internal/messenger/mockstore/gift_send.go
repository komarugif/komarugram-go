// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

var _ model.GiftSender = (*Store)(nil)

// demoGiftShop is what the demo sells as gifts and the Stars it pays with:
// nothing reaches Telegram, and nothing is paid.
type demoGiftShop struct {
	open    bool
	balance int64
	catalog []model.GiftOption
	// raised is set once the price of demoRaisedGift went up.
	raised bool
}

// demoRaisedGift is the gift whose price goes up as it is first sent, for
// the sender to agree to the new one.
const demoRaisedGift = "105"

// DemoGiftRefusals are the errors of Telegram's the demo refuses a gift with
// when the words sent with it are one of them, for looking at each.
var DemoGiftRefusals = map[string]model.GiftProblem{
	"USER_DISALLOWED_STARGIFTS":      model.GiftRefused,
	"STARGIFT_MESSAGE_INVALID":       model.GiftWordsRefused,
	"STARGIFT_USAGE_LIMITED":         model.GiftSoldOut,
	"STARGIFT_USER_USAGE_LIMITED":    model.GiftLimitReached,
	"BALANCE_TOO_LOW":                model.GiftNoStars,
	"FORM_EXPIRED":                   model.GiftFormExpired,
	"API_GIFT_RESTRICTED_UPDATE_APP": model.GiftClientRefused,
	"PAYMENT_VERIFICATION_NEEDED":    model.GiftUnconfirmed,
	"FORM_SUBMIT_DUPLICATE":          model.GiftUnknown,
	"STARGIFT_INVALID":               model.GiftFailed,
}

// giftShop is the demo's shop, opened when first asked for; s.mu is held.
func (s *Store) giftShop() *demoGiftShop {
	shop := &s.giftSales
	if shop.open {
		return shop
	}
	now := s.created
	sticker := &model.MessageMedia{ID: "demo/tgs", MIMEType: "application/x-tgsticker", Width: 512, Height: 512, StickerSet: demoSetRef(1)}
	gift := func(id, title string, stars int64) model.GiftOption {
		return model.GiftOption{Gift: model.Gift{ID: id, Title: title, Stars: stars, ConvertStars: stars * 85 / 100, Sticker: sticker}}
	}
	bear, cake, rose := gift("101", "Мишка", 15), gift("102", "Торт", 50), gift("103", "Роза", 25)
	cake.Birthday = true
	rocket := gift("104", "Ракета", 50)
	rocket.Gift.Total, rocket.Gift.Issued, rocket.UpgradeStars = 10000, 4210, 25
	cup := gift(demoRaisedGift, "Кубок", 100)
	ring := gift("106", "Кольцо", 200)
	ring.RequirePremium = true
	diadem := gift("107", "Диадема", 2500)
	letter := gift("108", "Письмо", 30)
	letter.LockedUntil = now.AddDate(0, 0, 30)
	candle := gift("109", "Свеча", 20)
	candle.PerUserTotal, candle.PerUserRemains = 2, 2
	star := gift("110", "Звезда", 500)
	star.SoldOut, star.Gift.Total, star.Gift.Issued = true, 3000, 3000
	star.LastSale = now.AddDate(0, -4, -20)
	*shop = demoGiftShop{open: true, balance: 1000, catalog: []model.GiftOption{bear, star, rose, rocket, cup, ring, diadem, letter, candle, cake}}
	return shop
}

// GiftTaker implements model.GiftSender. Мама has a birthday; Дмитрий
// refuses gifts; messages to Екатерина are paid; Сергей takes limited gifts
// only made unique, and shows the button in the message field. Of the
// channels, Новости Go takes gifts.
func (s *Store) GiftTaker(chat int64) model.GiftTaker {
	if chat == 4 {
		return model.GiftTaker{Known: true, Offered: true, Channel: true}
	}
	kind := model.ChatKind(-1)
	for _, c := range s.Chats() {
		if c.ID == chat {
			kind = c.Kind
		}
	}
	if kind != model.KindUser {
		return model.GiftTaker{Known: true, Channel: kind == model.KindChannel}
	}
	t := model.GiftTaker{Known: true, Offered: true}
	switch chat {
	case 5:
		t.Button, t.Birthday = true, true
	case 9:
		t.NoUnlimited, t.NoLimited, t.NoUnique = true, true, true
	case 12:
		t.NoMessage = true
	case 15:
		t.NoLimited, t.Button = true, true
	}
	return t
}

// GiftOffer implements model.GiftSender.
func (s *Store) GiftOffer(ctx context.Context, chat int64) (model.GiftOffer, error) {
	if err := ctx.Err(); err != nil {
		return model.GiftOffer{}, err
	}
	taker := s.GiftTaker(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	shop := s.giftShop()
	return model.GiftOffer{Taker: taker, Options: taker.Options(shop.catalog), Balance: shop.balance, BalanceKnown: true,
		Premium: s.me.Premium, MessageLimit: model.DefaultGiftMessageLimit}, nil
}

// CheckGift implements model.GiftSender: the demo's gift stays locked.
func (s *Store) CheckGift(ctx context.Context, o model.GiftOption) (string, error) {
	if o.LockedUntil.IsZero() {
		return "", ctx.Err()
	}
	return "Этот подарок можно будет отправить " + o.LockedUntil.Format("02.01.2006") + ".", ctx.Err()
}

// SendGift implements model.GiftSender in memory: the balance goes down, and
// the gift comes into the chat.
func (s *Store) SendGift(ctx context.Context, chat int64, order model.GiftOrder) (model.GiftReceipt, error) {
	if err := ctx.Err(); err != nil {
		return model.GiftReceipt{}, &model.GiftError{Err: err}
	}
	message := order.Message.Trimmed()
	if problem, ok := DemoGiftRefusals[message.Text]; ok {
		return model.GiftReceipt{}, &model.GiftError{Problem: problem, Err: fmt.Errorf("the demo refuses: %s", message.Text)}
	}
	taker := s.GiftTaker(chat)
	s.History(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	shop := s.giftShop()
	var sold *model.GiftOption
	for i := range shop.catalog {
		if shop.catalog[i].Gift.ID == order.Option.Gift.ID {
			sold = &shop.catalog[i]
		}
	}
	if sold == nil || !taker.Offered || !taker.Takes(*sold) {
		return model.GiftReceipt{}, &model.GiftError{Problem: model.GiftRefused}
	}
	if sold.Gift.ID == demoRaisedGift && !shop.raised {
		shop.raised = true
		sold.Gift.Stars += 25
	}
	price := sold.Price(order.Upgrade)
	switch {
	case sold.Gone():
		return model.GiftReceipt{}, &model.GiftError{Problem: model.GiftSoldOut}
	case sold.PerUserTotal > 0 && sold.PerUserRemains == 0:
		return model.GiftReceipt{}, &model.GiftError{Problem: model.GiftLimitReached}
	case price != order.Price:
		return model.GiftReceipt{}, &model.GiftError{Problem: model.GiftPriceChanged, Price: price}
	case price > shop.balance:
		return model.GiftReceipt{}, &model.GiftError{Problem: model.GiftNoStars, Missing: price - shop.balance}
	}
	shop.balance -= price
	if sold.PerUserTotal > 0 {
		sold.PerUserRemains--
	}
	if sold.Gift.Limited() {
		sold.Gift.Issued++
	}
	s.appendGiftLocked(chat, *sold, order, message, !taker.NoMessage)
	return model.GiftReceipt{Spent: price, Balance: shop.balance, BalanceKnown: true}, nil
}

// appendGiftLocked puts the gift sold in chat, as the message Telegram's
// answer to a payment brings; s.mu is held.
func (s *Store) appendGiftLocked(chat int64, sold model.GiftOption, order model.GiftOrder, message model.RichText, words bool) {
	h := s.histories[chat]
	id, date := model.MessageID(1), time.Now()
	if len(h.Messages) > 0 {
		last := h.Messages[len(h.Messages)-1]
		id = last.Key.MessageID + 1
		if date.Before(last.Date) {
			// The demo's last messages may be ahead of the clock.
			date = last.Date
		}
	}
	g := sold.Gift
	g.SenderID, g.SenderName, g.SenderHidden, g.UpgradePaid = s.me.ID, strings.TrimSpace(s.me.FirstName+" "+s.me.LastName), order.HideName, order.Upgrade
	if words && message.Text != "" {
		g.Message = &message
	}
	m := model.Message{Key: model.MessageKey{AccountID: "demo", ChatID: chat, MessageID: id}, Kind: model.MessageService, Outgoing: true,
		Date: date, SenderID: s.me.ID, SenderName: g.SenderName, ContentRevision: 1, Gift: &g,
		Service: &model.ServiceAction{Kind: model.ServiceStarGift, Count: order.Price}}
	h.Messages = append(append([]model.Message(nil), h.Messages...), m)
	h.Revision++
	s.histories[chat] = h
	for i := range s.chats {
		if s.chats[i].ID == chat {
			s.chats[i].Last = model.Preview{Service: &m, ID: id, Outgoing: true, Sent: true}
			s.chats[i].LastTime = m.Date
		}
	}
}
