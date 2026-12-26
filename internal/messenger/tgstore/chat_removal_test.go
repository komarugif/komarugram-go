// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// What a chat's menu offers is what Telegram Desktop's does.
func TestRemovals(t *testing.T) {
	s := peersStore(t)
	for chat, want := range map[int64]model.ChatRemovals{
		1: {Clear: true, Delete: true}, 5: {Clear: true, Delete: true}, 6: {Clear: true, Delete: true},
		basicChat(7): {Clear: true, Delete: true}, basicChat(8): {Clear: true, Delete: true},
		superChat(10): {Clear: true, Leave: true}, superChat(11): {Leave: true}, superChat(12): {Leave: true},
		superChat(13): {Leave: true}, superChat(14): {Clear: true, Leave: true}, superChat(15): {}, 404: {},
	} {
		if got := s.Removals(chat); got != want {
			t.Errorf("chat %d: %+v, want %+v", chat, got, want)
		}
	}
}

// Clearing a private chat for both takes its messages, those kept deleted
// too, out of the list, the history and the cache, and keeps the chat;
// a page asked for before brings nothing back.
func TestClearHistory(t *testing.T) {
	s := peersStore(t)
	ctx := context.Background()
	s.SetKeep(model.Keep{Deleted: true})
	var raw []tg.MessageClass
	for id := 1; id <= 3; id++ {
		raw = append(raw, &tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: 5}, Message: fmt.Sprint("m", id), Date: 10 + id})
	}
	s.history.histories[5] = &model.History{}
	before := s.history.generation
	ms, err := s.ingest(ctx, raw, false, before)
	if err != nil {
		t.Fatal(err)
	}
	s.finishPage(5, 0, ms, false, nil, 0)
	s.history.top[5] = 3
	s.chats = []model.Chat{{ID: 5, Kind: model.KindUser, Title: "Ann", Last: model.Preview{Text: "m3", ID: 3}, Unread: 2, UnreadReactions: 1}}
	if err := s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateDeleteMessages{Messages: []int{2}}}}); err != nil {
		t.Fatal(err)
	}
	if m, ok, _ := s.Cache().Message(ctx, 5, 2); !ok || !m.Deleted {
		t.Fatal("the deleted message was not kept to begin with")
	}
	parts := 0
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.HelpGetConfigRequest:
			return &tg.Config{RevokePmInbox: true, RevokePmTimeLimit: revokeAlways, ReactionsDefault: &tg.ReactionEmpty{}}, nil
		case *tg.MessagesDeleteHistoryRequest:
			if !r.JustClear || !r.Revoke || r.MaxID != 0 {
				t.Errorf("cleared with %+v", r)
			}
			parts++
			// The history goes in two parts.
			return &tg.MessagesAffectedHistory{Offset: 2 - parts}, nil
		case *tg.MessagesGetHistoryRequest:
			return &tg.MessagesMessages{}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	plan, err := s.PlanRemoval(ctx, 5, true)
	if err != nil || !plan.ForAll || plan.OnlyForAll || plan.Kind != model.KindUser {
		t.Fatalf("plan %+v, %v", plan, err)
	}
	if err := s.RemoveChat(ctx, plan, model.RemovalChoice{ForAll: true}); err != nil {
		t.Fatal(err)
	}
	if parts != 2 {
		t.Fatalf("%d requests, want one for each part", parts)
	}
	if left := s.History(5).Messages; len(left) != 0 {
		t.Fatalf("the history still has %d messages", len(left))
	}
	for id := 1; id <= 3; id++ {
		if _, ok, _ := s.Cache().Message(ctx, 5, id); ok {
			t.Fatalf("the cache still has message %d", id)
		}
	}
	c := s.chats[0]
	if len(s.chats) != 1 || !c.Last.IsZero() || c.Unread != 0 || c.UnreadReactions != 0 {
		t.Fatalf("the list shows %+v", c)
	}
	if late, err := s.ingest(ctx, raw, false, before); err != nil || len(late) != 0 {
		t.Fatalf("a page asked for before brought back %d messages (%v)", len(late), err)
	}
}

