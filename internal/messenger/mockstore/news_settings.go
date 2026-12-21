// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"komarugram/internal/messenger/model"
)

// The demo's feed settings live in memory, as Telegram would keep them:
// the tab, the Added feed's sources and the channels hidden from For You.

// demoHiddenChannels are the channels the demo starts with hidden: enough
// of them for the list's search to show.
func demoHiddenChannels() []model.Chat {
	titles := []string{"Крипто-сигналы", "Мемы дня", "Гороскоп на завтра", "Розыгрыши призов", "Скидки и купоны", "Новости шоубизнеса", "Цитаты великих", "Ставки на спорт"}
	out := make([]model.Chat, 0, len(titles))
	for i, title := range titles {
		out = append(out, model.Chat{ID: int64(910001 + i), Kind: model.KindChannel, Title: title, Members: 1200 * (i + 3)})
	}
	return out
}

func (s *Store) hiddenLocked() []model.Chat {
	if !s.newsHiddenSet {
		s.newsHiddenSet = true
		s.newsHidden = demoHiddenChannels()
	}
	return s.newsHidden
}

func (s *Store) NewsSettings() (model.NewsSettings, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings := s.newsSettings
	settings.Folders = slices.Clone(settings.Folders)
	settings.DoNotTranslate = slices.Clone(settings.DoNotTranslate)
	return settings, true
}

func (s *Store) LoadNewsSettings(ctx context.Context) (model.NewsSettings, error) {
	settings, _ := s.NewsSettings()
	return settings, ctx.Err()
}

func (s *Store) SetNewsTab(tab model.NewsTab) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newsSettings.OpenAdded = tab == model.NewsAdded
}

func (s *Store) SetNewsSources(ctx context.Context, excludeArchive bool, folders []int64) (model.NewsSettings, error) {
	if err := ctx.Err(); err != nil {
		return model.NewsSettings{}, err
	}
	s.mu.Lock()
	s.newsSettings.ExcludeArchive = excludeArchive
	s.newsSettings.Folders = slices.Clone(folders)
	s.mu.Unlock()
	settings, _ := s.NewsSettings()
	return settings, nil
}

// SetNewsTranslation keeps For You's translation, as Telegram would.
func (s *Store) SetNewsTranslation(ctx context.Context, to string, skip []string) (model.NewsSettings, error) {
	if err := ctx.Err(); err != nil {
		return model.NewsSettings{}, err
	}
	s.mu.Lock()
	s.newsSettings.TranslateTo = to
	s.newsSettings.DoNotTranslate = slices.Clone(skip)
	s.mu.Unlock()
	settings, _ := s.NewsSettings()
	return settings, nil
}

func (s *Store) HiddenNewsChannels(ctx context.Context, query, offset string, limit int) (model.NewsHiddenChannels, error) {
	if err := ctx.Err(); err != nil {
		return model.NewsHiddenChannels{}, err
	}
	s.mu.Lock()
	hidden := slices.Clone(s.hiddenLocked())
	s.mu.Unlock()
	out := model.NewsHiddenChannels{Count: len(hidden)}
	query = strings.ToLower(strings.TrimSpace(query))
	var matched []model.Chat
	for _, c := range hidden {
		if query == "" || strings.Contains(strings.ToLower(c.Title), query) {
			matched = append(matched, c)
		}
	}
	start, _ := strconv.Atoi(offset)
	start = min(max(start, 0), len(matched))
	if limit <= 0 {
		limit = 50
	}
	end := min(start+limit, len(matched))
	out.Channels = matched[start:end]
	if end < len(matched) {
		out.Next = strconv.Itoa(end)
	}
	return out, nil
}

func (s *Store) SetNewsChannelHidden(ctx context.Context, channel int64, hidden bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.hiddenLocked()
	i := slices.IndexFunc(list, func(c model.Chat) bool { return c.ID == channel })
	switch {
	case hidden && i < 0:
		c := model.Chat{ID: channel, Kind: model.KindChannel}
		for _, chat := range s.chats {
			if chat.ID == channel {
				c = chat
			}
		}
		s.newsHidden = append([]model.Chat{c}, list...)
	case !hidden && i >= 0:
		s.newsHidden = slices.Delete(list, i, i+1)
	}
	return nil
}

// newsChannelHidden says whether For You leaves the channel out.
func (s *Store) newsChannelHidden(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.hiddenLocked(), func(c model.Chat) bool { return c.ID == id })
}
