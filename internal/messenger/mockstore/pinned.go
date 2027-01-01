// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

// demoPinned are the messages pinned in each demo chat: a few along its
// history, and the one its pin service message names.
var demoPinned = []model.MessageID{35, 140, 240, 330}

// PinnedMessages returns the demo chat's pinned messages until they are
// hidden.
func (s *Store) PinnedMessages(chat int64) []model.MessageID {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The directory and the newly converted group have no sample history.
	if s.pinnedHidden[chat] {
		return nil
	}
	return s.pinnedOf(chat)
}

// pinnedOf are the pinned messages of chat, hidden or not; s.mu is held.
func (s *Store) pinnedOf(chat int64) []model.MessageID {
	if chat == DemoDirChat || chat == DemoUpgradedGroup || chat == DemoEphemeral {
		return nil
	}
	ids := append(slices.Clone(demoPinned), s.pinnedMore[chat]...)
	slices.Sort(ids)
	return slices.DeleteFunc(ids, func(id model.MessageID) bool {
		return s.unpinned[chat][id] || s.withheld.HidesPin(model.MessageKey{ChatID: chat, MessageID: id})
	})
}

var (
	_ model.MessagePinner   = (*Store)(nil)
	_ model.MessageUnpinner = (*Store)(nil)
)

// CanPin implements model.MessagePinner.
func (s *Store) CanPin(chat int64, id model.MessageID) bool {
	if id <= 0 || !s.CanUnpin(chat, 0) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pinned := slices.Contains(demoPinned, id) && !s.unpinned[chat][id] || slices.Contains(s.pinnedMore[chat], id)
	return !pinned
}

// PinMessage implements model.MessagePinner in memory.
func (s *Store) PinMessage(ctx context.Context, chat int64, id model.MessageID, _ model.PinOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.unpinned[chat], id)
		delete(s.pinnedHidden, chat)
		if slices.Contains(demoPinned, id) || slices.Contains(s.pinnedMore[chat], id) {
			return
		}
		if s.pinnedMore == nil {
			s.pinnedMore = map[int64][]model.MessageID{}
		}
		s.pinnedMore[chat] = append(slices.Clone(s.pinnedMore[chat]), id)
	}()
	s.tellChanged()
	return nil
}

// CanUnpin implements model.MessageUnpinner: in the channels of others the
// demo's account may not.
func (s *Store) CanUnpin(chat int64, id model.MessageID) bool {
	c, ok := s.chatOf(chat)
	if !ok || c.Kind == model.KindChannel && chat != 8 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return id == 0 || slices.Contains(s.pinnedOf(chat), id)
}

// WithholdPinned implements model.MessageUnpinner.
func (s *Store) WithholdPinned(chat int64, ids []model.MessageID) func() {
	return s.withholding(s.withheld.Pins(chat, ids))
}

// UnpinMessages implements model.MessageUnpinner in memory.
func (s *Store) UnpinMessages(ctx context.Context, chat int64, ids []model.MessageID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ids) == 0 {
		ids = append(slices.Clone(demoPinned), s.pinnedMore[chat]...)
	}
	if s.unpinned == nil {
		s.unpinned = map[int64]map[model.MessageID]bool{}
	}
	if s.unpinned[chat] == nil {
		s.unpinned[chat] = map[model.MessageID]bool{}
	}
	for _, id := range ids {
		s.unpinned[chat][id] = true
	}
	if more := s.pinnedMore[chat]; len(more) > 0 {
		s.pinnedMore[chat] = slices.DeleteFunc(more, func(id model.MessageID) bool { return s.unpinned[chat][id] })
	}
	return nil
}

func (s *Store) HidePinned(chat int64) (undo func()) {
	set := func(hidden bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pinnedHidden == nil {
			s.pinnedHidden = map[int64]bool{}
		}
		s.pinnedHidden[chat] = hidden
	}
	set(true)
	return func() { set(false) }
}

// LookupMessage finds a message of the demo chat's history.
func (s *Store) LookupMessage(chat int64, id model.MessageID) (model.Message, model.LookupState) {
	// A channel's first message tells its creation, as Telegram's does, over
	// the demo's own.
	if id == 1 {
		for _, c := range s.chats {
			if c.ID == chat && c.Kind == model.KindChannel {
				return model.Message{Key: model.MessageKey{ChatID: chat, MessageID: 1}, Date: s.created.AddDate(-1, -2, -3), Post: true,
					Service: &model.ServiceAction{Kind: model.ServiceCreateChannel, Title: c.Title}}, model.LookupFound
			}
		}
	}
	for _, m := range s.History(chat).Messages {
		if m.Key.MessageID == id {
			return m, model.LookupFound
		}
	}
	return model.Message{}, model.LookupGone
}
