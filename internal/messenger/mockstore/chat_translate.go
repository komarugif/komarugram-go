// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

// TranslateMessages has no translator in the demo: it marks each text
// with the language asked, as TranslateNewsPosts does.
func (s *Store) TranslateMessages(ctx context.Context, chat int64, ids []model.MessageID, to string, fromNews bool) ([]model.TranslatedText, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h := s.History(chat)
	out := make([]model.TranslatedText, len(ids))
	for i, id := range ids {
		at := slices.IndexFunc(h.Messages, func(m model.Message) bool { return m.Key.MessageID == id })
		if at < 0 || h.Messages[at].Text == "" {
			continue
		}
		m := h.Messages[at]
		mark := "[" + to + "] "
		entities := slices.Clone(m.Entities)
		for j := range entities {
			entities[j].Offset += len(mark)
		}
		out[i] = model.TranslatedText{Text: mark + m.Text, Entities: entities}
	}
	return out, nil
}

// ChatAutoTranslated: no channel of the demo translates itself.
func (s *Store) ChatAutoTranslated(chat int64) bool { return false }

// ChatTranslationHidden tells the bars the demo hid, in memory.
func (s *Store) ChatTranslationHidden(ctx context.Context, chat int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.translationHidden[chat], ctx.Err()
}

// SetChatTranslationHidden keeps it, as Telegram would.
func (s *Store) SetChatTranslationHidden(ctx context.Context, chat int64, hidden bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.translationHidden == nil {
		s.translationHidden = map[int64]bool{}
	}
	s.translationHidden[chat] = hidden
	return nil
}