// Deleting a chat takes it off the list: a bot's blocks the bot first when
// asked to; a group is left and its history deleted; what the account created
// may go for everyone.
func TestDeleteChat(t *testing.T) {
	for _, tc := range []struct {
		name   string
		chat   int64
		choice model.RemovalChoice
		want   []string
	}{
		{"user", 5, model.RemovalChoice{}, []string{"*tg.MessagesDeleteHistoryRequest"}},
		{"bot", 6, model.RemovalChoice{Block: true}, []string{"*tg.ContactsBlockRequest", "*tg.MessagesDeleteHistoryRequest"}},
		{"group", basicChat(7), model.RemovalChoice{}, []string{"*tg.MessagesDeleteChatUserRequest", "*tg.MessagesDeleteHistoryRequest"}},
		{"group for all", basicChat(7), model.RemovalChoice{ForAll: true}, []string{"*tg.MessagesDeleteChatRequest"}},
		{"group left before", basicChat(8), model.RemovalChoice{}, []string{"*tg.MessagesDeleteHistoryRequest"}},
		{"channel", superChat(14), model.RemovalChoice{}, []string{"*tg.ChannelsLeaveChannelRequest"}},
		{"channel for all", superChat(14), model.RemovalChoice{ForAll: true}, []string{"*tg.ChannelsDeleteChannelRequest"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := peersStore(t)
			s.chats = []model.Chat{{ID: tc.chat, Title: "Chat"}, {ID: 77, Title: "Other"}}
			var mu sync.Mutex
			var changes []string
			s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
				switch in.(type) {
				case *tg.HelpGetConfigRequest:
					return &tg.Config{RevokePmInbox: true, RevokePmTimeLimit: revokeAlways, ReactionsDefault: &tg.ReactionEmpty{}}, nil
				case *tg.MessagesGetFullChatRequest:
					return &tg.MessagesChatFull{FullChat: &tg.ChatFull{ID: 7, Participants: &tg.ChatParticipants{ChatID: 7}}}, nil
				case *tg.ChannelsGetFullChannelRequest:
					return &tg.MessagesChatFull{FullChat: &tg.ChannelFull{ID: 14, ChatPhoto: &tg.PhotoEmpty{}}}, nil
				case *tg.MessagesGetFutureChatCreatorAfterLeaveRequest:
					return &tg.User{ID: 5, FirstName: "Ann"}, nil
				}
				mu.Lock()
				changes = append(changes, reflect.TypeOf(in).String())
				mu.Unlock()
				switch r := in.(type) {
				case *tg.MessagesDeleteHistoryRequest:
					if r.JustClear || r.Revoke {
						t.Errorf("deleted with %+v", r)
					}
					return &tg.MessagesAffectedHistory{}, nil
				case *tg.ContactsBlockRequest, *tg.MessagesDeleteChatRequest:
					return &tg.BoolTrue{}, nil
				}
				return &tg.Updates{}, nil
			})
			plan, err := s.PlanRemoval(t.Context(), tc.chat, false)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.RemoveChat(t.Context(), plan, tc.choice); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(changes, tc.want) {
				t.Fatalf("asked %q, want %q", changes, tc.want)
			}
			if len(s.chats) != 1 || s.chats[0].ID != 77 {
				t.Fatalf("the list has %+v", s.chats)
			}
		})
	}
}

// A supergroup's history cleared on another device goes here as well.
func TestHistoryClearedElsewhere(t *testing.T) {
	s := peersStore(t)
	ctx := context.Background()
	chat := superChat(10)
	peer := &tg.PeerChannel{ChannelID: 10}
	if _, err := s.ingest(ctx, []tg.MessageClass{&tg.Message{ID: 4, PeerID: peer, Date: 1}, &tg.Message{ID: 5, PeerID: peer, Date: 2}}, false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateChannelAvailableMessages{ChannelID: 10, AvailableMinID: 4}}}); err != nil {
		t.Fatal(err)
	}
	_, gone, _ := s.Cache().Message(ctx, chat, 4)
	_, left, _ := s.Cache().Message(ctx, chat, 5)
	if gone || !left {
		t.Fatalf("message 4 kept: %v, message 5 kept: %v", gone, left)
	}
}
