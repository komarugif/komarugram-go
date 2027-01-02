// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"komarugram/internal/messenger/model"
	"strconv"
	"time"

	"github.com/gotd/td/tg"
)

func giftRarity(raw tg.StarGiftAttributeRarityClass) int {
	switch r := raw.(type) {
	case *tg.StarGiftAttributeRarity:
		return r.Permille
	case *tg.StarGiftAttributeRarityUncommon:
		return model.RarityUncommon
	case *tg.StarGiftAttributeRarityRare:
		return model.RarityRare
	case *tg.StarGiftAttributeRarityEpic:
		return model.RarityEpic
	case *tg.StarGiftAttributeRarityLegendary:
		return model.RarityLegendary
	}
	return 0
}

// starGift is raw as the model has it, with the documents of its
// picture (a unique gift's model) and of a unique gift's pattern.
func starGift(raw tg.StarGiftClass) (*giftOf, tg.DocumentClass, tg.DocumentClass) {
	g := &giftOf{Gift: &model.Gift{}}
	var doc, pattern tg.DocumentClass
	switch gift := raw.(type) {
	case *tg.StarGift:
		g.ID = strconv.FormatInt(gift.ID, 10)
		g.Title = gift.Title
		g.Stars = gift.Stars
		g.Total = gift.AvailabilityTotal
		g.Issued = max(0, gift.AvailabilityTotal-gift.AvailabilityRemains)
		doc = gift.Sticker
	case *tg.StarGiftUnique:
		g.ID = strconv.FormatInt(gift.ID, 10)
		g.Title, g.Slug, g.Number, g.Unique = gift.Title, gift.Slug, gift.Num, true
		g.Total, g.Issued = gift.AvailabilityTotal, gift.AvailabilityIssued
		g.OwnerName, g.OwnerAddress, g.GiftAddress = gift.OwnerName, gift.OwnerAddress, gift.GiftAddress
		if owner, ok := gift.GetOwnerID(); ok && owner != nil {
			g.OwnerID = peerID(owner)
		}
		if host, ok := gift.GetHostID(); ok && host != nil {
			g.HostID = peerID(host)
		}
		for _, raw := range gift.Attributes {
			switch a := raw.(type) {
			case *tg.StarGiftAttributeModel:
				g.Model = a.Name
				g.ModelRarity = giftRarity(a.Rarity)
				doc = a.Document
			case *tg.StarGiftAttributePattern:
				g.Symbol = a.Name
				g.SymbolRarity = giftRarity(a.Rarity)
				pattern = a.Document
			case *tg.StarGiftAttributeBackdrop:
				g.Backdrop = a.Name
				g.BackdropRarity = giftRarity(a.Rarity)
				g.HasBackdrop = true
				g.CenterColor = uint32(a.CenterColor) & 0xffffff
				g.EdgeColor = uint32(a.EdgeColor) & 0xffffff
				g.PatternColor = uint32(a.PatternColor) & 0xffffff
				g.TextColor = uint32(a.TextColor) & 0xffffff
			case *tg.StarGiftAttributeOriginalDetails:
				if a.SenderID != nil {
					g.originalSender = peerID(a.SenderID)
				}
			}
		}
	}
	return g, doc, pattern
}

// namePeers names the owner and the host of a unique gift by name.
func (g *giftOf) namePeers(name func(int64) string) {
	if g.OwnerID != 0 {
		g.OwnerPeer = name(g.OwnerID)
	}
	if g.HostID != 0 {
		g.HostName = name(g.HostID)
	}
}

// giftOf is a gift being made: the model's, and who first sent a unique
// one (its original details), which stands for the sender none other names.
type giftOf struct {
	*model.Gift
	originalSender int64
	// own is set for a gift of a message that is its receiver's own, as it
	// came: not a channel's, nor one made unique since.
	own bool
}

