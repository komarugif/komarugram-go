// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func (s *Store) NewsAvailable() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	switch s.newsAccess {
	case "enabled":
		return true
	case "", "premium":
		return s.me.Premium
	default:
		return false
	}
}

// News keeps the recommendation order returned by Telegram. A page may
// contain unrelated channels, so it cannot establish a history span.
func (s *Store) News(ctx context.Context, tab model.NewsTab, offset model.NewsPosition) (model.NewsBatch, error) {
	return s.news(ctx, tab, offset, "")
}

func (s *Store) SearchNews(ctx context.Context, query string) (model.NewsBatch, error) {
	return s.news(ctx, model.NewsForYou, model.NewsPosition{}, query)
}

func (s *Store) news(ctx context.Context, tab model.NewsTab, offset model.NewsPosition, query string) (model.NewsBatch, error) {
	var batch model.NewsBatch
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return batch, err
	}
	defer done()
	c := s.history
	c.mu.Lock()
	start, cache := c.generation, c.cache
	c.mu.Unlock()
	var raw []tg.MessageClass
	var peers *list
	const limit = 30
	if tab == model.NewsAdded {
		req := &tg.FeedGetFeedRequest{Limit: limit}
		if offset.ID != 0 {
			req.SetOffsetPosition(tg.FeedPosition{Date: offset.Date, Peer: chatPeer(offset.ChatID), ID: int(offset.ID)})
		}
		response, err := api.FeedGetFeed(ctx, req)
		if err != nil {
			return batch, err
		}
		page, ok := response.(*tg.FeedFeedMessages)
		if !ok {
			return batch, nil
		}
		raw = page.Messages
		peers = s.peerList(page.Users, page.Chats)
		for _, message := range raw {
			if m, ok := message.(*tg.Message); ok {
				pos := model.NewsPosition{Date: m.Date, ChatID: peerID(m.PeerID), ID: model.MessageID(m.ID)}
				if olderNewsPosition(pos, batch.Next) {
					batch.Next = pos
				}
			}
		}
		if pos, ok := page.GetMinPosition(); ok {
			minimum := model.NewsPosition{Date: pos.Date, ChatID: peerID(pos.Peer), ID: model.MessageID(pos.ID)}
			if olderNewsPosition(minimum, batch.Next) {
				batch.Next = minimum
			}
		}
		batch.More = len(raw) > 0 && olderNewsPosition(batch.Next, offset)
	} else {
		req := &tg.FeedGetForYouRequest{Limit: limit}
		if query != "" {
			req.SetQuery(query)
		}
		page, err := api.FeedGetForYou(ctx, req)
		if err != nil {
			return batch, err
		}
		peers = s.peerList(page.Users, page.Chats)
		for _, item := range page.Items {
			switch item := item.(type) {
			case *tg.FeedItemMessage:
				raw = append(raw, item.Message)
			case *tg.FeedItemMessageGroup:
				raw = append(raw, item.Messages...)
			}
		}
		batch.More = query == "" && len(raw) > 0
	}
	c.apply.Lock()
	batch.Messages, err = s.convert(ctx, raw, false, start)
	// The outbox resolves detached posts through the same lookup keys as
	// search results. Recording them here preserves album captions and media
	// in a pending forward without marking any channel history as loaded.
	if err == nil && cache != nil {
		for _, m := range batch.Messages {
			if err = cache.Put(ctx, fmt.Sprintf("lookup/%d/%d", m.Key.ChatID, m.Key.MessageID), m); err != nil {
				break
			}
		}
	}
	c.apply.Unlock()
	if err != nil {
		return model.NewsBatch{}, err
	}
	batch.Channels = make(map[int64]model.Chat)
	for _, m := range batch.Messages {
		id := m.Key.ChatID
		if _, ok := batch.Channels[id]; !ok {
			batch.Channels[id] = s.chatFor(id, peers)
		}
	}
	return batch, nil
}

// Telegram orders channel posts by date, bare channel ID and message ID.
// chatPeer encodes larger channel IDs as smaller signed chat IDs.
func olderNewsPosition(p, current model.NewsPosition) bool {
	if p.ID <= 0 || p.Date <= 0 || p.ChatID == 0 {
		return false
	}
	if current.ID == 0 || p.Date != current.Date {
		return current.ID == 0 || p.Date < current.Date
	}
	if p.ChatID != current.ChatID {
		return p.ChatID > current.ChatID
	}
	return p.ID < current.ID
}

func (s *Store) NewsInterests(ctx context.Context) (model.NewsInterests, error) {
	var interests model.NewsInterests
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return interests, err
	}
	defer done()
	result, err := api.FeedGetInterestCategories(ctx, 0)
	if err != nil {
		return interests, err
	}
	list, ok := result.(*tg.FeedInterestCategories)
	if !ok {
		return interests, errors.New("missing news interest categories")
	}
	interests.Selected = list.Selected
	for _, c := range list.Categories {
		interests.Categories = append(interests.Categories, model.NewsInterest{ID: c.ID, Title: c.Title, Emoji: c.Emoji, EmojiDocumentID: c.EmojiDocumentID})
	}
	return interests, nil
}

func (s *Store) SetNewsInterests(ctx context.Context, selected []int) error {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return err
	}
	defer done()
	ok, err := api.FeedSetInterestCategories(ctx, selected)
	if err == nil && !ok {
		return errors.New("Telegram declined the news interests")
	}
	return err
}

func (s *Store) ToggleNewsReaction(ctx context.Context, m model.Message, r model.Reaction) ([]model.Reaction, error) {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	s.reactions.toggling.Lock()
	defer s.reactions.toggling.Unlock()
	c := s.history
	c.mu.Lock()
	peer, ok := c.peers[m.Key.ChatID]
	c.mu.Unlock()
	if !ok {
		return nil, errors.New("missing news channel")
	}
	next := model.ToggleReaction(m.Reactions, r, s.reactionLimit())
	if err := s.sendReaction(ctx, api, peer, int(m.Key.MessageID), model.ChosenReactions(next)); err != nil {
		return nil, err
	}
	s.readOnInteract(m.Key.ChatID)
	return next, nil
}
