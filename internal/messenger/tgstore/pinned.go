// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// pinnedLimit is how many of the latest pinned messages of a chat are
// loaded: messages.search pages them, and the bar rarely goes further.
const pinnedLimit = 100

// pinned are a chat's pinned messages, as the cache keeps them.
type pinned struct {
	IDs []model.MessageID
	// Hidden is the latest pinned message when the account hid them all;
	// a newer pin shows them again.
	Hidden model.MessageID `json:",omitempty"`
	// loading is set while they are on their way; loaded, once Telegram
	// told them. A load that failed is tried again after retry.
	loading, loaded bool
	retry           time.Time
	// changed is set by an update that came while they were on their way.
	changed bool
}

// pinScope is whose pinned messages a chat shows: a chat's own, or those of a
// topic of it.
type pinScope struct {
	// of is the chat or the topic's thread, which the pinned messages are
	// kept by; 0 for none.
	of int64
	// chat is the one they are in, and top the topic, 0 for a chat's own.
	chat int64
	top  int
}

// pinsOf is the scope of chat: a chat, a topic's thread, or the list of
// either's pinned messages. The comments to a post have none of their own, as
// in Telegram Desktop. The caller holds c.mu.
func (c *conversation) pinsOf(chat int64) pinScope {
	if model.IsSecretDialog(chat) {
		return pinScope{}
	}
	if !isThread(chat) {
		return pinScope{of: chat, chat: chat}
	}
	t := c.threads[chat]
	switch {
	case t == nil || t.group == 0:
		return pinScope{}
	case t.pins != 0:
		return pinScope{of: t.pins, chat: t.group, top: t.top}
	case t.topic:
		return pinScope{of: chat, chat: t.group, top: t.top}
	}
	return pinScope{}
}

// key is where the cache keeps the scope's: a thread's id lasts only for the
// session.
func (p pinScope) key() string {
	if p.top != 0 {
		return fmt.Sprintf("pinned/%d/%d", p.chat, p.top)
	}
	return fmt.Sprintf("pinned/%d", p.chat)
}

// shown are the pinned messages to show: none while they are hidden.
func (p *pinned) shown() []model.MessageID {
	if len(p.IDs) == 0 || p.Hidden != 0 && p.IDs[len(p.IDs)-1] <= p.Hidden {
		return nil
	}
	return p.IDs
}

// PinnedMessages returns chat's pinned messages: from the cache at first,
// then from Telegram (messages.search with the pinned filter), and as
// updates change them.
func (s *Store) PinnedMessages(chat int64) []model.MessageID {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	scope := c.pinsOf(chat)
	if scope.of == 0 {
		return nil
	}
	if c.pinned == nil {
		c.pinned = map[int64]*pinned{}
	}
	p := c.pinned[scope.of]
	if p == nil {
		p = &pinned{}
		c.pinned[scope.of] = p
	}
	if !p.loaded && !p.loading && !c.closing && c.cache != nil && time.Now().After(p.retry) {
		p.loading, p.changed = true, false
		c.wg.Go(func() {
			defer crash.Recover("pinned messages", func(*crash.Panic) { s.pinnedLoaded(scope.of, nil, false) })
			ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
			defer cancel()
			s.loadPinned(ctx, scope)
		})
	}
	asked := c.asked(scope)
	ids := slices.DeleteFunc(slices.Clone(p.shown()), asked.unpins)
	if pins := asked.pins(); len(pins) > 0 {
		ids = append(ids, pins...)
		slices.Sort(ids)
		ids = slices.Compact(ids)
	}
	return slices.DeleteFunc(ids, func(id model.MessageID) bool {
		return c.withheld.HidesPin(model.MessageKey{ChatID: scope.chat, MessageID: id})
	})
}

// HidePinned hides chat's pinned messages until a newer one is pinned.
func (s *Store) HidePinned(chat int64) (undo func()) {
	c := s.history
	c.mu.Lock()
	scope := c.pinsOf(chat)
	p := c.pinned[scope.of]
	if p == nil || len(p.IDs) == 0 {
		c.mu.Unlock()
		return nil
	}
	before, hidden := p.Hidden, p.IDs[len(p.IDs)-1]
	c.mu.Unlock()
	if !s.setPinnedHidden(scope, before, hidden) {
		return nil
	}
	return func() { s.setPinnedHidden(scope, hidden, before) }
}

