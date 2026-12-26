// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
)

// journalQueue can be fed with any of the store locks held. Only its
// writer looks up peers, asks Telegram and enters the cache.
type journalQueue struct {
	adminChanges map[int64]uint64
	mu           sync.Mutex
	on           atomic.Bool
	days         int
	protect      bool
	pending      []model.JournalEvent
	missing      map[int64]model.Chat
	wake         chan struct{}
	stop         chan struct{}
	revision     atomic.Uint64
	clock        func() time.Time

	// Owned by the writer.
	seen   map[int64]time.Time
	active map[int64]model.JournalEvent
}

func (j *journalQueue) now() time.Time {
	if j.clock != nil {
		return j.clock()
	}
	return time.Now().Truncate(time.Second)
}

func (s *Store) SetJournal(on bool, days int) {
	j := &s.journal
	if days == 0 {
		days = 30
	}
	days = max(1, min(365, days))
	cache := s.Cache()
	protect := on && cache != nil && cache.KeepsDeleted()
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.days == days && j.on.Load() == on && j.protect == protect {
		return
	}
	j.days, j.protect = days, protect
	j.on.Store(on)
	if !on {
		j.missing = nil
	}
	select {
	case j.wake <- struct{}{}:
	default:
	}
}

func (s *Store) JournalRevision(int64) uint64 { return s.journal.revision.Load() }

func (s *Store) Journal(ctx context.Context, q model.JournalQuery) ([]model.JournalEvent, error) {
	cache := s.Cache()
	if cache == nil {
		return nil, nil
	}
	return cache.Journal(ctx, q)
}

