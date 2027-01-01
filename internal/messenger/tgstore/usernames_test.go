// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"slices"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func usernamesStore(t *testing.T, answer func(bin.Encoder) (bin.Encoder, error)) (s *Store, channel int64) {
	t.Helper()
	s = testStore(t)
	me := &tg.User{ID: 1, Self: true, AccessHash: 11, FirstName: "A", Usernames: []tg.Username{{Username: "bought", Active: true}, {Username: "chosen", Editable: true, Active: true}}}
	s.publish(func() { s.me = profile(me, "") })
	s.rememberPeers([]tg.UserClass{me, &tg.User{ID: 2, Bot: true, BotCanEdit: true, AccessHash: 22, FirstName: "Bot"}},
		[]tg.ChatClass{&tg.Channel{ID: 20, AccessHash: 33, Creator: true, Broadcast: true, Title: "News"}, &tg.Channel{ID: 21, Broadcast: true, Title: "Other"}})
	s.history.mu.Lock()
	s.history.api = composerAPI(answer)
	s.history.mu.Unlock()
	return s, peerID(&tg.PeerChannel{ChannelID: 20})
}

// An account with collectible usernames has them in a list, and its own among
// them: the first is shown, and only its own is edited.
func TestOwnUsernameFromList(t *testing.T) {
	var sent []string
	s, _ := usernamesStore(t, func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.AccountUpdateUsernameRequest)
		if !ok {
			t.Fatalf("unexpected request %T", in)
		}
		sent = append(sent, r.Username)
		return &tg.User{ID: 1}, nil
	})
	if me := s.Me(); me.Username != "bought" || me.EditableUsername != "chosen" {
		t.Fatalf("shown %q, edited %q", me.Username, me.EditableUsername)
	}
	if err := s.EditProfile(t.Context(), model.ProfileEdit{FirstName: "A", Username: "chosen"}); err != nil || len(sent) != 0 {
		t.Fatalf("an edit of nothing sent %v (%v)", sent, err)
	}
	if err := s.EditProfile(t.Context(), model.ProfileEdit{FirstName: "A", Username: "another"}); err != nil || !slices.Equal(sent, []string{"another"}) {
		t.Fatalf("sent %v (%v)", sent, err)
	}
	if me := s.Me(); me.Username != "bought" || me.EditableUsername != "another" {
		t.Fatalf("after the edit: shown %q, edited %q", me.Username, me.EditableUsername)
	}
	if p := profile(&tg.User{ID: 1, Username: "plain"}, ""); p.Username != "plain" || p.EditableUsername != "plain" {
		t.Fatalf("a lone username: %+v", p)
	}
	if p := profile(&tg.User{ID: 1, Usernames: []tg.Username{{Username: "bought", Active: true}}}, ""); p.EditableUsername != "" {
		t.Fatalf("a collectible username is edited: %+v", p)
	}
}

// Each kind of chat has requests of its own for its usernames.
func TestUsernameRequests(t *testing.T) {
	var sent []bin.Encoder
	s, channel := usernamesStore(t, func(in bin.Encoder) (bin.Encoder, error) {
		if _, ok := in.(*tg.UsersGetUsersRequest); ok {
			return &tg.UserClassVector{Elems: []tg.UserClass{&tg.User{ID: 1, Self: true, FirstName: "A", Usernames: []tg.Username{{Username: "chosen", Editable: true, Active: true}, {Username: "bought"}}}}}, nil
		}
		sent = append(sent, in)
		if _, ok := in.(*tg.ChannelsToggleUsernameRequest); ok {
			return nil, tgerr.New(400, "USERNAMES_ACTIVE_TOO_MUCH")
		}
		return &tg.BoolTrue{}, nil
	})
	if err := s.ToggleChatUsername(t.Context(), 1, "bought", false); err != nil {
		t.Fatal(err)
	}
	if r, ok := sent[0].(*tg.AccountToggleUsernameRequest); !ok || r.Username != "bought" || r.Active {
		t.Fatalf("for the account: %+v", sent[0])
	}
	if got := s.Me().Username; got != "chosen" {
		t.Fatalf("the account is still shown by %q", got)
	}
	if err := s.ReorderChatUsernames(t.Context(), 2, []string{"b", "a"}); err != nil {
		t.Fatal(err)
	}
	if r, ok := sent[1].(*tg.BotsReorderUsernamesRequest); !ok || !slices.Equal(r.Order, []string{"b", "a"}) || r.Bot.(*tg.InputUser).AccessHash != 22 {
		t.Fatalf("for a bot: %+v", sent[1])
	}
	if err := s.ToggleChatUsername(t.Context(), channel, "c", true); !errors.Is(err, model.ErrUsernamesTooMany) {
		t.Fatalf("for a channel: %v", err)
	}
	if err := s.ToggleChatUsername(t.Context(), peerID(&tg.PeerChannel{ChannelID: 21}), "c", true); err == nil || len(sent) != 3 {
		t.Fatal("a channel of another's reached Telegram")
	}
}

