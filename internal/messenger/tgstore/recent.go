// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// recentKey is where the search history is kept in the account's cache,
// which is encrypted with it.
const recentKey = "recent_chats"

// recentChats is the search history.
type recentChats struct {
	mu   sync.Mutex
	list []model.Chat
	// saving lets one save through at a time; each writes the list as it
	// is then, so the last one written is the last change.
	saving sync.Mutex
}

// RecentChats preserves search order and falls back to the stored row for
// peers that are no longer known to the account.
func (s *Store) RecentChats() []model.Chat {
	s.recent.mu.Lock()
	out := append([]model.Chat(nil), s.recent.list...)
	s.recent.mu.Unlock()
	if len(out) == 0 {
		return out
	}
	byID := make(map[int64]int, len(out))
	for i, c := range out {
		byID[c.ID] = i
	}
	s.mu.Lock()
	dialogs := s.localInbox.dialogs(s.chats)
	s.mu.Unlock()
	for _, d := range dialogs {
		if i, ok := byID[d.ID]; ok {
			c := &out[i]
			c.Title, c.Kind, c.Badges, c.Muted = d.Title, d.Kind, d.Badges, d.Muted
			c.Forum, c.DirectMessages = d.Forum, d.DirectMessages
			if d.Members > 0 {
				c.Members = d.Members
			}
		}
	}
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	for i, c := range out {
		out[i] = s.history.peers[c.ID].withMetadata(c)
	}
	return out
}

// PeerBadges implements model.PeerBadgesSource.
func (s *Store) PeerBadges(id int64) (model.Badges, bool) {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	p, ok := s.history.peers[id]
	if !ok || !p.Metadata.Known || p.Rights.Self {
		return model.Badges{}, false
	}
	return p.Metadata.Badges, true
}

// BumpRecentChat implements model.RecentChats.
func (s *Store) BumpRecentChat(c model.Chat) {
	s.changeRecent(func(list []model.Chat) []model.Chat { return model.BumpChat(list, c, model.RecentChatsLimit) })
}

// RemoveRecentChat implements model.RecentChats.
func (s *Store) RemoveRecentChat(id int64) {
	s.changeRecent(func(list []model.Chat) []model.Chat {
		out := list[:0:0]
		for _, c := range list {
			if c.ID != id {
				out = append(out, c)
			}
		}
		return out
	})
}

// ClearRecentChats implements model.RecentChats.
func (s *Store) ClearRecentChats() {
	s.changeRecent(func([]model.Chat) []model.Chat { return nil })
}

// changeRecent changes the history and saves it, off the frame.
func (s *Store) changeRecent(change func([]model.Chat) []model.Chat) {
	s.recent.mu.Lock()
	s.recent.list = change(s.recent.list)
	s.recent.mu.Unlock()
	s.changed()
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	cache := c.cache
	if c.closing || cache == nil {
		return
	}
	c.wg.Go(func() {
		defer crash.Recover("search history", nil)
		s.recent.saving.Lock()
		defer s.recent.saving.Unlock()
		s.recent.mu.Lock()
		list := append([]model.Chat(nil), s.recent.list...)
		s.recent.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = cache.Put(ctx, recentKey, list)
	})
}
