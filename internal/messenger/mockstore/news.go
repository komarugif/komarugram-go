// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

func (s *Store) NewsAvailable() bool { return true }

// ReadNewsFeed keeps the demo's read frontier, as the real store's
// feed.readFeed would tell Telegram.
func (s *Store) ReadNewsFeed(pos model.NewsPosition) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pos.Newer(s.newsRead) {
		s.newsRead = pos
	}
}

// NewsUnread is the demo's Added posts past the read frontier, so the News
// entry carries a badge until they are scrolled by.
func (s *Store) NewsUnread() int {
	b, _ := s.News(context.Background(), model.NewsAdded, model.NewsPosition{})
	s.mu.Lock()
	read := s.newsRead
	s.mu.Unlock()
	unread := 0
	for _, m := range b.Messages {
		if (model.NewsPosition{Date: int(m.Date.Unix()), ChatID: m.Key.ChatID, ID: m.Key.MessageID}).Newer(read) {
			unread++
		}
	}
	return unread
}

// NewsTranslationAccess: the demo's account may all.
func (s *Store) NewsTranslationAccess() (posts, channels bool) { return true, true }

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
		// For You leaves the hidden channels out; Added, the archived ones
		// when its sources say so.
		if tab == model.NewsForYou && s.newsChannelHidden(id) {
			continue
		}
		if settings, _ := s.NewsSettings(); tab == model.NewsAdded && settings.ExcludeArchive && channels[i].Archived {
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
		if tab == model.NewsAdded && id == 8 {
			for _, kind := range []model.MessageKind{model.MessageSticker, model.MessageGIF} {
				i := slices.IndexFunc(h.Messages, func(m model.Message) bool {
					return m.Kind == kind && m.Post && !m.Deleted && (kind != model.MessageGIF || m.Media.MIMEType == "video/mp4")
				})
				if i >= 0 {
					out.Messages = append(out.Messages, h.Messages[i])
				}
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

func (s *Store) ToggleNewsReaction(ctx context.Context, m model.Message, r model.Reaction) ([]model.Reaction, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.ToggleReaction(m, r, func(error) {})
	return model.ToggleReaction(m.Reactions, r, 1), nil
}

// TranslateNewsPosts has no translator in the demo: it marks each text
// with the language asked, its formatting moved past the mark, so that
// the post shows that it changed.
func (s *Store) TranslateNewsPosts(ctx context.Context, posts []model.Message, to string) ([]model.TranslatedText, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]model.TranslatedText, len(posts))
	for i, m := range posts {
		if m.Text == "" {
			continue
		}
		mark := "[" + to + "] "
		entities := slices.Clone(m.Entities)
		for j := range entities {
			entities[j].Offset += len(mark)
		}
		out[i] = model.TranslatedText{Text: mark + m.Text, Entities: entities}
	}
	return out, nil
}

// RateNewsPost accepts the demo's ratings: Telegram would be told with
// feed.likePost or feed.dislikePost.
func (s *Store) RateNewsPost(ctx context.Context, m model.Message, interesting bool) error {
	return ctx.Err()
}

// HoldNewsDislike queues the demo's Not interested answers, as the real
// store does while the post's card can still undo it.
func (s *Store) HoldNewsDislike(m model.Message) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newsHeldNext++
	if s.newsHeld == nil {
		s.newsHeld = make(map[uint64]model.Message)
	}
	s.newsHeld[s.newsHeldNext] = m
	return s.newsHeldNext
}

// ReleaseNewsDislike tells the held answer: the post's channel is hidden
// from For You, as feed.setChannelHidden hides it.
func (s *Store) ReleaseNewsDislike(id uint64) {
	s.mu.Lock()
	m, ok := s.newsHeld[id]
	delete(s.newsHeld, id)
	s.mu.Unlock()
	if ok {
		_ = s.SetNewsChannelHidden(context.Background(), m.Key.ChatID, true)
	}
}

func (s *Store) DropNewsDislike(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.newsHeld, id)
}

// ReportNewsEvent takes the demo's feed events: Telegram would be told in
// batches by messages.reportFeedEvents.
func (s *Store) ReportNewsEvent(m model.Message, action, kind, surface string) {}

// The demo keeps no feed between runs, so its snapshots stay empty.
func (s *Store) NewsSnapshot(tab model.NewsTab) model.NewsSnapshot { return model.NewsSnapshot{} }

func (s *Store) SaveNewsSnapshot(tab model.NewsTab, snapshot model.NewsSnapshot) {}

// ForwardMessages copies the selected messages and their media into a demo chat.
func (s *Store) ForwardMessages(ctx context.Context, from int64, ids []model.MessageID, to int64) error {
	return s.ForwardMessagesWithOptions(ctx, from, ids, to, model.ForwardOptions{})
}

func (s *Store) ForwardMessagesWithOptions(ctx context.Context, from int64, ids []model.MessageID, to int64, options model.ForwardOptions) error {
	if err := options.Schedule.Validate(len(ids)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	from = s.realChat(from)
	s.History(from)
	s.History(to)
	if !options.Schedule.IsZero() {
		defer s.tellChanged()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var copies []model.Message
	target := s.histories[to]
	id := model.MessageID(1)
	if n := len(target.Messages); n > 0 {
		id = target.Messages[n-1].Key.MessageID + 1
	}
	groups := make(map[int64]int64)
	for _, wanted := range ids {
		messages := s.histories[from].Messages
		if from == DemoEphemeral && wanted < 0 {
			messages = s.privateRows
		}
		i := slices.IndexFunc(messages, func(m model.Message) bool { return m.Key.MessageID == wanted })
		if i < 0 {
			return errors.New("missing message")
		}
		m := messages[i]
		if m.NoForwards || m.Deleted || m.Ephemeral != nil && m.Ephemeral.Anchored {
			return errors.New("message cannot be forwarded")
		}
		copy := model.Message{Key: model.MessageKey{AccountID: m.Key.AccountID, ChatID: to, MessageID: id}, Date: time.Now(), Outgoing: true, SenderID: s.me.ID, ForwardFromID: from, ForwardPostID: wanted, ForwardDate: m.Date, Kind: m.Kind, Media: m.Media, MediaSpoiler: m.MediaSpoiler, Text: m.Text, Entities: m.Entities, ContentRevision: 1}
		if author, caption := options.Drops(wanted); author {
			copy.ForwardFromID, copy.ForwardPostID, copy.ForwardDate = 0, 0, time.Time{}
			if caption && m.Media != nil {
				copy.Text, copy.Entities = "", nil
			}
		}
		if m.GroupedID != 0 {
			if groups[m.GroupedID] == 0 {
				groups[m.GroupedID] = int64(id)
			}
			copy.GroupedID = groups[m.GroupedID]
		}
		copies = append(copies, copy)
		id++
	}
	if !options.Schedule.IsZero() {
		s.schedule(to, options.Schedule, copies)
		return nil
	}
	target.Messages = append(slices.Clone(target.Messages), copies...)
	target.Revision++
	s.histories[to] = target
	return nil
}
