// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"testing"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// Locations, live ones, venues and contacts come into the history as what
// the client draws of them, and the chat list names them.
func TestPlacesAndContactsConverted(t *testing.T) {
	point := &tg.GeoPoint{Lat: 55.75, Long: 37.62}
	cases := []struct {
		media tg.MessageMediaClass
		check func(model.Message) bool
		key   string
	}{
		{&tg.MessageMediaGeo{Geo: point}, func(m model.Message) bool {
			return m.Place != nil && m.Place.Lat == 55.75 && m.Place.Live == 0 && m.Place.Title == ""
		}, "preview.location"},
		{&tg.MessageMediaGeoLive{Geo: point, Period: 900}, func(m model.Message) bool {
			return m.Place != nil && m.Place.Live == 15*time.Minute
		}, "preview.location"},
		{&tg.MessageMediaVenue{Geo: point, Title: "Square", Address: "Moscow"}, func(m model.Message) bool {
			return m.Place != nil && m.Place.Title == "Square" && m.Place.Address == "Moscow"
		}, "preview.location"},
		{&tg.MessageMediaGeo{Geo: &tg.GeoPointEmpty{}}, func(m model.Message) bool { return m.Place == nil }, ""},
		{&tg.MessageMediaContact{PhoneNumber: "+100", FirstName: "Ann", LastName: "Lee", UserID: 9}, func(m model.Message) bool {
			return m.Contact != nil && m.Contact.Name() == "Ann Lee" && m.Contact.Phone == "+100" && m.Contact.UserID == 9
		}, "preview.contact"},
	}
	for i, c := range cases {
		m := convertOne(t, &tg.Message{ID: i + 1, PeerID: &tg.PeerUser{UserID: 5}, Date: 10, Media: c.media})
		if !c.check(m) || m.PreviewMediaKey() != c.key {
			t.Errorf("%T: %+v %+v, preview %q", c.media, m.Place, m.Contact, m.PreviewMediaKey())
		}
	}
}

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
	plush := &tg.StarGiftUnique{ID: 6, Title: "Plush", Slug: "Plush-7", Num: 7, OwnerAddress: "UQowner", GiftAddress: "EQgift", Attributes: []tg.StarGiftAttributeClass{
		&tg.StarGiftAttributeModel{Name: "Astronaut", Document: sticker, Rarity: &tg.StarGiftAttributeRarity{Permille: 12}},
		&tg.StarGiftAttributePattern{Name: "Star", Document: pattern},
		&tg.StarGiftAttributeBackdrop{Name: "Sapphire", CenterColor: 0x5b8fd6, EdgeColor: 0x2a4d8c, PatternColor: 0x1b3366, TextColor: 0xc8dcff},
	}}
	plush.SetHostID(&tg.PeerUser{UserID: 42})
	unique := &tg.MessageActionStarGiftUnique{Upgrade: true, Gift: plush}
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
	// Kept on the blockchain, hosted by an account Telegram names.
	if !u.OnBlockchain() || u.BlockchainAddress() != "EQgift" || u.OwnerAddress != "UQowner" || u.HostID != 42 || u.HostName != "Ann" || u.OwnerID != 0 {
		t.Fatalf("unique gift's owner %+v", u)
	}
	s.history.mu.Lock()
	picture, hasPicture := s.history.refs["document/71"]
	_, hasPattern := s.history.refs["document/72"]
	s.history.mu.Unlock()
	if !hasPicture || picture.ID != 71 || !hasPattern {
		t.Fatalf("the gift's pictures are not located: %+v %v %v", picture, hasPicture, hasPattern)
	}
}
