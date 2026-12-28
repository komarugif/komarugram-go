// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"log"
	"reflect"
	"slices"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/historylog"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/security"
)

// While another client has the account, a store can follow it: it reads the
// cache that client writes, opened for reading alone, and reads again what is
// shown as it changes. It has no connection, so it is the store without one of
// every start, but for what comes. What it gives to a window is Follower,
// which has none of what changes the account.

const (
	// followEvery is how often a store that follows looks for changes: a look
	// is one read of SQLite's counter.
	followEvery = 150 * time.Millisecond
	// followRetry is how long it waits to open the cache again, which fails
	// while the other client commits.
	followRetry = 200 * time.Millisecond
	// followNotice is how long a message waits to be told of, for the other
	// client to have read it: the user may be looking at it there.
	followNotice = 3 * time.Second
	// followMedia is how often media the cache did not have are asked for
	// again, once it has changed.
	followMedia = 2 * time.Second
	// keptAtKey is when the dialogs were kept last, for a follower to know
	// without reading them.
	keptAtKey = "kept-at"
)

// following is what a store that follows knows of the cache.
type following struct {
	version, keptAt, row int64
	// again is set when a history was busy as it was to be read again.
	again bool
	// media is when media not kept yet were offered to be asked for again,
	// and changed is set once the cache has changed since.
	media   time.Time
	changed bool
	notices []followedMessage
}

// followedMessage is a message that came, to be told of at due.
type followedMessage struct {
	message model.Message
	due     time.Time
}

// Follow shows the account from the cache at path, which another client
// writes, until ctx ends. Following tells once there is something to show.
func (s *Store) Follow(ctx context.Context, account, path string, p *security.Manager) {
	defer s.follows.Store(false)
	for {
		err := s.configureCache(ctx, account, func() (*historycache.Cache, error) {
			return historycache.OpenReadOnly(path, s.history.mediaDir, account, p)
		})
		if err == nil {
			break
		}
		historylog.Printf("follow account %s: %v", account, err)
		s.cacheFaults.tell("follow the account", err)
		if !sleep(ctx, followRetry) {
			return
		}
	}
	cache := s.Cache()
	var f following
	f.version, _ = cache.Version(ctx)
	_, _ = cache.Get(ctx, keptAtKey, &f.keptAt)
	f.row, _ = cache.LastRow(ctx)
	s.follows.Store(true)
	s.changed()
	for sleep(ctx, followEvery) {
		now := time.Now()
		s.tellFollowed(&f, now)
		if f.changed && now.Sub(f.media) >= followMedia {
			f.changed, f.media = false, now
			s.followedMedia.Add(1)
			s.changed()
		}
		version, err := cache.Version(ctx)
		if err != nil || version == f.version && !f.again {
			continue
		}
		if err := s.followChanges(ctx, cache, &f); err != nil {
			// Busy: it is read at the next look.
			historylog.Printf("follow account %s: %v", account, err)
			continue
		}
		f.version = version
		f.changed = true
		s.changed()
	}
}

// Following reports whether the store shows what another client keeps.
func (s *Store) Following() bool { return s.follows.Load() }

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// followChanges reads again what the other client has changed.
func (s *Store) followChanges(ctx context.Context, cache *historycache.Cache, f *following) error {
	// Before the dialogs, whose newest messages tell which of these are new.
	if err := s.followMessages(ctx, cache, f); err != nil {
		return err
	}
	var keptAt int64
	if _, err := cache.Get(ctx, keptAtKey, &keptAt); err != nil {
		return err
	}
	if keptAt != f.keptAt || keptAt == 0 {
		if err := s.followDialogs(ctx, cache); err != nil {
			return err
		}
		f.keptAt = keptAt
	}
	return s.followHistories(ctx, cache, f)
}

// followMessages notes the messages that came, to be told of.
func (s *Store) followMessages(ctx context.Context, cache *historycache.Cache, f *following) error {
	for {
		msgs, last, err := cache.KeptSince(ctx, f.row, 500)
		if err != nil {
			return err
		}
		if last == f.row {
			return nil
		}
		f.row = last
		c := s.history
		c.mu.Lock()
		for _, m := range msgs {
			// The others are of a page of an older history.
			if int(m.Key.MessageID) > c.top[m.Key.ChatID] && !m.Outgoing && time.Since(m.Date) < noticeAge {
				f.notices = append(f.notices, followedMessage{m, time.Now().Add(followNotice)})
			}
		}
		c.mu.Unlock()
	}
}

// tellFollowed tells of the messages whose time has come, unless they were
// read meanwhile.
func (s *Store) tellFollowed(f *following, now time.Time) {
	due := 0
	for due < len(f.notices) && !now.Before(f.notices[due].due) {
		due++
	}
	if due == 0 {
		return
	}
	chats := s.FolderDialogs()
	for _, n := range f.notices[:due] {
		i := slices.IndexFunc(chats, func(c model.Chat) bool { return c.ID == n.message.Key.ChatID })
		if i >= 0 && chats[i].ReadInbox < n.message.Key.MessageID {
			s.notice(n.message, chats[i], nil)
		}
	}
	f.notices = slices.Clone(f.notices[due:])
}

