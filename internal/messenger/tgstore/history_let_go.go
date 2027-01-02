// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"slices"

	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/historylog"
	"komarugram/internal/messenger/model"
)

// keptMessages is how many messages the loaded histories of the chats not on
// screen may have together, the last left first: going back to those shows
// them at once, and asks Telegram for nothing. The others are read from the
// cache again, as after a start. All kept, each chat opened since the start
// held up to historyWindow messages for as long as the client ran.
const keptMessages = 5 * historyWindow

// noteShown notes that chat is on screen now, and lets go of the histories
// of the chats left long ago. The caller holds c.mu.
func (c *conversation) noteShown(chat int64) {
	c.recent = append(slices.DeleteFunc(c.recent, func(id int64) bool { return id == chat }), chat)
	c.letGoHistories(keptMessages)
}

// letGoHistories drops the loaded histories of the chats shown before, but
// for those on screen and the last of the others, as many as have keep
// messages. A thread's stays: it is in memory alone. So does one that a page
// is on its way to, or that has messages the cache does not: they go once
// another chat is shown. The caller holds c.mu.
func (c *conversation) letGoHistories(keep int) {
	for i := len(c.recent) - 1; i >= 0; i-- {
		chat := c.recent[i]
		if c.watch.shown(chat) || isThread(chat) {
			continue
		}
		h := c.histories[chat]
		if h == nil {
			c.recent = slices.Delete(c.recent, i, i+1)
			continue
		}
		keep -= len(h.Messages)
		if keep >= 0 {
			continue
		}
		if _, revealing := c.unrevealed[chat]; revealing || h.LoadingOlder || h.LoadingNewer || slices.ContainsFunc(h.Messages, model.Message.Local) {
			continue
		}
		historylog.Printf("let go chat=%d, left long ago; %s", chat, historyState(h))
		c.epochs[chat]++
		delete(c.histories, chat)
		c.recent = slices.Delete(c.recent, i, i+1)
	}
}

// ReleaseHistories implements model.HistoryReleaser.
func (s *Store) ReleaseHistories() {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	c.letGoHistories(0)
}

// KeepLayouts implements model.LayoutKeeper.
func (s *Store) KeepLayouts(plain bool) (changed, ok bool) {
	c := s.history
	c.mu.Lock()
	cache, closing := c.cache, c.closing
	c.mu.Unlock()
	if cache == nil || closing {
		return false, false
	}
	changed, err := cache.KeepLayouts(c.ctx, plain)
	if errors.Is(err, historycache.ErrBusy) {
		return false, false
	}
	if err != nil {
		// The rows are kept by their layout too: only the places chats
		// were left at stay of the other one.
		historylog.Printf("keep layouts, plain=%t: %v", plain, err)
		return false, true
	}
	if !changed {
		return false, true
	}
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return true, true
	}
	// The views on their way to the cache are of the layout before.
	for drained := false; !drained; {
		select {
		case <-c.saves:
		default:
			drained = true
		}
	}
	clear(c.views)
	for chat, h := range c.histories {
		// A thread's history, and one with messages the cache does not
		// have, are in memory alone: they open at their end as they are.
		if isThread(chat) || slices.ContainsFunc(h.Messages, model.Message.Local) {
			continue
		}
		c.epochs[chat]++
		delete(c.histories, chat)
	}
	clear(c.unrevealed)
	c.mu.Unlock()
	historylog.Printf("keep layouts: plain=%t, the histories open anew", plain)
	s.changed()
	return true, true
}
