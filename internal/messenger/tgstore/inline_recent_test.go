// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func TestInlineRecent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "history")
	open := func() *Store {
		s := New(nil)
		if err := s.Configure(ctx, "account", path, nil); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := open()
	bot := func(id int64, name string) *tg.User {
		u := &tg.User{ID: id, Bot: true}
		u.SetAccessHash(10 * id)
		u.SetUsername(name)
		u.SetFirstName(name)
		u.SetBotInlinePlaceholder("Search")
		return u
	}
	top := &tg.ContactsTopPeers{
		Users: []tg.UserClass{bot(8, "pics"), bot(7, "video_bot"), &tg.User{ID: 6}},
		Categories: []tg.TopPeerCategoryPeers{
			{Category: &tg.TopPeerCategoryBotsInline{}, Peers: []tg.TopPeer{
				{Peer: &tg.PeerUser{UserID: 7}, Rating: 2.5},
				{Peer: &tg.PeerUser{UserID: 8}, Rating: 2},
				{Peer: &tg.PeerUser{UserID: 6}, Rating: 1},
			}},
		},
	}
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	s.history.histories[5] = &model.History{}
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.ContactsGetTopPeersRequest:
			if !r.BotsInline || r.BotsPm || r.Correspondents || r.Limit <= 0 {
				t.Errorf("wrong categories %+v", r)
			}
			return top, nil
		case *tg.MessagesSendInlineBotResultRequest:
			if r.RandomID == 1 {
				return nil, tgerr.New(400, "CHAT_WRITE_FORBIDDEN")
			}
			return &tg.UpdateShortSentMessage{ID: 9, Date: 10}, nil
		case *tg.MessagesGetMessagesRequest:
			return nil, errors.New("offline after acceptance")
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	s.refreshInlineBots(ctx, s.history.api, 0)
	if bots := s.RecentInlineBots(); len(bots) != 2 || bots[0].Username != "video_bot" || bots[1].ID != 8 {
		t.Fatalf("top %v", bots)
	}
	send := func(random int64) error {
		choice := (model.InlineAnswer{Bot: 8, QueryID: 4}).Choose(model.InlineResult{ID: "img", Message: model.Message{Text: "image"}}, "pics")
		return s.Send(ctx, 5, model.OutgoingMessage{Inline: choice, RandomID: random})
	}
	if err := send(1); err == nil || s.RecentInlineBots()[0].ID != 7 {
		t.Fatalf("failed send affected rating: %v", err)
	}
	if err := send(2); err != nil || s.RecentInlineBots()[0].ID != 8 {
		t.Fatalf("send: %v, top %v", err, s.RecentInlineBots())
	}
	s.Close()
	s = open()
	if bots := s.RecentInlineBots(); len(bots) != 2 || bots[0].ID != 8 {
		t.Fatalf("cached %v", bots)
	}
	fail := true
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.ContactsResetTopPeerRatingRequest:
			peer := r.Peer.(*tg.InputPeerUser)
			if _, ok := r.Category.(*tg.TopPeerCategoryBotsInline); !ok || peer.UserID != 8 || peer.AccessHash != 80 {
				t.Errorf("reset %+v", r)
			}
			if fail {
				return nil, errors.New("offline")
			}
			return &tg.BoolTrue{}, nil
		case *tg.ContactsGetTopPeersRequest:
			return top, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	if err := s.RemoveRecentInlineBot(ctx, 8); err == nil || len(s.inline.recent.data.Bots) != 2 {
		t.Fatal("failed reset removed a bot")
	}
	fail = false
	if err := s.RemoveRecentInlineBot(ctx, 8); err != nil {
		t.Fatal(err)
	}
	// An old snapshot must not restore a just removed bot.
	s.refreshInlineBots(ctx, s.history.api, 0)
	if bots := s.RecentInlineBots(); len(bots) != 1 || bots[0].ID != 7 {
		t.Fatalf("after reset %v", bots)
	}
	s.Close()
	s = open()
	if bots := s.RecentInlineBots(); len(bots) != 1 || bots[0].ID != 7 {
		t.Fatalf("after restart %v", bots)
	}
}

func TestInlineRatingDisabled(t *testing.T) {
	s := New(nil)
	defer s.Close()
	s.history.peers[77] = peerRecord{Kind: "user", ID: 77, Username: "pics", InlinePlaceholder: "Search", Rights: peerRights{Bot: true}}
	s.bumpInlineBot(77, time.Now())
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) { return &tg.ContactsTopPeersDisabled{}, nil })
	// The first lookup returns the local snapshot and starts a refresh.
	if bots := s.RecentInlineBots(); len(bots) != 1 || bots[0].ID != 77 {
		t.Fatalf("local snapshot %v", bots)
	}
	s.history.wg.Wait()
	s.bumpInlineBot(77, time.Now())
	if len(s.RecentInlineBots()) != 0 {
		t.Fatal("saved ratings when the account disabled them")
	}
}
