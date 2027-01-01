// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"sync"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// chatTranslations are the chats whose translation bar the user hid or
// showed, as Telegram keeps it in the full chat (translations_disabled),
// read once a session and changed with messages.togglePeerTranslations.
type chatTranslations struct {
	mu     sync.Mutex
	hidden map[int64]bool
}

func (t *chatTranslations) get(chat int64) (hidden, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	hidden, ok = t.hidden[chat]
	return hidden, ok
}

func (t *chatTranslations) set(chat int64, hidden bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.hidden == nil {
		t.hidden = map[int64]bool{}
	}
	t.hidden[chat] = hidden
}

// learn is set for a chat not known yet: what the user set since is newer than
// an answer asked for before it.
func (t *chatTranslations) learn(chat int64, hidden bool) {
	if _, ok := t.get(chat); !ok {
		t.set(chat, hidden)
	}
}

var errUnknownPeer = errors.New("unknown chat")

// chatPeer is the peer of chat, its thread's chat for a topic, and the
// client to ask.
func (s *Store) chatPeer(chat int64) (*tg.Client, peerRecord, int64) {
	if model.IsSecretDialog(chat) {
		return nil, peerRecord{}, 0
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	real, _ := c.threadChat(chat)
	return c.api, c.peers[real], real
}

// ChatAutoTranslated implements model.ChatTranslator: a channel whose
// owner turned autotranslation on.
func (s *Store) ChatAutoTranslated(chat int64) bool {
	_, peer, _ := s.chatPeer(chat)
	return peer.Kind == "channel" && peer.Rights.AutoTranslation
}

// ChatTranslationHidden implements model.ChatTranslator, reading the full
// chat the first time.
func (s *Store) ChatTranslationHidden(ctx context.Context, chat int64) (bool, error) {
	api, peer, real := s.chatPeer(chat)
	if hidden, ok := s.chatTranslations.get(real); ok {
		return hidden, nil
	}
	if api == nil {
		return false, errNotConnected
	}
	var hidden bool
	switch peer.Kind {
	case "user":
		full, err := api.UsersGetFullUser(ctx, &tg.InputUser{UserID: peer.ID, AccessHash: peer.Hash})
		if err != nil {
			return false, err
		}
		hidden = full.FullUser.TranslationsDisabled
	case "chat":
		full, err := api.MessagesGetFullChat(ctx, peer.ID)
		if err != nil {
			return false, err
		}
		if f, ok := full.FullChat.(*tg.ChatFull); ok {
			hidden = f.TranslationsDisabled
		}
	case "channel":
		full, err := s.fullChannel(ctx, api, &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash})
		if err != nil {
			return false, err
		}
		if f, ok := full.FullChat.(*tg.ChannelFull); ok {
			hidden = f.TranslationsDisabled
		}
	default:
		return false, errUnknownPeer
	}
	s.chatTranslations.set(real, hidden)
	return hidden, nil
}

// SetChatTranslationHidden implements model.ChatTranslator.
func (s *Store) SetChatTranslationHidden(ctx context.Context, chat int64, hidden bool) error {
	api, peer, real := s.chatPeer(chat)
	if api == nil {
		return errNotConnected
	}
	if peer.ID == 0 {
		return errUnknownPeer
	}
	if _, err := api.MessagesTogglePeerTranslations(ctx, &tg.MessagesTogglePeerTranslationsRequest{Disabled: hidden, Peer: peer.input()}); err != nil {
		return err
	}
	s.chatTranslations.set(real, hidden)
	return nil
}

// TranslateMessages implements model.ChatTranslator with
// messages.translateText by the messages' ids.
func (s *Store) TranslateMessages(ctx context.Context, chat int64, ids []model.MessageID, to string, fromNews bool) ([]model.TranslatedText, error) {
	api, peer, _ := s.chatPeer(chat)
	if api == nil {
		return nil, errNotConnected
	}
	if peer.ID == 0 {
		return nil, errUnknownPeer
	}
	req := &tg.MessagesTranslateTextRequest{ToLang: to}
	req.SetPeer(peer.input())
	list := make([]int, len(ids))
	for i, id := range ids {
		list[i] = int(id)
	}
	req.SetID(list)
	if fromNews {
		req.SetRef("news")
	}
	res, err := api.MessagesTranslateText(ctx, req)
	if err != nil {
		return nil, err
	}
	out := make([]model.TranslatedText, len(ids))
	for i := range out {
		if i < len(res.Result) {
			out[i] = model.TranslatedText{Text: res.Result[i].Text, Entities: convertEntities(res.Result[i].Entities)}
		}
	}
	return out, nil
}
