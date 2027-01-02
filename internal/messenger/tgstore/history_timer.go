// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func (s *Store) CanSetHistoryTimer(chat int64) bool {
	if model.IsSecretDialog(chat) || isThread(chat) {
		return false
	}
	s.ghost.mu.Lock()
	readOnly := s.ghost.silent
	s.ghost.mu.Unlock()
	_, peer, _ := s.chatPeer(chat)
	if readOnly || peer.ID == 0 || peer.Rights.Monoforum {
		return false
	}
	switch peer.Kind {
	case "user":
		return !peer.Rights.Bot && !peer.Rights.Self && peer.ID != s.Me().ID
	case "chat", "channel":
		return peer.Rights.Creator || peer.Rights.Delete
	}
	return false
}

func (s *Store) SetHistoryTimer(ctx context.Context, chat int64, seconds int) error {
	if !s.CanSetHistoryTimer(chat) {
		return errUnknownPeer
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	result, err := api.MessagesSetHistoryTTL(ctx, &tg.MessagesSetHistoryTTLRequest{Peer: peer.input(), Period: seconds})
	if tgerr.Is(err, "CHAT_NOT_MODIFIED") {
		return nil
	}
	if err != nil {
		return err
	}
	return s.Handle(ctx, result)
}
