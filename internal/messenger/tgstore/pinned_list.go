// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"slices"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// The pinned messages of a chat, or of a topic, are shown as a history of
// their own, as Telegram Desktop's pinned section: a thread (threads.go) whose
// pages are found with the pinned filter (messages.search), and which follows
// what is pinned and unpinned.

var _ model.PinnedListSource = (*Store)(nil)

// pinListBase is below the ids of the other threads, which count down from
// threadBase; the lists' count down from here.
const pinListBase = threadBase - int64(1)<<40

// OpenPinnedList implements model.PinnedListSource.
func (s *Store) OpenPinnedList(chat int64, at model.MessageID) int64 {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	scope := c.pinsOf(chat)
	if scope.of == 0 || c.closing {
		return 0
	}
	if c.threads == nil {
		c.threads, c.threadIDs = map[int64]*thread{}, map[model.MessageKey]int64{}
	}
	if c.pinLists == nil {
		c.pinLists = map[int64]int64{}
	}
	id := c.pinLists[scope.of]
	if id == 0 {
		id = pinListBase - int64(len(c.pinLists))
		c.pinLists[scope.of] = id
		c.threads[id] = &thread{group: scope.chat, top: scope.top, pins: scope.of}
	}
	if at != 0 {
		c.views[id] = model.Viewport{AccountID: c.account, ChatID: id, AnchorMessageID: at, UpdatedAt: time.Now()}
	} else {
		delete(c.views, id)
	}
	fresh := &model.History{LoadingOlder: true, HasOlder: true}
	if h := c.histories[id]; h != nil {
		if h.LoadingOlder || h.LoadingNewer {
			return id
		}
		fresh.Revision = h.Revision + 1
	}
	c.histories[id] = fresh
	c.wg.Go(func() {
		defer crash.Recover("list of pinned messages", func(p *crash.Panic) { s.threadFailed(id, p) })
		ctx, cancel := context.WithTimeout(c.ctx, time.Minute)
		defer cancel()
		var err error
		if at != 0 {
			err = s.threadAround(ctx, id, at)
		} else {
			err = s.threadPage(ctx, id, 0)
		}
		if errors.Is(err, errNotConnected) && s.pinListOffline(ctx, id) {
			return
		}
		if err != nil {
			s.threadFailed(id, err)
		}
	})
	return id
}

// pinListOffline fills a list with what the cache has of the pinned messages
// known, and reports whether it has any.
func (s *Store) pinListOffline(ctx context.Context, id int64) bool {
	c := s.history
	c.mu.Lock()
	t := c.threads[id]
	var ids []model.MessageID
	if p := c.pinned[t.pins]; p != nil {
		ids = slices.Clone(p.IDs)
	}
	c.mu.Unlock()
	var found []model.Message
	for _, pin := range ids {
		if m, err := s.findMessage(ctx, t.group, pin); err == nil && !m.Deleted {
			found = append(found, m)
		}
	}
	if len(found) == 0 {
		return false
	}
	c.mu.Lock()
	if h := c.histories[id]; h != nil {
		h.Messages = found
		h.HasOlder, h.HasNewer, h.LoadingOlder, h.LoadingNewer, h.Err = false, false, false, false, nil
		h.ThreadRoot, h.Offline = model.MessageID(t.top), true
		h.Count, h.Counted = len(ids), true
		h.Revision++
	}
	c.mu.Unlock()
	s.changed()
	return true
}

// pinListsOf are the lists of the pinned messages in chat: of all, and of its
// topics. The caller holds c.mu.
func (c *conversation) pinListsOf(chat int64) []int64 {
	var out []int64
	for _, id := range c.pinLists {
		if c.histories[id] != nil && c.threads[id].group == chat {
			out = append(out, id)
		}
	}
	return out
}

// stillPinned leaves out of a page of a list what was unpinned since it was
// asked for.
func (s *Store) stillPinned(id int64, page []model.Message) []model.Message {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.threads[id]
	if t == nil || t.pins == 0 {
		return page
	}
	p := c.pinned[t.pins]
	if p == nil || !p.loaded {
		return page
	}
	return slices.DeleteFunc(page, func(m model.Message) bool { return p.lacks(m.Key.MessageID) })
}

