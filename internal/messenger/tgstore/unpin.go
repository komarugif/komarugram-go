// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"

	"github.com/gotd/td/tg"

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
	if isThread(chat) || model.IsSecretDialog(chat) {
		return false
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.peers[chat].canPin() {
		return false
	}
	if id == 0 {
		return true
	}
	p := c.pinned[chat]
	return p != nil && slices.Contains(p.IDs, id) && !c.withheld.HidesPin(model.MessageKey{ChatID: chat, MessageID: id})
}

// WithholdPinned implements model.MessageUnpinner.
func (s *Store) WithholdPinned(chat int64, ids []model.MessageID) func() {
	return s.withholding(s.history.withheld.Pins(chat, ids))
}

// UnpinMessages implements model.MessageUnpinner: one request a message, as
// Telegram Desktop sends them, or the whole chat's at once.
func (s *Store) UnpinMessages(ctx context.Context, chat int64, ids []model.MessageID) error {
	c := s.history
	c.mu.Lock()
	api, peer := c.api, c.peers[chat]
	c.mu.Unlock()
	if api == nil || peer.ID == 0 {
		return errNotConnected
	}
	if len(ids) == 0 {
		// Telegram unpins as many as it can at a time.
		for {
			done, err := api.MessagesUnpinAllMessages(ctx, &tg.MessagesUnpinAllMessagesRequest{Peer: peer.input()})
			if err != nil {
				return err
			}
			if done.Offset <= 0 {
				break
			}
		}
		c.mu.Lock()
		var all []int
		if p := c.pinned[chat]; p != nil {
			for _, id := range p.IDs {
				all = append(all, int(id))
			}
		}
		c.mu.Unlock()
		s.applyPinned(ctx, chat, all, false)
		return nil
	}
	for _, id := range ids {
		updates, err := api.MessagesUpdatePinnedMessage(ctx, &tg.MessagesUpdatePinnedMessageRequest{Unpin: true, Peer: peer.input(), ID: int(id)})
		if err != nil {
			return err
		}
		s.applyPinned(ctx, chat, []int{int(id)}, false)
		if err := s.Handle(ctx, updates); err != nil {
			return err
		}
	}
	return nil
}

// CanPin implements model.MessagePinner. Of the pinned messages the latest
// are known: an older one pinned already is pinned again to no effect.
func (s *Store) CanPin(chat int64, id model.MessageID) bool {
	if id <= 0 || isThread(chat) || model.IsSecretDialog(chat) {
		return false
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.pinned[chat]
	return c.peers[chat].canPin() && (p == nil || !slices.Contains(p.IDs, id))
}

// PinMessage implements model.MessagePinner.
func (s *Store) PinMessage(ctx context.Context, chat int64, id model.MessageID, o model.PinOptions) error {
	c := s.history
	c.mu.Lock()
	api, peer := c.api, c.peers[chat]
	c.mu.Unlock()
	if api == nil || peer.ID == 0 {
		return errNotConnected
	}
	updates, err := api.MessagesUpdatePinnedMessage(ctx, &tg.MessagesUpdatePinnedMessageRequest{
		Silent: o.Silent, PmOneside: o.OnlyMe, Peer: peer.input(), ID: int(id),
	})
	if err != nil {
		return err
	}
	c.mu.Lock()
	if p := c.pinned[chat]; p != nil {
		// An older message than those the account hid shows the bar too.
		p.Hidden = 0
	}
	c.mu.Unlock()
	s.applyPinned(ctx, chat, []int{int(id)}, true)
	s.changed()
	return s.Handle(ctx, updates)
}