func (j *journalQueue) enqueue(e model.JournalEvent) {
	if !j.on.Load() {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.on.Load() {
		return
	}
	if e.Own {
		delete(j.missing, e.ChatID)
	}
	j.pending = append(j.pending, e)
}

func (j *journalQueue) status(id int64, status tg.UserStatusClass) {
	if !j.on.Load() {
		return
	}
	e := model.JournalEvent{Kind: model.JournalOnline, ChatID: id, At: j.now()}
	switch v := status.(type) {
	case *tg.UserStatusOnline:
		e.Expected = time.Unix(int64(v.Expires), 0)
	case *tg.UserStatusOffline:
		e.Until = time.Unix(int64(v.WasOnline), 0)
	default:
		return
	}
	j.enqueue(e)
}

func (j *journalQueue) chat(c model.Chat, kind model.JournalKind, own bool) {
	if c.ID == 0 || c.Kind == model.KindSaved || isThread(c.ID) {
		return
	}
	j.enqueue(model.JournalEvent{ChatID: c.ID, Name: c.Title, ChatKind: c.Kind, Kind: kind, Own: own, At: j.now()})
}

func (j *journalQueue) removed(chats []model.Chat, id int64) {
	for _, c := range chats {
		if c.ID == id {
			j.chat(c, model.JournalChatDeleted, true)
			return
		}
	}
}

func (j *journalQueue) mention(c model.Chat, m model.Message) {
	if !m.Outgoing {
		j.enqueue(model.JournalEvent{Kind: model.JournalMention, ChatID: m.Key.ChatID, Name: c.Title, ChatKind: c.Kind, Message: &m, At: m.Date})
	}
}

func (s *Store) journalDialogs() map[int64]model.Chat {
	if !s.journal.on.Load() || !s.dialogsComplete.Load() {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[int64]model.Chat, len(s.chats))
	for _, c := range s.chats {
		out[c.ID] = c
	}
	return out
}

func (s *Store) compareDialogs(before map[int64]model.Chat) {
	if before == nil {
		return
	}
	after := s.journalDialogs()
	for id, c := range after {
		if old, ok := before[id]; !ok {
			s.journal.chat(c, model.JournalChatNew, false)
		} else if old.Last.ID != 0 && c.Last.ID == 0 {
			s.journal.check(old)
		}
		delete(before, id)
	}
	for _, c := range before {
		s.journal.check(c)
	}
}

func (j *journalQueue) check(c model.Chat) {
	if !j.on.Load() || c.Kind == model.KindSaved {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.missing == nil {
		j.missing = map[int64]model.Chat{}
	}
	j.missing[c.ID] = c
}

// A missing preview alone proves nothing. Check the batch after the two
// dialog folders and any archive moves have had time to settle.
func (s *Store) checkMissing(ctx context.Context, missing map[int64]model.Chat) {
	if len(missing) == 0 {
		return
	}
	c := s.history
	c.mu.Lock()
	api := c.api
	var peers []tg.InputDialogPeerClass
	for id := range missing {
		if p := c.peers[id]; p.ID != 0 {
			peers = append(peers, p.dialogPeer())
		}
	}
	c.mu.Unlock()
	if api == nil || len(peers) == 0 {
		return
	}
	for batch := range slices.Chunk(peers, 100) {
		res, err := api.MessagesGetPeerDialogs(ctx, batch)
		if err != nil {
			continue
		}
		current := s.journalDialogs()
		for _, raw := range res.Dialogs {
			d, ok := raw.(*tg.Dialog)
			if !ok || d.TopMessage != 0 {
				continue
			}
			id := peerID(d.Peer)
			old, ok := missing[id]
			if !ok {
				continue
			}
			kind := model.JournalChatDeleted
			if _, ok := current[id]; ok {
				kind = model.JournalChatCleared
			}
			s.journal.chat(old, kind, false)
		}
	}
}

func (s *Store) journalWriter(cache *historycache.Cache) {
	defer crash.Recover("event journal", nil)
	j := &s.journal
	j.active = make(map[int64]model.JournalEvent)
	j.seen = make(map[int64]time.Time)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	last, err := cache.JournalPresence(ctx)
	_ = s.unkept("read journal", err)
	var recovered []model.JournalEvent
	for _, e := range last {
		if e.Until.IsZero() {
			e.Until = e.Expected
			recovered = append(recovered, e)
		}
		j.seen[e.ChatID] = e.Until
	}
	_ = s.unkept("close journal sessions", ifRoom(cache.SaveJournal(ctx, recovered)))
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	daily := time.NewTicker(24 * time.Hour)
	defer daily.Stop()
	for {
		trim, stop := false, false
		select {
		case <-j.stop:
			stop = true
		case <-j.wake:
			trim = true
		case <-daily.C:
			trim = true
		case <-tick.C:
		}
		j.mu.Lock()
		days, protect, missing := j.days, j.protect, j.missing
		j.missing = nil
		j.mu.Unlock()
		if !stop && len(missing) > 0 {
			check, done := context.WithTimeout(ctx, 5*time.Second)
			s.checkMissing(check, missing)
			done()
		}
		s.flushJournal(ctx, cache, stop)
		if trim && days != 0 {
			_ = s.unkept("expire journal", ifRoom(cache.TrimJournal(ctx, j.now(), days)))
			_ = s.unkept("protect journal media", ifRoom(cache.ProtectAdmin(ctx, protect)))
			j.revision.Add(1)
			s.changed()
		}
		if stop {
			return
		}
	}
}

func (s *Store) flushJournal(ctx context.Context, cache *historycache.Cache, stop bool) {
	j := &s.journal
	j.mu.Lock()
	pending := j.pending
	j.pending = nil
	j.mu.Unlock()
	if len(pending) == 0 && len(j.active) == 0 {
		return
	}
	var events []model.JournalEvent
	var dialogs map[int64]bool
	closeSession := func(e model.JournalEvent, until time.Time) {
		e.Until = until
		events = append(events, e)
		delete(j.active, e.ChatID)
		j.seen[e.ChatID] = until
	}
	for _, e := range pending {
		if e.Kind != model.JournalOnline {
			events = append(events, e)
			continue
		}
		id := e.ChatID
		s.history.mu.Lock()
		peer := s.history.peers[id]
		s.history.mu.Unlock()
		if peer.Rights.Bot || peer.Rights.Self {
			continue
		}
		if !peer.Contact {
			if dialogs == nil {
				dialogs = map[int64]bool{}
				s.mu.RLock()
				for _, ch := range s.chats {
					if ch.Kind == model.KindUser {
						dialogs[ch.ID] = true
					}
				}
				s.mu.RUnlock()
			}
			if !dialogs[id] {
				continue
			}
		}
		e.Name = peer.Name
		active, ok := j.active[id]
		if !e.Expected.IsZero() {
			if !e.Expected.After(e.At) {
				continue
			}
			if ok && active.Expected.Before(e.At) {
				closeSession(active, active.Expected)
				ok = false
			}
			if ok {
				e.At = active.At
			}
			j.active[id] = e
			events = append(events, e)
		} else if ok {
			if !e.Until.Before(active.At) {
				closeSession(active, e.Until)
			}
		} else if e.Until.Unix() > 0 && e.Until.After(j.seen[id]) {
			e.At = e.Until
			closeSession(e, e.Until)
		}
	}
	now := j.now()
	for _, e := range j.active {
		if stop || !e.Expected.After(now) {
			closeSession(e, e.Expected)
		} else if !j.on.Load() {
			closeSession(e, now)
		}
	}
	if len(events) > 0 {
		_ = s.unkept("write journal", ifRoom(cache.SaveJournal(ctx, events)))
		j.revision.Add(1)
		if !stop {
			s.changed()
		}
	}
}
