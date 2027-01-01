package mockstore

import (
	"context"
	"komarugram/internal/messenger/model"
)

func (s *Store) DeleteMessages(ctx context.Context, chat int64, ids []model.MessageID, _ bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if chat == DemoEphemeral && len(ids) == 1 && ids[0] < 0 {
		return s.deletePrivate(ids[0])
	}
	chat = s.realChat(chat)
	s.History(chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	remove := map[model.MessageID]bool{}
	for _, id := range ids {
		remove[id] = true
	}
	h := s.histories[chat]
	messages := make([]model.Message, 0, len(h.Messages))
	if s.erased == nil {
		s.erased = map[model.MessageKey]bool{}
	}
	for _, m := range h.Messages {
		if !remove[m.Key.MessageID] {
			messages = append(messages, m)
		} else {
			s.erased[m.Key] = true
		}
	}
	h.Messages = messages
	h.Revision++
	s.histories[chat] = h
	s.setLast(chat, messages)
	return nil
}

// MessageErased implements model.ErasedMessages.
func (s *Store) MessageErased(key model.MessageKey) bool {
	if s.withheld.Hides(key) {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.erased[key]
}