// followDialogs reads the dialogs, the peers and the folders again.
func (s *Store) followDialogs(ctx context.Context, cache *historycache.Cache) error {
	chats, err := cachedDialogs(ctx, cache)
	if err != nil {
		return err
	}
	peers, _, err := keptPeers(ctx, cache)
	if err != nil {
		return err
	}
	var (
		top        map[int64]int
		localInbox map[int64]inboxFlags
		entries    map[int64]keptEntry
	)
	for key, value := range map[string]any{"tops": &top, localInboxKey: &localInbox, "dialog-entries": &entries} {
		if _, err := cache.Get(ctx, key, value); err != nil {
			return err
		}
	}
	filterSelf, filters, err := cachedDialogFilters(ctx, cache)
	if err != nil {
		return err
	}
	c := s.history
	c.mu.Lock()
	c.peers, c.names = peers, nil
	if c.top = top; c.top == nil {
		c.top = map[int64]int{}
	}
	for _, p := range c.pinned {
		p.loaded = false
	}
	c.mu.Unlock()
	s.mu.Lock()
	s.localInbox = localInboxOf(localInbox)
	s.chats, s.entries = chats, readEntries(entries)
	if filterSelf != 0 {
		s.filterSelf, s.filters = filterSelf, filters
		s.folders = folderList(filterSelf, filters.Filters, s.entries)
	}
	s.mu.Unlock()
	return nil
}

func localInboxOf(flags map[int64]inboxFlags) localInbox { return localInbox{flags: flags} }

// followHistories reads the histories on screen again where they are, and
// drops the others, to be read when they are opened again.
func (s *Store) followHistories(ctx context.Context, cache *historycache.Cache, f *following) error {
	c := s.history
	c.mu.Lock()
	var shown []int64
	for id := range c.histories {
		if c.watch.shown(id) {
			shown = append(shown, id)
			continue
		}
		c.epochs[id]++
		delete(c.histories, id)
		delete(c.unrevealed, id)
	}
	c.mu.Unlock()
	f.again = false
	for _, id := range shown {
		busy, err := s.followHistory(ctx, cache, id)
		if err != nil {
			return err
		}
		f.again = f.again || busy
	}
	return nil
}

// followHistory reads the history of chat again as far as it is loaded, and
// what came after it when it is at its end. It is busy while a page loads.
func (s *Store) followHistory(ctx context.Context, cache *historycache.Cache, chat int64) (busy bool, err error) {
	c := s.history
	c.mu.Lock()
	h := c.histories[chat]
	if h == nil || c.closing {
		c.mu.Unlock()
		return false, nil
	}
	if h.LoadingOlder || h.LoadingNewer {
		c.mu.Unlock()
		return true, nil
	}
	epoch, top := c.epochs[chat], c.top[chat]
	low, high, atEnd := 0, 0, !h.HasNewer
	view, viewed := c.views[chat]
	wantsEnd := atEnd || viewed && view.AtEnd
	if n := len(h.Messages); n > 0 {
		low, high = int(h.Messages[0].Key.MessageID), int(h.Messages[n-1].Key.MessageID)
	}
	c.mu.Unlock()

	span, spanned, _, err := cache.SpanOf(ctx, chat, 0)
	if err != nil {
		return false, err
	}
	if high == 0 || wantsEnd && spanned && span.Low > high {
		// Nothing was shown, or what came last is not joined to it: the
		// other client did not read what is between. The end is shown.
		if last, err := cache.Around(ctx, chat, 0, 1); err != nil || len(last) == 0 {
			return false, err
		}
		s.reveal(chat, 0, true)
		return false, nil
	}
	msgs, err := cache.Between(ctx, chat, low, high)
	if err != nil {
		return false, err
	}
	for more := atEnd; more; {
		page, err := cache.Page(ctx, chat, high, 1, followPage)
		if err != nil {
			return false, err
		}
		if more = len(page) == followPage; len(page) > 0 {
			msgs, high = append(msgs, page...), int(page[len(page)-1].Key.MessageID)
		}
	}
	for i, m := range msgs {
		msgs[i] = s.applyLocalEmoji(ctx, m)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if h = c.histories[chat]; h == nil || c.epochs[chat] != epoch {
		return false, nil
	}
	if h.LoadingOlder || h.LoadingNewer {
		return true, nil
	}
	if atEnd && high > top {
		c.top[chat] = high
	}
	if !reflect.DeepEqual(h.Messages, msgs) {
		h.Messages = msgs
		h.Revision++
		if atEnd {
			c.trimWindow(chat, h, 1)
		}
	}
	h.HasNewer = !atEnd
	return false, nil
}

// followPage is how many messages that came are read at once.
const followPage = 100

// KeepOften has what updates change kept within a second rather than every
// keepEvery, while another client follows this one.
func (s *Store) KeepOften(on bool) {
	every := time.Duration(0)
	if on {
		every = time.Second
	}
	if s.history.later.every.Swap(int64(every)) == int64(every) || !on {
		return
	}
	// What waited to be kept is wanted now.
	go func() {
		defer crash.Recover("keep the dialogs", nil)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := ifRoom(s.persistDialogs(ctx)); err != nil {
			log.Printf("tgstore: keep the dialogs for a follower: %v", err)
		}
	}()
}
