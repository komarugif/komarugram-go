// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// TestRecentChatsKept checks that the search history outlives the store,
// in the account's cache.
func TestRecentChatsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h")
	s := New(nil)
	if err := s.Configure(context.Background(), "a", path, nil); err != nil {
		t.Fatal(err)
	}
	s.BumpRecentChat(model.Chat{ID: 1, Title: "one"})
	s.BumpRecentChat(model.Chat{ID: 2, Title: "two", Unread: 4})
	s.BumpRecentChat(model.Chat{ID: 3, Title: "three"})
	s.RemoveRecentChat(1)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again := New(nil)
	if err := again.Configure(context.Background(), "a", path, nil); err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	got := again.RecentChats()
	if len(got) != 2 || got[0].ID != 3 || got[1].ID != 2 || got[1].Unread != 0 {
		t.Fatalf("history after reopening: %+v", got)
	}
	again.ClearRecentChats()
	if len(again.RecentChats()) != 0 {
		t.Error("the history was not cleared")
	}
}

// A chat in the search history that has no dialog gets no updates of its
// status, so the history shows what the store heard of it since, from its
// profile or a history; one with a dialog is as the chat list has it.
func TestRecentChatsShowTheCurrentStatus(t *testing.T) {
	s := New(nil)
	s.BumpRecentChat(model.Chat{ID: 5, Kind: model.KindUser, Title: "Svatosh", Badges: model.Badges{User: 5, EmojiStatus: 7}})
	s.BumpRecentChat(model.Chat{ID: 6, Kind: model.KindUser, Title: "Unknown", Badges: model.Badges{User: 6, EmojiStatus: 9}})
	if got := s.RecentChats(); got[0].Badges.EmojiStatus != 9 || got[1].Badges.EmojiStatus != 7 {
		t.Fatalf("a peer not heard of changed: %+v", got)
	}
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, AccessHash: 1, FirstName: "Svatosh",
		EmojiStatus: &tg.EmojiStatus{DocumentID: 42}}}, nil)
	got := s.RecentChats()
	if got[1].ID != 5 || got[1].Badges.EmojiStatus != 42 {
		t.Fatalf("the status is %d, want the one heard of since, 42", got[1].Badges.EmojiStatus)
	}
	if got[0].Badges.EmojiStatus != 9 {
		t.Fatalf("another peer's status changed to %d", got[0].Badges.EmojiStatus)
	}
	if b, ok := s.PeerBadges(5); !ok || b.EmojiStatus != 42 {
		t.Fatalf("PeerBadges %+v %v", b, ok)
	}
	if _, ok := s.PeerBadges(6); ok {
		t.Fatal("badges of a peer not known")
	}
}

func TestSearchShowsCurrentChannel(t *testing.T) {
	for _, dialog := range []string{"none", "main", "archive"} {
		s := testStore(t)
		ch := &tg.Channel{ID: 8, AccessHash: 7, Broadcast: true, Title: "Original", Photo: &tg.ChatPhoto{PhotoID: 1, DCID: 2}}
		ch.SetParticipantsCount(10)
		s.rememberPeers(nil, []tg.ChatClass{ch})
		id := peerID(&tg.PeerChannel{ChannelID: 8})
		old := s.chatFor(id, nil)
		if dialog != "none" {
			d := old
			d.Archived = dialog == "archive"
			s.chats = []model.Chat{d}
		}
		s.BumpRecentChat(old)
		s.search.results = model.SearchResults{Chats: []model.Chat{old}, Messages: []model.FoundMessage{{Chat: old}}}
		photo, ok := s.Avatar(id)
		if !ok {
			t.Fatal("original avatar missing")
		}
		ch.Title = "Renamed"
		ch.Photo = &tg.ChatPhoto{PhotoID: 2, DCID: 2}
		ch.SetParticipantsCount(27)
		s.rememberPeers(nil, []tg.ChatClass{ch})
		ch.Flags.Unset(17) // participants_count is optional.
		ch.ParticipantsCount = 0
		s.rememberPeers(nil, []tg.ChatClass{ch})
		if dialog == "main" {
			found := s.namedChats(model.SearchQuery{Text: "renamed", Section: model.SearchChannels})
			if len(found) != 1 || found[0].ID != id {
				t.Fatalf("local search by the new name: %v", found)
			}
		}
		now := s.SearchResults()
		for _, c := range []model.Chat{s.RecentChats()[0], now.Chats[0], now.Messages[0].Chat} {
			if c.Members != 27 || c.Title != "Renamed" {
				t.Fatalf("dialog=%v: got %q, %d subscribers", dialog, c.Title, c.Members)
			}
		}
		next, ok := s.Avatar(id)
		if !ok || next.Media.ID == photo.Media.ID {
			t.Fatal("search avatar still points to the previous photo")
		}
		ch.SetParticipantsCount(0)
		s.rememberPeers(nil, []tg.ChatClass{ch})
		if s.RecentChats()[0].Members != 0 || s.SearchResults().Chats[0].Members != 0 {
			t.Fatal("explicit zero count lost")
		}
	}
}
