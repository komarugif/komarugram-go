// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
)

// saidBy is an update with a message of user in the private chat with them.
func saidBy(user int64, id int, name string) *tg.Updates {
	u := &tg.User{ID: user, FirstName: name}
	u.SetAccessHash(user * 10)
	m := &tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: user}, Message: fmt.Sprint("m", id), Date: 1000 + id}
	m.SetFlags()
	return &tg.Updates{Users: []tg.UserClass{u}, Updates: []tg.UpdateClass{&tg.UpdateNewMessage{Message: m}}}
}

func unreadOf(chats []model.Chat, id int64) int {
	i := slices.IndexFunc(chats, func(c model.Chat) bool { return c.ID == id })
	if i < 0 {
		return -1
	}
	return chats[i].Unread
}

// The state of the updates is never kept ahead of the dialogs they changed: a
// client that ended before both were kept is told of the updates again, and
// counts none of them twice nor misses one.
func TestStateIsKeptWithTheDialogs(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	states := s.newUpdateStates()
	if err := states.SetState(ctx, 1, updates.State{Pts: 10}); err != nil {
		t.Fatal(err)
	}
	apply := func(s *Store, u *updateStates, id int) {
		t.Helper()
		if err := s.Handle(ctx, saidBy(5, id, "Anna")); err != nil {
			t.Fatal(err)
		}
		if err := u.SetPts(ctx, 1, id); err != nil {
			t.Fatal(err)
		}
		if err := u.SetChannelPts(ctx, 1, 7, id); err != nil {
			t.Fatal(err)
		}
	}
	kept := func() (pts, channel, unread int) {
		t.Helper()
		state, _, err := s.Cache().GetState(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		channel, _, err = s.Cache().GetChannelPts(ctx, 1, 7)
		if err != nil {
			t.Fatal(err)
		}
		chats, err := cachedDialogs(ctx, s.Cache())
		if err != nil {
			t.Fatal(err)
		}
		return state.Pts, channel, unreadOf(chats, 5)
	}
	// The chat's first message, which its dialog begins with, is not counted.
	apply(s, states, 11)
	if err := s.keepNow(ctx, false); err != nil {
		t.Fatal(err)
	}
	if pts, channel, unread := kept(); pts != 11 || channel != 11 || unread != 0 {
		t.Fatalf("kept pts %d, the channel's %d, %d unread; want 11, 11, 0", pts, channel, unread)
	}
	apply(s, states, 12)
	apply(s, states, 13)
	if pts, channel, unread := kept(); pts != 11 || channel != 11 || unread != 0 {
		t.Fatalf("before the dialogs are kept, pts %d, the channel's %d, %d unread are; want 11, 11, 0", pts, channel, unread)
	}
	if state, _, _ := states.GetState(ctx, 1); state.Pts != 13 {
		t.Errorf("the manager is told its pts is %d, want 13", state.Pts)
	}
	if pts, _, _ := states.GetChannelPts(ctx, 1, 7); pts != 13 {
		t.Errorf("the manager is told the channel's pts is %d, want 13", pts)
	}

	// What there is on the disk no room for waits, the states with it.
	s.Cache().SimulateFull(true)
	if err := s.keepNow(ctx, false); err == nil {
		t.Fatal("a full disk kept the dialogs")
	}
	s.Cache().SimulateFull(false)
	if pts, _, unread := kept(); pts != 11 || unread != 0 {
		t.Fatalf("on a full disk pts %d and %d unread were kept", pts, unread)
	}
	if err := s.keepNow(ctx, false); err != nil {
		t.Fatal(err)
	}
	if pts, channel, unread := kept(); pts != 13 || channel != 13 || unread != 2 {
		t.Fatalf("with room again pts %d, the channel's %d, %d unread are kept; want 13, 13, 2", pts, channel, unread)
	}
	// Told again of an update the dialogs have, they stay as they are.
	apply(s, states, 13)
	if n := unreadOf(s.Chats(), 5); n != 2 {
		t.Errorf("an update that came again made %d unread, want 2", n)
	}
}

// The peers changed are kept apart from the others, and read over them; all
// are kept anew when they are many, and when the store closes.
func TestPeersChangedAreKeptApart(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	say := func(user int64, name string) {
		t.Helper()
		if err := s.Handle(ctx, saidBy(user, int(user), name)); err != nil {
			t.Fatal(err)
		}
	}
	keep := func(whole bool) {
		t.Helper()
		if err := s.keepNow(ctx, whole); err != nil {
			t.Fatal(err)
		}
	}
	apart := func() int {
		t.Helper()
		peers, apart, err := keptPeers(ctx, s.Cache())
		if err != nil {
			t.Fatal(err)
		}
		s.history.mu.Lock()
		defer s.history.mu.Unlock()
		if len(peers) != len(s.history.peers) {
			t.Errorf("%d peers are kept of %d", len(peers), len(s.history.peers))
		}
		for id, p := range s.history.peers {
			if peers[id].Name != p.Name || peers[id].Hash != p.Hash {
				t.Errorf("peer %d is kept as %q, want %q", id, peers[id].Name, p.Name)
			}
		}
		return len(apart)
	}
	for user := int64(1); user <= newPeersMost+1; user++ {
		say(user, "Anna")
	}
	keep(false)
	if n := apart(); n != 0 {
		t.Errorf("%d peers of many new are kept apart", n)
	}
	say(3, "Bob")
	say(4, "Anna")
	keep(false)
	if n := apart(); n != 1 {
		t.Errorf("%d peers are kept apart, want the one renamed", n)
	}
	keep(false)
	if n := apart(); n != 1 {
		t.Errorf("%d peers are kept apart after nothing changed, want 1", n)
	}
	keep(true)
	if n := apart(); n != 0 {
		t.Errorf("%d peers are kept apart from all of them", n)
	}
	var whole map[int64]peerRecord
	if _, err := s.Cache().Get(ctx, historycache.PeersKey, &whole); err != nil || whole[3].Name != "Bob" {
		t.Errorf("a build of before reads %q (%v)", whole[3].Name, err)
	}
}

// What is changed of a peer outside the updates is kept too: a group left, or
// the discussion of a channel, was as before after a restart.
func TestPeersChangedOfThemselvesAreKept(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	ch := &tg.Channel{ID: 8, Title: "News", Broadcast: true, HasLink: true, Photo: &tg.ChatPhotoEmpty{}}
	s.rememberPeers(nil, []tg.ChatClass{ch})
	id := peerID(&tg.PeerChannel{ChannelID: 8})
	full := &tg.ChannelFull{ID: 8, ChatPhoto: &tg.PhotoEmpty{}}
	full.SetParticipantsCount(101)
	full.SetLinkedChatID(9)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		if _, ok := in.(*tg.ChannelsGetFullChannelRequest); !ok {
			return nil, fmt.Errorf("unexpected RPC %T", in)
		}
		return &tg.MessagesChatFull{FullChat: full, Chats: []tg.ChatClass{ch}}, nil
	})
	if err := s.keepNow(ctx, true); err != nil {
		t.Fatal(err)
	}
	was, _, err := keptPeers(ctx, s.Cache())
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []struct {
		name string
		make func() error
	}{
		{"its discussion found", func() error { return s.RefreshSendPermissions(ctx, id) }},
		{"its members counted", func() error {
			full.SetParticipantsCount(102)
			s.rememberProfileCount(id, full)
			return nil
		}},
		{"left", func() error { s.setMembership(ctx, id, true, false); return nil }},
		{"back in the news alone", func() error { s.setMembership(ctx, id, true, true); return nil }},
	} {
		if err := change.make(); err != nil {
			t.Fatal(err)
		}
		if err := s.keepNow(ctx, false); err != nil {
			t.Fatal(err)
		}
		kept, _, err := keptPeers(ctx, s.Cache())
		if err != nil {
			t.Fatal(err)
		}
		if reflect.DeepEqual(kept[id], was[id]) {
			t.Errorf("%s: nothing of it is kept", change.name)
		}
		s.history.mu.Lock()
		p := s.history.peers[id]
		s.history.mu.Unlock()
		if kept[id].Rights != p.Rights || kept[id].Metadata.Members != p.Metadata.Members {
			t.Errorf("%s: kept as %+v with %d members, want %+v with %d", change.name, kept[id].Rights, kept[id].Metadata.Members, p.Rights, p.Metadata.Members)
		}
		was = kept
	}
}

