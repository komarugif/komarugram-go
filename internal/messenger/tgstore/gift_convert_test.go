// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// Of the gifts of the history the account may convert those it got itself
// and did not make unique: Telegram takes each by the message it came in.
func TestHistoryGiftsToConvert(t *testing.T) {
	gift := func(change func(*tg.MessageService, *tg.MessageActionStarGift)) *model.Gift {
		a := &tg.MessageActionStarGift{Gift: &tg.StarGift{ID: 5, Stars: 50}, ConvertStars: 43}
		m := &tg.MessageService{ID: 77, PeerID: &tg.PeerUser{UserID: 42}, Date: 10, Action: a}
		change(m, a)
		out, _ := convertMessage("a", m, nil)
		return out.Gift
	}
	if g := gift(func(*tg.MessageService, *tg.MessageActionStarGift) {}); !g.CanConvert() || g.MsgID != 77 {
		t.Errorf("a gift got: %+v", g)
	}
	if g := gift(func(m *tg.MessageService, _ *tg.MessageActionStarGift) {
		m.Out, m.FromID = true, &tg.PeerUser{UserID: 42}
	}); !g.CanConvert() {
		t.Errorf("a gift to oneself: %+v", g)
	}
	for name, change := range map[string]func(*tg.MessageService, *tg.MessageActionStarGift){
		"sent": func(m *tg.MessageService, _ *tg.MessageActionStarGift) { m.Out = true },
		"channel": func(_ *tg.MessageService, a *tg.MessageActionStarGift) {
			a.Peer, a.SavedID = &tg.PeerChannel{ChannelID: 8}, 3
		},
		"upgraded":  func(_ *tg.MessageService, a *tg.MessageActionStarGift) { a.Upgraded = true },
		"converted": func(_ *tg.MessageService, a *tg.MessageActionStarGift) { a.Converted = true },
		"refunded":  func(_ *tg.MessageService, a *tg.MessageActionStarGift) { a.Refunded = true },
		"no Stars":  func(_ *tg.MessageService, a *tg.MessageActionStarGift) { a.ConvertStars = 0 },
	} {
		if g := gift(change); g.CanConvert() {
			t.Errorf("%s: may be converted: %+v", name, g)
		}
	}
}

func TestConvertGift(t *testing.T) {
	s := testStore(t)
	s.me.ID = 1
	var asked []tg.InputSavedStarGiftClass
	answer, refusal := bin.Encoder(&tg.BoolTrue{}), error(nil)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.PaymentsConvertStarGiftRequest)
		if !ok {
			return nil, fmt.Errorf("unexpected %T", in)
		}
		asked = append(asked, r.Stargift)
		return answer, refusal
	})
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 1, Self: true}, &tg.User{ID: 42, FirstName: "Ann"}}, nil)
	kept := func(id int) model.Message {
		return model.Message{Key: model.MessageKey{AccountID: s.history.account, ChatID: 42, MessageID: model.MessageID(id)}, Gift: &model.Gift{MsgID: id, ConvertStars: 43}}
	}
	s.history.histories[42] = &model.History{Messages: []model.Message{kept(77), kept(78)}}
	converted := func(i int) bool { return s.history.histories[42].Messages[i].Gift.Converted }

	// From the profile, where the chat of the gift is its sender's.
	if err := s.ConvertGift(t.Context(), 1, model.Gift{MsgID: 77, SenderID: 42}); err != nil {
		t.Fatal(err)
	}
	if g, ok := asked[0].(*tg.InputSavedStarGiftUser); !ok || g.MsgID != 77 || !converted(0) || converted(1) {
		t.Fatalf("asked %+v; converted %v, %v", asked[0], converted(0), converted(1))
	}
	// Telegram's refusal leaves the gift as it is.
	for _, answers := range []struct {
		answer bin.Encoder
		err    error
	}{{&tg.BoolFalse{}, nil}, {nil, tgerr.New(400, "MESSAGE_ID_INVALID")}} {
		answer, refusal = answers.answer, answers.err
		if err := s.ConvertGift(t.Context(), 42, model.Gift{MsgID: 78}); err == nil || converted(1) {
			t.Fatalf("refused: %v, converted %v", err, converted(1))
		}
	}
	if s.ConvertPeriod() != defaultGiftConvertPeriod {
		t.Fatal("no time to convert a gift before the configuration")
	}
}
