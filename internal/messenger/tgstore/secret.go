// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"runtime"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// Keep the private list separate from Chats, which also supplies forward
// destinations, search, drafts and the persistent cloud dialog snapshot.
func (s *Store) secretChanged() {
	s.secretRevision.Add(1)
	s.changed()
}

func (s *Store) SecretHasInbox() bool { return s.secretInbox.Load() != nil }

// UseSecretInbox transfers ownership to the account session. Keep the
// reader alive across a network failure. Only replace it with delivery
// stopped, before reconnect, retirement or shutdown.
func (s *Store) UseSecretInbox(inbox *secretchat.Inbox) error {
	old := s.secretInbox.Swap(inbox)
	if old == inbox {
		return nil
	}
	s.secretChanged()
	if old != nil {
		return old.Close()
	}
	return nil
}

func (s *Store) SecretStatus() (available, online bool, revision uint64) {
	s.ghost.mu.Lock()
	silent := s.ghost.silent
	s.ghost.mu.Unlock()
	return !silent && runtime.GOOS != "js" && s.Secrets != nil, s.secretConnected.Load(), s.secretRevision.Load()
}

func (s *Store) SecretPeerName(id int64) string {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	return s.history.peers[id].Name
}

func (s *Store) SecretAction(ctx context.Context, action secretchat.Action, dialog, user int64) ([]secretchat.Chat, error) {
	enabled, online, _ := s.SecretStatus()
	if !enabled {
		return nil, errNotConnected
	}
	if action == secretchat.List {
		if i := s.secretInbox.Load(); i != nil {
			return i.Handshake(nil).Chats(ctx)
		}
	}
	if !online {
		return nil, errNotConnected
	}
	req := secretchat.Request{Action: action, ChatID: model.SecretChatID(dialog)}
	switch action {
	case secretchat.Start:
		_, p, _ := s.chatPeer(user)
		if user <= 0 || p.Kind != "user" || p.ID != user || p.Hash == 0 || p.Rights.Bot || p.Rights.Self || user == s.Me().ID {
			return nil, errUnknownPeer
		}
		req.Peer = tg.InputUser{UserID: user, AccessHash: p.Hash}
	case secretchat.List, secretchat.Retire:
	default:
		if req.ChatID == 0 {
			return nil, errUnknownPeer
		}
	}
	return s.Secrets.Do(ctx, req)
}

func (s *Store) SecretMessages(ctx context.Context, dialog int64, op secretchat.Operation) ([]secretchat.Message, error) {
	id := model.SecretChatID(dialog)
	if id == 0 {
		return nil, errUnknownPeer
	}
	enabled, online, _ := s.SecretStatus()
	if !enabled {
		return nil, errNotConnected
	}
	if op.Kind == secretchat.History {
		if i := s.secretInbox.Load(); i != nil {
			messages, err := i.LocalHistory(ctx, id)
			if err == nil {
				s.restoreStickerSets(ctx, messages)
			}
			return messages, err
		}
		return nil, errNotConnected
	}
	if !online {
		return nil, errNotConnected
	}
	return s.Secrets.Messages(ctx, id, op)
}