func (s *Store) savedGiftMessage(ctx context.Context, peer peerRecord, saved tg.SavedStarGift, cursor string, index int) (model.Message, error) {
	g, doc, pattern := starGift(saved.Gift)
	g.SenderHidden = saved.NameHidden
	g.MsgID, g.SavedID, g.Unsaved, g.PinnedToTop, g.Refunded = saved.MsgID, saved.SavedID, saved.Unsaved, saved.PinnedToTop, saved.Refunded
	g.ConvertStars = saved.ConvertStars
	if text, ok := saved.GetMessage(); ok && text.Text != "" {
		g.Message = &model.RichText{Text: text.Text, Entities: convertEntities(text.Entities)}
	}
	// The sender of a hidden name is told to whom the gift is, as Telegram
	// Desktop shows them and that only they see it.
	manages := s.managesGifts(peer)
	if saved.FromID != nil && (!saved.NameHidden || manages) {
		g.SenderID = peerID(saved.FromID)
	}
	if g.SenderID == 0 && (!g.SenderHidden || manages) {
		g.SenderID = g.originalSender
	}
	s.history.mu.Lock()
	g.SenderName = s.history.peers[g.SenderID].Name
	g.namePeers(func(id int64) string { return s.history.peers[id].Name })
	s.history.mu.Unlock()
	// Multiple identical standard gifts may have the same catalogue ID. Use the
	// saved instance identity, with an opaque page fallback for public profiles.
	identity := fmt.Sprintf("%s/%d/%d", g.ID, saved.SavedID, saved.MsgID)
	if saved.SavedID == 0 && saved.MsgID == 0 {
		identity += fmt.Sprintf("/%d/%d/%s/%d", saved.Date, g.SenderID, cursor, index)
	}
	h := fnv.New64a()
	h.Write([]byte(identity))
	id := -int(h.Sum64()&0x3fffffffffffffff) - 1
	m, err := s.collectionMessage(ctx, peer, &tg.Message{ID: id, Date: saved.Date, Media: &tg.MessageMediaDocument{Document: doc}})
	if err != nil {
		return m, err
	}
	m.Gift = g.Gift
	m.SenderID = g.SenderID
	m.SenderName = g.SenderName
	if pattern != nil {
		p, e := s.collectionMessage(ctx, peer, &tg.Message{ID: id, Media: &tg.MessageMediaDocument{Document: pattern}})
		if e != nil {
			return m, e
		}
		g.Pattern = p.Media
	}
	// Refreshing an expired gift uses the same Telegram collection, never the
	// unrelated story/message namespace that happens to share a numeric ID.
	for _, media := range []*model.MessageMedia{m.Media, g.Pattern} {
		if media == nil {
			continue
		}
		c := s.history
		c.mu.Lock()
		ref := c.refs[media.ID]
		ref.Gift = true
		ref.GiftChat = peerID(peer.output())
		ref.GiftOffset = cursor
		c.refs[media.ID] = ref
		cache := c.cache
		c.mu.Unlock()
		if cache != nil {
			if e := ifRoom(cache.Put(ctx, "ref/"+media.ID, ref)); e != nil {
				return m, e
			}
		}
	}
	return m, nil
}

// actionGift is the gift a service message tells of, nil for none, with
// the documents of its picture and pattern (starGift).
func actionGift(raw tg.MessageActionClass, names map[int64]string) (*giftOf, tg.DocumentClass, tg.DocumentClass) {
	var g *giftOf
	var doc, pattern tg.DocumentClass
	var from tg.PeerClass
	var text tg.TextWithEntities
	switch a := raw.(type) {
	case *tg.MessageActionStarGift:
		g, doc, pattern = starGift(a.Gift)
		g.SenderHidden = a.NameHidden
		from, _ = a.GetFromID()
		text, _ = a.GetMessage()
		g.ConvertStars, g.Saved, g.Converted, g.Refunded = a.ConvertStars, a.Saved, a.Converted, a.Refunded
		// Telegram Desktop's starsUpgradedBySender.
		g.UpgradePaid = a.UpgradeStars > 0
		g.own = a.Peer == nil && a.SavedID == 0 && a.ToID == nil && !a.Upgraded && !a.PrepaidUpgrade
		g.MsgID = a.GiftMsgID
	case *tg.MessageActionStarGiftUnique:
		g, doc, pattern = starGift(a.Gift)
		g.SenderHidden = a.NameHidden
		from, _ = a.GetFromID()
		text, _ = a.GetMessage()
		g.Saved, g.Refunded, g.Upgrade = a.Saved, a.Refunded, a.Upgrade
	default:
		return nil, nil, nil
	}
	if from != nil && !g.SenderHidden {
		g.SenderID = peerID(from)
	}
	if g.SenderID == 0 && !g.SenderHidden {
		g.SenderID = g.originalSender
	}
	g.SenderName = names[g.SenderID]
	g.namePeers(func(id int64) string { return names[id] })
	if text.Text != "" {
		g.Message = &model.RichText{Text: text.Text, Entities: convertEntities(text.Entities)}
	}
	return g, doc, pattern
}

// geoPlace is the place of a point, nil for an empty one.
func geoPlace(raw tg.GeoPointClass) *model.Place {
	p, ok := raw.(*tg.GeoPoint)
	if !ok {
		return nil
	}
	return &model.Place{Lat: p.Lat, Long: p.Long}
}

// managesGifts tells whether the account shows, hides and pins the gifts
// of peer, and sees the hidden ones: its own, and a channel's it owns or
// posts to, as Telegram Desktop's canManageGifts.
func (s *Store) managesGifts(peer peerRecord) bool {
	if peer.Kind == "user" {
		return peer.Rights.Self || peer.ID == s.Me().ID
	}
	return peer.Rights.Creator || peer.Rights.Post
}

// inputSavedGift names gift to Telegram among the saved gifts of peer.
func inputSavedGift(peer peerRecord, gift model.Gift) (tg.InputSavedStarGiftClass, error) {
	switch {
	case gift.SavedID != 0:
		return &tg.InputSavedStarGiftChat{Peer: peer.input(), SavedID: gift.SavedID}, nil
	case gift.MsgID != 0:
		return &tg.InputSavedStarGiftUser{MsgID: gift.MsgID}, nil
	}
	return nil, errors.New("the gift is not one of the saved gifts")
}

