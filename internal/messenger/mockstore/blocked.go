// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

// demoBlocked are the peers the demo has blocked from the start.
func demoBlocked() []model.BlockedPeer {
	return []model.BlockedPeer{
		{Chat: model.Chat{ID: 9001, Kind: model.KindUser, Title: "Виктор Спамов"}, Phone: "+7 900 000-00-01"},
		{Chat: model.Chat{ID: 9002, Kind: model.KindBot, Title: "Казино Бот"}, Username: "casino_demo_bot"},
		{Chat: model.Chat{ID: 9003, Kind: model.KindUser, Title: "Незнакомец"}},
	}
}

func (s *Store) blockedLocked() []model.BlockedPeer {
	if !s.blockedMade {
		s.blockedMade, s.blocked = true, demoBlocked()
	}
	return s.blocked
}

// Blocked implements model.BlockedSource.
func (s *Store) Blocked(peer int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.blockedLocked(), func(p model.BlockedPeer) bool { return p.Chat.ID == peer })
}

// BlockRights implements model.Blocker.
func (s *Store) BlockRights(peer int64) model.BlockRights {
	blocked := s.Blocked(peer)
	if c, ok := s.chatOf(peer); ok {
		return model.BlockRights{Can: c.Kind == model.KindUser || c.Kind == model.KindBot, Blocked: blocked, Bot: c.Kind == model.KindBot}
	}
	return model.BlockRights{Can: blocked, Blocked: blocked}
}

// SetBlocked implements model.Blocker in memory.
func (s *Store) SetBlocked(ctx context.Context, peer int64, blocked bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c, _ := s.chatOf(peer)
	s.mu.Lock()
	list := slices.DeleteFunc(slices.Clone(s.blockedLocked()), func(p model.BlockedPeer) bool { return p.Chat.ID == peer })
	if blocked {
		list = append([]model.BlockedPeer{{Chat: model.Chat{ID: peer, Kind: c.Kind, Title: c.Title}}}, list...)
	}
	s.blocked = list
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}

// BlockedPeers implements model.Blocker.
func (s *Store) BlockedPeers() model.BlockedList {
	s.mu.Lock()
	defer s.mu.Unlock()
	return model.BlockedList{Peers: s.blockedLocked(), Loaded: true}
}

// ReloadBlocked implements model.Blocker; the demo's list is there.
func (s *Store) ReloadBlocked() {}

// chatOf is the demo's chat id.
func (s *Store) chatOf(id int64) (model.Chat, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.chats {
		if c.ID == id {
			return c, true
		}
	}
	return model.Chat{}, false
}

var _ model.Blocker = (*Store)(nil)