// A name is linked without a payment, or not at all.
func TestLinkUsername(t *testing.T) {
	var result tg.FragmentAssignUsernameResultClass = &tg.FragmentAssignUsernameResultAssigned{}
	var failure error
	var peer tg.InputPeerClass
	s, channel := usernamesStore(t, func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.FragmentGetCollectibleInfoRequest:
			info := &tg.FragmentCollectibleInfo{}
			info.SetAssignedTo(&tg.PeerChannel{ChannelID: 20})
			return info, nil
		case *tg.FragmentAssignUsernameRequest:
			peer, _ = r.GetPeer()
			if r.Username != "bought" || failure != nil {
				return nil, failure
			}
			return &tg.FragmentAssignUsernameResultBox{AssignUsernameResult: result}, nil
		case *tg.UsersGetUsersRequest:
			return &tg.UserClassVector{}, nil
		}
		t.Fatalf("unexpected request %T", in)
		return nil, nil
	})
	cache := s.historyCache()
	if err := cache.Put(t.Context(), profileKey(channel), model.PeerProfile{About: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkUsername(t.Context(), "bought", 1); err != nil {
		t.Fatal(err)
	}
	if _, ok := peer.(*tg.InputPeerSelf); !ok {
		t.Fatalf("linked to %+v", peer)
	}
	if _, kept := s.CachedPeerProfile(channel); kept {
		t.Fatal("the channel the name left keeps its old profile")
	}
	result = &tg.FragmentAssignUsernameResultWallet{NftAddress: "x", Payload: []byte{1}, Amount: 5}
	if err := s.LinkUsername(t.Context(), "bought", 2); !errors.Is(err, model.ErrUsernameFee) {
		t.Fatalf("a payment asked for: %v", err)
	}
	for code, want := range map[string]error{"COLLECTIBLE_NFT_NOT_OWNED": model.ErrUsernameNotOwned, "WALLET_UNAVAILABLE": model.ErrUsernameNoWallet, "USERNAMES_ACTIVE_TOO_MUCH": model.ErrUsernamesTooMany} {
		failure = tgerr.New(400, code)
		if err := s.LinkUsername(t.Context(), "bought", channel); !errors.Is(err, want) {
			t.Errorf("%s: %v", code, err)
		}
	}
}

// The chats a name may lead to are the public ones the account owns and its
// bots.
func TestUsernameTargets(t *testing.T) {
	s, channel := usernamesStore(t, func(in bin.Encoder) (bin.Encoder, error) {
		switch in.(type) {
		case *tg.ChannelsGetAdminedPublicChannelsRequest:
			return &tg.MessagesChats{Chats: []tg.ChatClass{&tg.Channel{ID: 20, Creator: true, Broadcast: true, Title: "News", Photo: &tg.ChatPhotoEmpty{}, Usernames: []tg.Username{{Username: "news", Active: true}}}}}, nil
		case *tg.BotsGetAdminedBotsRequest:
			return &tg.UserClassVector{Elems: []tg.UserClass{&tg.User{ID: 2, Bot: true, BotCanEdit: true, FirstName: "Bot", Username: "own_bot"}, &tg.User{ID: 3, Bot: true, FirstName: "Not editable"}}}, nil
		}
		t.Fatalf("unexpected request %T", in)
		return nil, nil
	})
	got, err := s.UsernameTargets(t.Context())
	if err != nil || len(got) != 2 || got[0].Chat.ID != channel || got[0].Chat.Kind != model.KindChannel || got[0].Username != "news" ||
		got[1].Chat.ID != 2 || got[1].Chat.Kind != model.KindBot || got[1].Username != "own_bot" {
		t.Fatalf("%+v (%v)", got, err)
	}
}
