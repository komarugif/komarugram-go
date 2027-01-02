// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

// A zero topic covers the whole peer. Unlike a local clear, a server
// deletion is authoritative even for later searches and live edits.
type deletionScope struct {
	chat  int64
	topic int
}

// The caller holds c.mu. Local rows have their own id space.
func (c *conversation) deletedByRange(m model.Message) bool {
	id, chat := int(m.Key.MessageID), m.Key.ChatID
	return len(c.deletedThrough) != 0 && id > 0 && (id <= c.deletedThrough[deletionScope{chat, 0}] ||
		id <= c.deletedThrough[deletionScope{chat, m.TopicID()}])
}

// deleteUpTo covers only the messages actually present. MaxID can be
// close to MaxInt32 even when the cache has only a handful of messages.
func (s *Store) deleteUpTo(ctx context.Context, chat int64, topic, limit int) error {
	if chat == 0 || limit <= 0 || topic < 0 {
		return nil
	}
	c := s.history
	scope := deletionScope{chat, topic}
	// Wait for any page already being saved. From now on convertMessages
	// will suppress even a late answer containing previously unseen ids.
	c.apply.Lock()
	c.mu.Lock()
	if c.deletedThrough == nil {
		c.deletedThrough = make(map[deletionScope]int)
	}
	c.deletedThrough[scope] = max(limit, c.deletedThrough[scope])
	cache := c.cache
	c.mu.Unlock()
	c.apply.Unlock()

	matches := func(m model.Message) bool {
		id := int(m.Key.MessageID)
		return m.Key.ChatID == chat && id > 0 && id <= limit && (topic == 0 || topic == m.TopicID())
	}
	// Use the same retention policy as updateDeleteMessages. Work in
	// batches so an archive's entire history never has to fit in memory.
	const batch = 256
	for low := 1; cache != nil && low <= limit; {
		page, err := cache.Range(ctx, chat, low, limit, batch)
		if err != nil {
			return err
		}
		var ids []int
		for _, m := range page {
			if matches(m) && !m.Deleted {
				ids = append(ids, int(m.Key.MessageID))
			}
		}
		if len(ids) != 0 {
			_, err = cache.MarkDeleted(ctx, chat, ids, s.isBotChat)
			if err != nil {
				return err
			}
		}
		if len(page) < batch {
			break
		}
		last := int(page[len(page)-1].Key.MessageID)
		if last >= limit || last < low {
			break
		}
		low = last + 1
	}

	// Threads, pins, lookups and previews need not be in the history
	// cache. Only these visible ids need individual in-memory tombstones.
	var ids []int
	c.mu.Lock()
	for _, id := range append(c.threadsOf(chat), chat) {
		if h := c.histories[id]; h != nil {
			for _, m := range h.Messages {
				if matches(m) && !m.Deleted {
					ids = append(ids, int(m.Key.MessageID))
				}
			}
		}
	}
	for key, l := range c.lookups {
		if key.ChatID == chat && key.MessageID > 0 && int(key.MessageID) <= limit &&
			(topic == 0 || matches(l.msg)) && !l.msg.Deleted {
			ids = append(ids, int(key.MessageID))
		}
	}
	if topic == 0 {
		if top := c.top[chat]; top > 0 && top <= limit {
			ids = append(ids, top)
		}
	}
	for of, pins := range c.pinned {
		if scope := c.pinsOf(of); scope.chat != chat || scope.top != topic {
			continue
		}
		for _, id := range pins.IDs {
			if id > 0 && int(id) <= limit {
				ids = append(ids, int(id))
			}
		}
	}
	f := c.forums[chat]
	if f != nil {
		for i := range f.topics {
			t := &f.topics[i]
			if (topic == 0 || topic == t.ID) && t.top > 0 && t.top <= limit {
				ids = append(ids, t.top)
				t.top, t.Last = 0, model.Preview{}
				t.Unread, t.Mentions, t.Reactions = 0, 0, 0
			}
		}
	}
	c.mu.Unlock()
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) != 0 {
		tops, err := s.deleteFromUpdate(ctx, chat, ids)
		if err != nil {
			return err
		}
		s.applyPinned(ctx, chat, ids, false)
		s.marksGone(chat, ids)
		if topic != 0 {
			s.replaceDeletedPreviews(ctx, tops)
		}
	}
	if topic == 0 {
		s.clearDialogThrough(chat, limit, false)
	}
	if f != nil {
		s.readTopics(chat, false)
	}
	return nil
}