// setPinnedHidden hides the scope's pinned messages up to one, 0 for none,
// where they were hidden up to was: hidden anew since, they stay so.
func (s *Store) setPinnedHidden(scope pinScope, was, hidden model.MessageID) bool {
	c := s.history
	c.mu.Lock()
	p := c.pinned[scope.of]
	if p == nil || p.Hidden != was {
		c.mu.Unlock()
		return false
	}
	p.Hidden = hidden
	saved := pinned{IDs: slices.Clone(p.IDs), Hidden: p.Hidden}
	cache := c.cache
	c.mu.Unlock()
	if cache != nil {
		_ = cache.Put(context.Background(), scope.key(), saved)
	}
	s.changed()
	return true
}

// loadPinned reads the scope's pinned messages from the cache, then asks
// Telegram for them. The messages found are kept as looked up, for the
// bar to show without asking again.
func (s *Store) loadPinned(ctx context.Context, scope pinScope) {
	c := s.history
	c.mu.Lock()
	api, cache, peer := c.api, c.cache, c.peers[scope.chat]
	c.mu.Unlock()
	var saved pinned
	if ok, err := cache.Get(ctx, scope.key(), &saved); err == nil && ok {
		s.pinnedLoaded(scope.of, &saved, false)
	}
	if api == nil || peer.ID == 0 {
		s.pinnedLoaded(scope.of, nil, false)
		return
	}
	res, err := api.MessagesSearch(ctx, pinnedSearch(peer, scope.top, 0, 0, pinnedLimit))
	if err != nil {
		s.pinnedLoaded(scope.of, nil, false)
		return
	}
	mod, ok := res.AsModified()
	if !ok {
		s.pinnedLoaded(scope.of, nil, false)
		return
	}
	s.rememberPeers(mod.GetUsers(), mod.GetChats())
	c.apply.Lock()
	msgs, err := s.convert(ctx, mod.GetMessages(), false, ^uint64(0))
	c.apply.Unlock()
	if err != nil {
		s.pinnedLoaded(scope.of, nil, false)
		return
	}
	found := pinned{Hidden: saved.Hidden}
	c.mu.Lock()
	if p := c.pinned[scope.of]; p != nil {
		// Hidden meanwhile, they stay so.
		found.Hidden = p.Hidden
	}
	if c.lookups == nil {
		c.lookups = map[model.MessageKey]*lookup{}
	}
	for _, m := range msgs {
		if m.Key.ChatID != scope.chat {
			continue
		}
		found.IDs = append(found.IDs, m.Key.MessageID)
		c.lookups[m.Key] = &lookup{msg: m, state: model.LookupFound}
	}
	c.mu.Unlock()
	slices.Sort(found.IDs)
	found.IDs = slices.Compact(found.IDs)
	if s.pinnedOutdated(scope.of) {
		// Pinned or unpinned since it was asked: it is asked again.
		return
	}
	_ = cache.Put(ctx, scope.key(), found)
	s.pinnedLoaded(scope.of, &found, true)
}

// pinnedSearch asks for the pinned messages of a chat, or of a topic of it.
func pinnedSearch(peer peerRecord, top, offset, add, limit int) *tg.MessagesSearchRequest {
	req := &tg.MessagesSearchRequest{Peer: peer.input(), Filter: &tg.InputMessagesFilterPinned{}, OffsetID: offset, AddOffset: add, Limit: limit}
	if top != 0 {
		req.SetTopMsgID(top)
	}
	return req
}

// pinnedOutdated ends a load whose answer an update has outrun.
func (s *Store) pinnedOutdated(of int64) bool {
	c := s.history
	c.mu.Lock()
	p := c.pinned[of]
	outdated := p != nil && p.changed
	if outdated {
		p.loading = false
	}
	c.mu.Unlock()
	if outdated {
		s.changed()
	}
	return outdated
}

// pinnedLoaded keeps the pinned messages loaded, if any, and ends the
// loading when done. of is the chat or the topic they are of.
func (s *Store) pinnedLoaded(of int64, got *pinned, done bool) {
	c := s.history
	c.mu.Lock()
	p := c.pinned[of]
	if p == nil {
		p = &pinned{}
		c.pinned[of] = p
	}
	if got != nil && !p.loaded && !p.changed {
		p.IDs, p.Hidden = got.IDs, got.Hidden
	}
	if done {
		p.loaded = true
	}
	if got == nil || done {
		p.loading = false
	}
	if got == nil && !done {
		p.retry = time.Now().Add(lookupRetry)
	}
	var add []model.MessageID
	list := c.pinLists[of]
	if done && list != 0 {
		add = c.matchPinList(list, p.IDs)
	}
	c.mu.Unlock()
	s.addToPinList(list, add)
	s.changed()
}

