// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
	"strings"

	"komarugram/internal/messenger/model"
)

func (s *Store) NewsAvailable() bool { return true }

// The demo opens the same channel messages a click in its feed points to.
func (s *Store) News(ctx context.Context, tab model.NewsTab, _ model.NewsPosition) (model.NewsBatch, error) {
	channels := s.Chats()
	order := []int64{13, 8, 4}
	if tab == model.NewsAdded {
		order = []int64{13, 4, 8}
	} else {
		s.mu.Lock()
		selected := slices.Clone(s.newsInterests)
		s.mu.Unlock()
		slices.SortStableFunc(order, func(a, b int64) int {
			if slices.Contains(selected, int(a)) == slices.Contains(selected, int(b)) {
				return 0
			}
			if slices.Contains(selected, int(a)) {
				return -1
			}
			return 1
		})
	}
	out := model.NewsBatch{Channels: make(map[int64]model.Chat)}
	for _, id := range order {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		i := slices.IndexFunc(channels, func(c model.Chat) bool { return c.ID == id && c.Kind == model.KindChannel })
		if i < 0 {
			continue
		}
		h := s.History(id)
		for j := len(h.Messages) - 1; j >= 0; j-- {
			m := h.Messages[j]
			if m.Post && !m.Deleted {
				out.Channels[id] = channels[i]
				start := j
				for start > 0 && m.GroupedID != 0 && h.Messages[start-1].GroupedID == m.GroupedID {
					start--
				}
				out.Messages = append(out.Messages, h.Messages[start:j+1]...)
				break
			}
		}
	}
	return out, nil
}

func (s *Store) SearchNews(ctx context.Context, query string) (model.NewsBatch, error) {
	b, err := s.News(ctx, model.NewsForYou, model.NewsPosition{})
	query = strings.ToLower(strings.TrimSpace(query))
	var matches []model.Message
	for i := 0; i < len(b.Messages); {
		first := b.Messages[i]
		end := i + 1
		for end < len(b.Messages) && first.GroupedID != 0 && b.Messages[end].GroupedID == first.GroupedID && b.Messages[end].Key.ChatID == first.Key.ChatID {
			end++
		}
		post := b.Messages[i:end]
		if slices.ContainsFunc(post, func(m model.Message) bool {
			return strings.Contains(strings.ToLower(m.Text+" "+b.Channels[m.Key.ChatID].Title), query)
		}) {
			matches = append(matches, post...)
		}
		i = end
	}
	b.Messages = matches
	return b, err
}

func (s *Store) NewsInterests(ctx context.Context) (model.NewsInterests, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return model.NewsInterests{Categories: []model.NewsInterest{
		{ID: 13, Title: "Природа", Emoji: "🌿"}, {ID: 4, Title: "Технологии", Emoji: "💻"}, {ID: 8, Title: "Дизайн", Emoji: "🎨"},
		{ID: 15, Title: "Наука", Emoji: "🔭"}, {ID: 16, Title: "Путешествия", Emoji: "🌍"}, {ID: 17, Title: "Музыка", Emoji: "🎵"},
	}, Selected: slices.Clone(s.newsInterests)}, ctx.Err()
}

func (s *Store) SetNewsInterests(ctx context.Context, selected []int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	s.newsInterests = slices.Clone(selected)
	return nil
}