// lacks reports that a message is not pinned, as far as is known: of the
// pinned ones the latest are.
func (p *pinned) lacks(id model.MessageID) bool {
	if len(p.IDs) >= pinnedLimit && id < p.IDs[0] {
		return false
	}
	_, found := slices.BinarySearch(p.IDs, id)
	return !found
}

// matchPinList takes out of a list what is no longer among ids, the pinned
// messages just loaded, and returns those of them it lacks. The caller holds
// c.mu.
func (c *conversation) matchPinList(id int64, ids []model.MessageID) (missing []model.MessageID) {
	h := c.histories[id]
	if h == nil {
		return nil
	}
	now := &pinned{IDs: ids}
	var gone []model.MessageID
	has := map[model.MessageID]bool{}
	for _, m := range h.Messages {
		has[m.Key.MessageID] = true
		if now.lacks(m.Key.MessageID) {
			gone = append(gone, m.Key.MessageID)
		}
	}
	c.dropFromPinList(id, gone)
	for _, pin := range ids {
		if !has[pin] && !outsidePage(h, pin) {
			missing = append(missing, pin)
		}
	}
	return missing
}

// dropFromPinList takes messages unpinned out of a list. The caller holds
// c.mu.
func (c *conversation) dropFromPinList(id int64, ids []model.MessageID) {
	h := c.histories[id]
	if h == nil || len(ids) == 0 {
		return
	}
	left := slices.DeleteFunc(slices.Clone(h.Messages), func(m model.Message) bool { return slices.Contains(ids, m.Key.MessageID) })
	n := len(h.Messages) - len(left)
	if n == 0 {
		return
	}
	h.Messages = left
	h.Count = max(h.Count-n, 0)
	h.Revision++
}

// addToPinList puts messages pinned in a list, those the store does not have
// once they are found.
func (s *Store) addToPinList(id int64, ids []model.MessageID) {
	c := s.history
	c.mu.Lock()
	t := c.threads[id]
	if t == nil || c.histories[id] == nil || len(ids) == 0 {
		c.mu.Unlock()
		return
	}
	var unknown []model.MessageID
	for _, pin := range ids {
		if m, ok := c.messageKnown(model.MessageKey{AccountID: c.account, ChatID: t.group, MessageID: pin}); ok {
			c.putInPinList(id, m)
		} else {
			unknown = append(unknown, pin)
		}
	}
	if len(unknown) > 0 && !c.closing {
		c.wg.Go(func() {
			defer crash.Recover("message pinned", nil)
			ctx, cancel := context.WithTimeout(c.ctx, time.Minute)
			defer cancel()
			for _, pin := range unknown {
				m, err := s.findMessage(ctx, t.group, pin)
				if err != nil {
					continue
				}
				c.mu.Lock()
				c.putInPinList(id, m)
				c.mu.Unlock()
				s.changed()
			}
		})
	}
	c.mu.Unlock()
}

// putInPinList puts a message pinned in its place in a list, where what is
// loaded of it has that place. The caller holds c.mu.
func (c *conversation) putInPinList(id int64, m model.Message) {
	t, h := c.threads[id], c.histories[id]
	if h == nil || m.Deleted || t.top != 0 && m.TopicID() != t.top {
		return
	}
	pin := m.Key.MessageID
	if p := c.pinned[t.pins]; p != nil && p.loaded && p.lacks(pin) {
		// Unpinned meanwhile.
		return
	}
	if slices.ContainsFunc(h.Messages, func(have model.Message) bool { return have.Key == m.Key }) {
		return
	}
	if h.Counted {
		h.Count++
	}
	if !outsidePage(h, pin) {
		h.Messages = dedupe(append(slices.Clone(h.Messages), m))
	}
	h.Revision++
}

// outsidePage reports whether a message belongs to what is not loaded of h.
func outsidePage(h *model.History, id model.MessageID) bool {
	if len(h.Messages) == 0 {
		return h.HasOlder || h.HasNewer
	}
	return h.HasOlder && id < h.Messages[0].Key.MessageID || h.HasNewer && id > h.Messages[len(h.Messages)-1].Key.MessageID
}