// applyPinned applies an update that pins or unpins messages of chat, in the
// topics they are in and in the lists open of them too.
func (s *Store) applyPinned(ctx context.Context, chat int64, ids []int, pin bool) {
	c := s.history
	type saving struct {
		key string
		pinned
	}
	var saves []saving
	c.mu.Lock()
	for of, p := range c.pinned {
		scope := c.pinsOf(of)
		if scope.chat != chat {
			continue
		}
		p.changed = p.changed || p.loading
		changed := false
		for _, id := range ids {
			id := model.MessageID(id)
			i, found := slices.BinarySearch(p.IDs, id)
			if pin == found {
				continue
			}
			if pin && scope.top != 0 {
				m, known := c.messageKnown(model.MessageKey{AccountID: c.account, ChatID: chat, MessageID: id})
				if !known {
					// Telegram does not say what topic it is in.
					p.loaded, p.retry = false, time.Time{}
					continue
				}
				if m.TopicID() != scope.top {
					continue
				}
			}
			changed = true
			if pin {
				p.IDs = slices.Insert(p.IDs, i, id)
			} else {
				p.IDs = slices.Delete(p.IDs, i, i+1)
			}
		}
		if changed {
			saves = append(saves, saving{scope.key(), pinned{IDs: slices.Clone(p.IDs), Hidden: p.Hidden}})
		}
	}
	lists := c.pinListsOf(chat)
	messages := make([]model.MessageID, len(ids))
	for i, id := range ids {
		messages[i] = model.MessageID(id)
	}
	if !pin {
		for _, list := range lists {
			c.dropFromPinList(list, messages)
		}
	}
	cache := c.cache
	c.mu.Unlock()
	if pin {
		for _, list := range lists {
			s.addToPinList(list, messages)
		}
	}
	if cache != nil {
		for _, save := range saves {
			_ = cache.Put(ctx, save.key, save.pinned)
		}
	}
}

// unpinDeleted takes messages deleted off those pinned: Telegram does not tell
// of it apart. chat is 0 for ids that private chats and basic groups share.
func (s *Store) unpinDeleted(ctx context.Context, chat int64, ids []int) {
	c := s.history
	chats := map[int64]bool{}
	c.mu.Lock()
	note := func(of int64) {
		if in := c.pinsOf(of).chat; in != 0 && (in == chat || chat == 0 && in > -1000000000000) {
			chats[in] = true
		}
	}
	for of := range c.pinned {
		note(of)
	}
	for of := range c.pinLists {
		note(of)
	}
	dropped := c.pinQueue.drop(func(j *pinJob) bool {
		return j.ID != 0 && (j.Chat == chat || chat == 0 && j.Chat > -1000000000000) && slices.Contains(ids, int(j.ID))
	})
	c.mu.Unlock()
	if dropped {
		s.savePins()
	}
	for in := range chats {
		s.applyPinned(ctx, in, ids, false)
	}
}

// missedPins has the pinned messages of chat, or of every one for 0, asked
// for again when they are shown next: updates of them were missed. The caller
// holds c.mu.
func (c *conversation) missedPins(chat int64) {
	for of, p := range c.pinned {
		if chat == 0 || c.pinsOf(of).chat == chat {
			p.loaded, p.retry = false, time.Time{}
			p.changed = p.changed || p.loading
		}
	}
}

// messageKnown is a message the store has at hand: looked up, or in a history
// loaded. The caller holds c.mu.
func (c *conversation) messageKnown(key model.MessageKey) (model.Message, bool) {
	if l := c.lookups[key]; l != nil && l.state == model.LookupFound {
		return l.msg, true
	}
	for _, id := range append(c.threadsOf(key.ChatID), key.ChatID) {
		h := c.histories[id]
		if h == nil {
			continue
		}
		i, ok := slices.BinarySearchFunc(h.Messages, key.MessageID, func(m model.Message, id model.MessageID) int {
			return cmp.Compare(m.Key.MessageID, id)
		})
		if ok && h.Messages[i].Key == key {
			return h.Messages[i], true
		}
	}
	return model.Message{}, false
}
