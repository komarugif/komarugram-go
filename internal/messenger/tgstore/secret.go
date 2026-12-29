// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"runtime"
	"time"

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
		if err := old.Close(); err != nil {
			return err
		}
	}
	s.ghost.mu.Lock()
	readOnly := s.ghost.silent
	s.ghost.mu.Unlock()
	if inbox != nil && !readOnly {
		inbox.WatchExpiry(s.secretChanged)
	}
	return nil
}

// SecretInbox is the inbox in use, which one connection leaves to the next.
func (s *Store) SecretInbox() *secretchat.Inbox { return s.secretInbox.Load() }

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
	if action == secretchat.Pin || action == secretchat.Unpin {
		i := s.secretInbox.Load()
		if i == nil || model.SecretChatID(dialog) == 0 {
			return nil, errUnknownPeer
		}
		err := i.SetPinned(ctx, model.SecretChatID(dialog), action == secretchat.Pin)
		if err == nil {
			s.secretChanged()
		}
		return nil, err
	}
	if action == secretchat.List {
		if i := s.secretInbox.Load(); i != nil {
			return i.Handshake(nil).Chats(ctx)
		}
	}
	if action == secretchat.Discard {
		if i := s.secretInbox.Load(); i != nil {
			closed, err := i.Forget(ctx, model.SecretChatID(dialog))
			if closed {
				s.secretChanged()
			}
			if closed || err != nil {
				return nil, err
			}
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
	i := s.secretInbox.Load()
	if enabled, _, _ := s.SecretStatus(); !enabled || i == nil {
		return nil, errNotConnected
	}
	if op.Kind == secretchat.History {
		messages, err := i.LocalHistory(ctx, id)
		if err == nil {
			s.restoreStickerSets(ctx, messages)
		}
		return messages, err
	}
	// Committed here, sent once there is a connection: neither waits for
	// what the account's worker is doing.
	messages, err := i.Perform(ctx, id, op)
	if err == nil {
		s.secretChanged()
	}
	return messages, err
}

// SecretUnread counts the secret chats with unread messages. Chats, which
// the other counts are made of, leaves them out.
func (s *Store) SecretUnread() (n int) {
	i := s.secretInbox.Load()
	if ok, _, _ := s.SecretStatus(); !ok || i == nil {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	chats, _ := i.Handshake(nil).Chats(ctx)
	for _, c := range chats {
		if c.Unread > 0 {
			n++
		}
	}
	return n
}

func (s *Store) SecretDraft(ctx context.Context, dialog int64) (*model.Draft, error) {
	i := s.secretInbox.Load()
	if ok, _, _ := s.SecretStatus(); !ok || i == nil || model.SecretChatID(dialog) == 0 {
		return nil, errNotConnected
	}
	return i.Draft(ctx, model.SecretChatID(dialog))
}

func (s *Store) SaveSecretDraft(ctx context.Context, dialog int64, d *model.Draft) error {
	i := s.secretInbox.Load()
	if ok, _, _ := s.SecretStatus(); !ok || i == nil || model.SecretChatID(dialog) == 0 {
		return errNotConnected
	}
	return i.SaveDraft(ctx, model.SecretChatID(dialog), d)
}

func (s *Store) SendSecretTyping(dialog int64) {
	if model.SecretChatID(dialog) != 0 {
		s.dispatchAction(dialog, model.ActionTyping, 0)
	}
}

func (s *Store) secretTyping(id int) {
	if dialog := model.SecretDialogID(id); dialog != 0 {
		now := time.Now()
		s.putActivity(dialog, model.Activity{Action: model.ActionTyping, Until: now.Add(activityShown)}, now)
	}
}

func (s *Store) secretNotice(id, date int, silent bool) {
	dialog := model.SecretDialogID(id)
	s.endActivity(dialog, 0)
	if f := s.notices.Load(); f != nil && dialog != 0 && time.Since(time.Unix(int64(date), 0)) <= noticeAge {
		(*f)(model.MessageNotice{Chat: model.Chat{ID: dialog, Kind: model.KindSecret}, Silent: silent})
	}
}
