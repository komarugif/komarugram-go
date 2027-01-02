// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"slices"

	"komarugram/internal/messenger/model"
)

var (
	_ model.MessagePinner   = (*Store)(nil)
	_ model.MessageUnpinner = (*Store)(nil)
)

// canPin tells whether the account may pin and unpin messages of p, as
// Telegram Desktop's PeerData::canPinMessages.
func (p peerRecord) canPin() bool {
	r := p.Rights
	switch {
	case p.Kind == "user":
		return true
	case p.Kind != "chat" && p.Kind != "channel" || p.Migrated || !r.Known || r.Left || r.Monoforum:
		return false
	case r.Creator:
		return true
	case r.Broadcast:
		return r.Management&model.AdminEditPosts != 0
	}
	return r.Management&model.AdminPinPosts != 0 || !r.PinBlocked && r.GroupDefaults&model.RestrictPin == 0
}

// CanUnpin implements model.MessageUnpinner. A message is pinned though the
// account hid the bar of the pinned ones.
func (s *Store) CanUnpin(chat int64, id model.MessageID) bool {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	scope := c.pinsOf(chat)
	if scope.of == 0 || !c.peers[scope.chat].canPin() {
		return false
	}
	if id == 0 {
		return true
	}
	asked := c.asked(scope)
	return (asked.pin[id] || c.isPinned(chat, scope, id)) && !asked.unpins(id) && !c.withheld.HidesPin(model.MessageKey{ChatID: scope.chat, MessageID: id})
}

// isPinned tells whether a message is among those of scope known to be
// pinned: the latest ones, and those the list of them, when chat is one, has
// loaded. The caller holds c.mu.
func (c *conversation) isPinned(chat int64, scope pinScope, id model.MessageID) bool {
	if p := c.pinned[scope.of]; p != nil && slices.Contains(p.IDs, id) {
		return true
	}
	t, h := c.threads[chat], c.histories[chat]
	return t != nil && t.pins != 0 && h != nil && slices.ContainsFunc(h.Messages, func(m model.Message) bool { return m.Key.MessageID == id })
}

// knownPins are the messages of scope known to be pinned, those of its topics
// too. The caller holds c.mu.
func (c *conversation) knownPins(scope pinScope) []model.MessageID {
	var out []model.MessageID
	in := func(of int64) bool {
		s := c.pinsOf(of)
		return s.chat == scope.chat && (scope.top == 0 || s.top == scope.top)
	}
	for of, p := range c.pinned {
		if in(of) {
			out = append(out, p.IDs...)
		}
	}
	for of, list := range c.pinLists {
		if h := c.histories[list]; h != nil && in(of) {
			for _, m := range h.Messages {
				out = append(out, m.Key.MessageID)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// WithholdPinned implements model.MessageUnpinner.
func (s *Store) WithholdPinned(chat int64, ids []model.MessageID) func() {
	c := s.history
	c.mu.Lock()
	scope := c.pinsOf(chat)
	if len(ids) == 0 && scope.top != 0 {
		// The other topics keep theirs.
		if ids = c.knownPins(scope); len(ids) == 0 {
			c.mu.Unlock()
			return func() {}
		}
	}
	c.mu.Unlock()
	return s.withholding(c.withheld.Pins(scope.chat, ids))
}

// CanPin implements model.MessagePinner. Of the pinned messages the latest
// are known: an older one pinned already is pinned again to no effect.
func (s *Store) CanPin(chat int64, id model.MessageID) bool {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	scope := c.pinsOf(chat)
	return id > 0 && scope.of != 0 && c.peers[scope.chat].canPin() && !c.asked(scope).pin[id] && !c.isPinned(chat, scope, id)
}