// giftPeer is the record of chat and the API, for a call about its gifts.
func (s *Store) giftPeer(chat int64) (peerRecord, *tg.Client, error) {
	s.history.mu.Lock()
	api := s.history.api
	peer, ok := s.history.peers[chat]
	s.history.mu.Unlock()
	switch {
	case api == nil:
		return peer, nil, errNotConnected
	case !ok:
		return peer, nil, fmt.Errorf("unknown chat %d", chat)
	}
	return peer, api, nil
}

// ShowGift implements model.GiftManager.
func (s *Store) ShowGift(ctx context.Context, chat int64, gift model.Gift, show bool) error {
	peer, api, err := s.giftPeer(chat)
	if err != nil {
		return err
	}
	in, err := inputSavedGift(peer, gift)
	if err != nil {
		return err
	}
	_, err = api.PaymentsSaveStarGift(ctx, &tg.PaymentsSaveStarGiftRequest{Unsave: !show, Stargift: in})
	return err
}

// defaultPinnedGifts is Telegram Desktop's pinnedGiftsLimit before the
// configuration tells one.
const defaultPinnedGifts = 6

// PinGift implements model.GiftManager as Telegram Desktop's togglePinned:
// the gifts pinned now are asked for, those first in their order (they
// come before the rest), and the one pinned goes after them, the first
// ones kept up to the limit.
func (s *Store) PinGift(ctx context.Context, chat int64, gift model.Gift, pin bool) ([]model.Gift, error) {
	peer, api, err := s.giftPeer(chat)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	limit := s.pinnedGifts
	s.mu.RUnlock()
	if limit <= 0 {
		limit = defaultPinnedGifts
	}
	res, err := api.PaymentsGetSavedStarGifts(ctx, &tg.PaymentsGetSavedStarGiftsRequest{Peer: peer.input(), Limit: limit})
	if err != nil {
		return nil, err
	}
	var pinned []model.Gift
	for _, saved := range res.Gifts {
		g := model.Gift{MsgID: saved.MsgID, SavedID: saved.SavedID, PinnedToTop: saved.PinnedToTop}
		if !saved.PinnedToTop || g.SameSaved(gift) {
			continue
		}
		if pin && len(pinned) >= limit-1 {
			break
		}
		pinned = append(pinned, g)
	}
	if pin {
		pinned = append(pinned, gift)
	}
	if err := togglePinnedGifts(ctx, api, peer, pinned); err != nil {
		return nil, err
	}
	return pinned, nil
}

// ReorderPinnedGifts implements model.GiftManager: Telegram takes the
// gifts pinned in their new order, all of them, as it takes a pin.
func (s *Store) ReorderPinnedGifts(ctx context.Context, chat int64, pinned []model.Gift) error {
	peer, api, err := s.giftPeer(chat)
	if err != nil {
		return err
	}
	return togglePinnedGifts(ctx, api, peer, pinned)
}

// togglePinnedGifts makes pinned the gifts pinned to the top of the
// profile of peer, in their order: payments.toggleStarGiftsPinnedToTop.
func togglePinnedGifts(ctx context.Context, api *tg.Client, peer peerRecord, pinned []model.Gift) error {
	items := make([]tg.InputSavedStarGiftClass, 0, len(pinned))
	for _, g := range pinned {
		in, err := inputSavedGift(peer, g)
		if err != nil {
			return err
		}
		items = append(items, in)
	}
	_, err := api.PaymentsToggleStarGiftsPinnedToTop(ctx, &tg.PaymentsToggleStarGiftsPinnedToTopRequest{Peer: peer.input(), Stargift: items})
	return err
}

// defaultGiftConvertPeriod is Telegram Desktop's stargiftConvertPeriodMax
// before the configuration tells one.
const defaultGiftConvertPeriod = 90 * 24 * time.Hour

// ConvertPeriod implements model.GiftManager.
func (s *Store) ConvertPeriod() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.giftConvertPeriod > 0 {
		return s.giftConvertPeriod
	}
	return defaultGiftConvertPeriod
}

// ConvertGift implements model.GiftManager. The message a gift came in
// tells at once that it was converted, in the chat it is known to be in.
func (s *Store) ConvertGift(ctx context.Context, chat int64, gift model.Gift) error {
	peer, api, err := s.giftPeer(chat)
	if err != nil {
		return err
	}
	in, err := inputSavedGift(peer, gift)
	if err != nil {
		return err
	}
	converted, err := api.PaymentsConvertStarGift(ctx, in)
	if err != nil {
		return err
	}
	if !converted {
		return errors.New("Telegram did not convert the gift")
	}
	if gift.SavedID != 0 || gift.MsgID == 0 {
		return nil
	}
	// Opened from the profile, the gift's message is in the chat with its
	// sender.
	for _, at := range []int64{chat, gift.SenderID} {
		if at == 0 || s.changeMessage(at, gift.MsgID, func(m *model.Message) {
			if m.Gift != nil && !m.Gift.Unique {
				g := *m.Gift
				g.Converted = true
				m.Gift = &g
			}
		}) {
			break
		}
	}
	return nil
}
