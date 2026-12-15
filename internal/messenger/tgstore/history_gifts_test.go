// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"testing"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// A gift's service message carries the gift with its picture, which
// downloads as the message's media do; a unique gift, its pattern and
// attributes too.
func TestGiftMessagesConverted(t *testing.T) {
	s := testStore(t)
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 42, FirstName: "Ann"}}, nil)
	sticker := &tg.Document{ID: 71, AccessHash: 1, MimeType: "application/x-tgsticker", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeSticker{Alt: "🧸"}}}
	pattern := &tg.Document{ID: 72, AccessHash: 2, MimeType: "application/x-tgsticker", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeSticker{Alt: "⭐"}}}
	gift := &tg.MessageActionStarGift{Gift: &tg.StarGift{ID: 5, Title: "Bear", Stars: 15, Sticker: sticker, AvailabilityTotal: 1000, AvailabilityRemains: 10}, ConvertStars: 13, Saved: true}
	gift.SetFromID(&tg.PeerUser{UserID: 42})
	gift.SetMessage(tg.TextWithEntities{Text: "Happy birthday"})
	unique := &tg.MessageActionStarGiftUnique{Upgrade: true, Gift: &tg.StarGiftUnique{ID: 6, Title: "Plush", Slug: "Plush-7", Num: 7, Attributes: []tg.StarGiftAttributeClass{
		&tg.StarGiftAttributeModel{Name: "Astronaut", Document: sticker, Rarity: &tg.StarGiftAttributeRarity{Permille: 12}},
		&tg.StarGiftAttributePattern{Name: "Star", Document: pattern},
		&tg.StarGiftAttributeBackdrop{Name: "Sapphire", CenterColor: 0x5b8fd6, EdgeColor: 0x2a4d8c, PatternColor: 0x1b3366, TextColor: 0xc8dcff},
	}}}
	msgs, err := s.ingest(context.Background(), []tg.MessageClass{
		&tg.MessageService{ID: 1, PeerID: &tg.PeerUser{UserID: 42}, Date: 10, Action: gift},
		&tg.MessageService{ID: 2, PeerID: &tg.PeerUser{UserID: 42}, Date: 11, Action: unique},
	}, false, 0)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("ingest: %v, %d messages", err, len(msgs))
	}
	g := msgs[0].Gift
	if g == nil || g.Title != "Bear" || g.Stars != 15 || g.ConvertStars != 13 || !g.Saved || !g.Limited() || g.Total != 1000 || g.SenderID != 42 || g.SenderName != "Ann" || g.Message == nil || g.Message.Text != "Happy birthday" {
		t.Fatalf("gift %+v", g)
	}
	if msgs[0].Media != nil || g.Sticker == nil || g.Sticker.ID != "document/71" || msgs[0].Kind != model.MessageService || msgs[0].Service.Kind != model.ServiceStarGift {
		t.Fatalf("gift's message %+v, picture %+v", msgs[0], g.Sticker)
	}
	u := msgs[1].Gift
	if u == nil || !u.Unique || !u.Upgrade || u.Number != 7 || u.Model != "Astronaut" || u.ModelRarity != 12 || u.Symbol != "Star" || !u.HasBackdrop || u.TextColor != 0xc8dcff || u.Pattern == nil || u.Pattern.ID != "document/72" {
		t.Fatalf("unique gift %+v", u)
	}
	s.history.mu.Lock()
	picture, hasPicture := s.history.refs["document/71"]
	_, hasPattern := s.history.refs["document/72"]
	s.history.mu.Unlock()
	if !hasPicture || picture.ID != 71 || !hasPattern {
		t.Fatalf("the gift's pictures are not located: %+v %v %v", picture, hasPicture, hasPattern)
	}
}