// Typing, presence and views are told of all the time, and keep nothing.
func TestTypingKeepsNothing(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for _, u := range []tg.UpdateClass{
		&tg.UpdateChannelUserTyping{ChannelID: 7, FromID: &tg.PeerUser{UserID: 5}, Action: &tg.SendMessageTypingAction{}},
		&tg.UpdateUserStatus{UserID: 5, Status: &tg.UserStatusOnline{Expires: 1}},
	} {
		if err := s.Handle(ctx, &tg.UpdateShort{Update: u}); err != nil {
			t.Fatal(err)
		}
	}
	if s.history.later.waiting.Load() {
		t.Error("the dialogs are to be kept for nothing")
	}
	if err := s.Handle(ctx, saidBy(5, 1, "Anna")); err != nil {
		t.Fatal(err)
	}
	if !s.history.later.waiting.Load() {
		t.Error("a message's chat is not to be kept")
	}
}

// What is noted of each message that comes is let go, but not while a page
// asked for before it may be on its way, however many came since.
func TestMessagesTouchedAreForgotten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newConversation()
		id := 0
		touch := func(n int) (last model.MessageKey) {
			for range n {
				id++
				last = model.MessageKey{ChatID: 1, MessageID: model.MessageID(id)}
				c.touch(last)
			}
			return last
		}
		old := touch(1)
		time.Sleep(touchedFor - time.Second)
		late := touch(1)
		time.Sleep(2 * time.Second)
		touch(20000)
		if c.touched[late] == 0 {
			t.Error("a message is forgotten two seconds after it came")
		}
		for range 3 {
			time.Sleep(touchedFor + time.Second)
			touch(1)
		}
		if c.touched[old] != 0 || c.touched[late] != 0 || len(c.touched) > 2 {
			t.Errorf("%d messages are noted long after they came", len(c.touched))
		}
	})
}
