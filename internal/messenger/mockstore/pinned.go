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
	chat = s.pinsOf(chat)
	// The chats of files and the newly converted group have no sample history.
	if s.pinnedHidden[chat] {
		return nil
	}
	return s.pinnedOf(chat)
}

// pinnedOf are the pinned messages of chat, hidden or not; s.mu is held.
func (s *Store) pinnedOf(chat int64) []model.MessageID {
	ids := append(pinnedFirst(chat), s.pinnedMore[chat]...)
	slices.Sort(ids)
	return slices.DeleteFunc(ids, func(id model.MessageID) bool {
		return s.unpinned[chat][id] || s.withheld.HidesPin(model.MessageKey{ChatID: chat, MessageID: id})
	})
}

// pinnedFirst are the messages pinned in chat as the demo starts.
func pinnedFirst(chat int64) []model.MessageID {
	switch topic := demoTopic(chat); {
	case topic != 0:
		return []model.MessageID{topic + 4, topic + 9}
	case chat <= demoThreadBase, chat == DemoDirChat, chat == DemoStickerChat, chat == DemoUpgradedGroup, chat == DemoEphemeral:
		return nil
	}
	return slices.Clone(demoPinned)
}

// demoTopic is the topic whose chat is chat, 0 for another chat.
func demoTopic(chat int64) model.MessageID {
	if chat > forumThreadBase || chat <= pinListBase {
		return 0
	}
	return model.MessageID((forumThreadBase - chat) % 1000)
}

// pinListBase is where the ids of the lists of pinned messages count down
// from, below the topics' ones.
const pinListBase = demoThreadBase - (int64(1) << 41)

// pinsOf is the chat whose pinned messages chat, which may be a list of them,
// has; s.mu is held.
func (s *Store) pinsOf(chat int64) int64 {
	if of, ok := s.pinLists[chat]; ok {
		return of
	}
	return chat
}

// realChat is pinsOf for who does not hold s.mu: the messages of a list are
// of its chat.
func (s *Store) realChat(chat int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pinsOf(chat)
}

// OpenPinnedList implements model.PinnedListSource.
func (s *Store) OpenPinnedList(chat int64, at model.MessageID) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	chat = s.pinsOf(chat)
	id := int64(0)
	for list, of := range s.pinLists {
		if of == chat {
			id = list
		}
	}
	if id == 0 {
		if s.pinLists == nil {
			s.pinLists = map[int64]int64{}
		}
		id = pinListBase - int64(len(s.pinLists))
		s.pinLists[id] = chat
	}
	if s.views == nil {
		s.views = map[int64]model.Viewport{}
	}
	delete(s.views, id)
	if at != 0 {
		s.views[id] = model.Viewport{AccountID: "demo", ChatID: id, AnchorMessageID: at}
	}
	return id
}

// pinnedHistory is the history of a list of pinned messages, ok false for
// another chat.
func (s *Store) pinnedHistory(list int64) (h model.History, ok bool) {
	s.mu.Lock()
	of, ok := s.pinLists[list]
	pinned, epoch := s.pinnedOf(of), s.pinEpoch
	s.mu.Unlock()
	if !ok {
		return h, false
	}
	h = s.History(of)
	h.Messages = slices.DeleteFunc(slices.Clone(h.Messages), func(m model.Message) bool { return !slices.Contains(pinned, m.Key.MessageID) })
	h.Revision += epoch
	h.Count, h.Counted = len(h.Messages), true
	return h, true
}

var (
	_ model.MessagePinner    = (*Store)(nil)
	_ model.MessageUnpinner  = (*Store)(nil)
	_ model.PinnedListSource = (*Store)(nil)
)

// CanPin implements model.MessagePinner.
func (s *Store) CanPin(chat int64, id model.MessageID) bool {
	if id <= 0 || !s.CanUnpin(chat, 0) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	chat = s.pinsOf(chat)
	pinned := slices.Contains(pinnedFirst(chat), id) && !s.unpinned[chat][id] || slices.Contains(s.pinnedMore[chat], id)
	return !pinned
}

// PinMessages implements model.MessagePinner in memory.
func (s *Store) PinMessages(ctx context.Context, chat int64, ids []model.MessageID, _ model.PinOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		chat = s.pinsOf(chat)
		s.pinEpoch++
		delete(s.pinnedHidden, chat)
		for _, id := range ids {
			delete(s.unpinned[chat], id)
			if slices.Contains(pinnedFirst(chat), id) || slices.Contains(s.pinnedMore[chat], id) {
				continue
			}
			if s.pinnedMore == nil {
				s.pinnedMore = map[int64][]model.MessageID{}
			}
			s.pinnedMore[chat] = append(slices.Clone(s.pinnedMore[chat]), id)
		}
	}()
	s.tellChanged()
	return nil
}

// CanUnpin implements model.MessageUnpinner: in the channels of others the
// demo's account may not.
func (s *Store) CanUnpin(chat int64, id model.MessageID) bool {
	chat = s.realChat(chat)
	c, ok := s.chatOf(chat)
	if demoTopic(chat) != 0 {
		c, ok = model.Chat{Kind: model.KindGroup}, true
	}
	if !ok || c.Kind == model.KindChannel && chat != 8 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return id == 0 || slices.Contains(s.pinnedOf(chat), id)
}

// WithholdPinned implements model.MessageUnpinner.
func (s *Store) WithholdPinned(chat int64, ids []model.MessageID) func() {
	return s.withholding(s.withheld.Pins(s.realChat(chat), ids))
}

// UnpinMessages implements model.MessageUnpinner in memory.
func (s *Store) UnpinMessages(ctx context.Context, chat int64, ids []model.MessageID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	chat = s.pinsOf(chat)
	s.pinEpoch++
	if len(ids) == 0 {
		ids = append(pinnedFirst(chat), s.pinnedMore[chat]...)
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

// HidePinned implements model.PinnedSource.
func (s *Store) HidePinned(chat int64) (undo func()) {
	set := func(hidden bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pinnedHidden == nil {
			s.pinnedHidden = map[int64]bool{}
		}
		s.pinnedHidden[s.pinsOf(chat)] = hidden
	}
	set(true)
	return func() { set(false) }
}

// LookupMessage finds a message of the demo chat's history.
func (s *Store) LookupMessage(chat int64, id model.MessageID) (model.Message, model.LookupState) {
	chat = s.realChat(chat)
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
