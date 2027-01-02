// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"errors"
	"slices"
	"time"

	"komarugram/internal/messenger/model"
)

var _ model.GiftManager = (*Store)(nil)

// demoGifts are what became of the demo's own gifts, which it shows,
// hides and pins in memory: nothing reaches Telegram.
type demoGifts struct {
	set       bool
	hidden    map[int]bool
	pinned    []int
	converted map[int]bool
}

// demoPinnedGifts is Telegram's limit of gifts pinned, by default.
const demoPinnedGifts = 6

// giftsOf are the saved gifts of chat, pinned first, as Telegram lists
// them. The account's own have the ids that manage them; one of them is
// hidden, which only the account sees, and two unique ones are pinned,
// which a drag puts in another order.
func (s *Store) giftsOf(chat int64) []model.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	own := chat == s.me.ID
	if own && !s.gifts.set {
		s.gifts = demoGifts{set: true, hidden: map[int]bool{3: true}, pinned: []int{2, 6}}
	}
	out := make([]model.Message, 9)
	for i := range out {
		out[i] = demoGift(chat, i)
		if !own {
			continue
		}
		g := out[i].Gift
		g.MsgID = i + 1
		g.Unsaved = s.gifts.hidden[g.MsgID]
		g.PinnedToTop = slices.Contains(s.gifts.pinned, g.MsgID)
		// Of late, for Telegram to give Stars for those not unique.
		out[i].Date = s.created.Add(-time.Duration(24*i+3) * time.Hour)
		if !g.Unique {
			g.Stars, g.ConvertStars = 50, 43
		}
	}
	rank := func(m model.Message) int {
		if i := slices.Index(s.gifts.pinned, m.Gift.MsgID); own && i >= 0 {
			return i
		}
		return len(s.gifts.pinned)
	}
	out = slices.DeleteFunc(out, func(m model.Message) bool { return own && s.gifts.converted[m.Gift.MsgID] })
	slices.SortStableFunc(out, func(a, b model.Message) int { return rank(a) - rank(b) })
	return out
}

// ShowGift implements model.GiftManager on the demo's own gifts.
func (s *Store) ShowGift(_ context.Context, chat int64, gift model.Gift, show bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if chat != s.me.ID || gift.MsgID == 0 {
		return errors.New("not a gift of the account's")
	}
	s.gifts.hidden[gift.MsgID] = !show
	if !show {
		s.gifts.pinned = slices.DeleteFunc(s.gifts.pinned, func(id int) bool { return id == gift.MsgID })
	}
	return nil
}

// PinGift implements model.GiftManager as the store of Telegram does.
func (s *Store) PinGift(_ context.Context, chat int64, gift model.Gift, pin bool) ([]model.Gift, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if chat != s.me.ID || gift.MsgID == 0 {
		return nil, errors.New("not a gift of the account's")
	}
	var pinned []int
	for _, id := range s.gifts.pinned {
		if id == gift.MsgID {
			continue
		}
		if pin && len(pinned) >= demoPinnedGifts-1 {
			break
		}
		pinned = append(pinned, id)
	}
	if pin {
		pinned = append(pinned, gift.MsgID)
	}
	s.gifts.pinned = pinned
	out := make([]model.Gift, len(pinned))
	for i, id := range pinned {
		out[i] = model.Gift{MsgID: id, PinnedToTop: true}
	}
	return out, nil
}

// ReorderPinnedGifts implements model.GiftManager on the demo's own gifts.
func (s *Store) ReorderPinnedGifts(_ context.Context, chat int64, pinned []model.Gift) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if chat != s.me.ID {
		return errors.New("not a gift of the account's")
	}
	order := make([]int, 0, len(pinned))
	for _, g := range pinned {
		if g.MsgID == 0 {
			return errors.New("not a gift of the account's")
		}
		order = append(order, g.MsgID)
	}
	s.gifts.pinned = order
	return nil
}

// ConvertPeriod implements model.GiftManager: as long as Telegram's, or
// longer, for the gift of a demo chat, whose messages keep their dates.
func (s *Store) ConvertPeriod() time.Duration {
	const day = 24 * time.Hour
	return max(90*day, s.created.Sub(demoHistoryStart)+60*day)
}

// ConvertGift implements model.GiftManager on the demo's own gifts, and on
// the one a chat of the demo has.
func (s *Store) ConvertGift(_ context.Context, chat int64, gift model.Gift) error {
	if !gift.CanConvert() {
		return errors.New("not a gift to convert")
	}
	s.mu.Lock()
	if chat == s.me.ID {
		if s.gifts.converted == nil {
			s.gifts.converted = map[int]bool{}
		}
		s.gifts.converted[gift.MsgID] = true
		s.mu.Unlock()
		return nil
	}
	h := s.histories[chat]
	h.Messages = slices.Clone(h.Messages)
	for i := range h.Messages {
		m := &h.Messages[i]
		if m.Gift != nil && m.Gift.MsgID == gift.MsgID {
			g := *m.Gift
			g.Converted = true
			m.Gift = &g
			m.ContentRevision = model.Revision(*m)
			h.Revision++
		}
	}
	s.histories[chat] = h
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}
