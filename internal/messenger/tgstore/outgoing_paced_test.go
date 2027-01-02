// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// pacedStore has a message to forward in chat 5, and the chats 11 to 14 to
// forward it to. answer tells what Telegram says to request n, from 1.
func pacedStore(t *testing.T, answer func(n int, chat int64) error) (s *Store, asked func() (chats []int64, at []time.Time)) {
	t.Helper()
	s = testStore(t)
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Name: "Friend"}
	for chat := int64(11); chat <= 14; chat++ {
		s.history.peers[chat] = peerRecord{Kind: "user", ID: chat}
	}
	s.history.histories[5] = &model.History{Messages: []model.Message{{Key: model.MessageKey{AccountID: "a", ChatID: 5, MessageID: 10}, Text: "forward me", SenderName: "Friend"}}}
	var mu sync.Mutex
	var chats []int64
	var times []time.Time
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		var peer tg.InputPeerClass
		switch r := in.(type) {
		case *tg.MessagesForwardMessagesRequest:
			peer = r.ToPeer
		case *tg.MessagesSendMessageRequest:
			peer = r.Peer
		case *tg.MessagesSendMediaRequest:
			story, ok := r.Media.(*tg.InputMediaStory)
			if !ok || story.ID != 3 || r.Message != "" || story.Peer.(*tg.InputPeerUser).UserID != 5 {
				return nil, fmt.Errorf("not the story: %+v", r)
			}
			peer = r.Peer
		default:
			return nil, fmt.Errorf("unexpected %T", in)
		}
		chat := peer.(*tg.InputPeerUser).UserID
		mu.Lock()
		chats, times = append(chats, chat), append(times, time.Now())
		n := len(chats)
		mu.Unlock()
		if err := answer(n, chat); err != nil {
			return nil, err
		}
		return &tg.Updates{}, nil
	})
	return s, func() ([]int64, []time.Time) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(chats), slices.Clone(times)
	}
}

func forwardToAll(t *testing.T, s *Store) {
	t.Helper()
	for chat := int64(11); chat <= 14; chat++ {
		if err := s.ForwardMessagesWithOptions(context.Background(), 5, []model.MessageID{10}, chat, model.ForwardOptions{Paced: true}); err != nil {
			t.Fatal(err)
		}
	}
}

func apart(t *testing.T, at []time.Time, least time.Duration) {
	t.Helper()
	for i := 1; i < len(at); i++ {
		if d := at[i].Sub(at[i-1]); d < least {
			t.Fatalf("request %d came %v after the one before, want %v", i+1, d, least)
		}
	}
}

// A forward to several chats goes to one after another, with a pause; what
// is written meanwhile does not wait for them.
func TestPacedForwards(t *testing.T) {
	s, asked := pacedStore(t, func(int, int64) error { return nil })
	forwardToAll(t, s)
	if err := s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 1, Text: "written meanwhile"}); err != nil {
		t.Fatal(err)
	}
	if chats, _ := asked(); slices.Contains(chats, 14) {
		t.Fatal("a message waited for all the forwards", chats)
	}
	waitOutgoing(t, s, 0)
	chats, at := asked()
	i := slices.Index(chats, 5)
	chats, at = slices.Delete(chats, i, i+1), slices.Delete(at, i, i+1)
	if !slices.Equal(chats, []int64{11, 12, 13, 14}) {
		t.Fatal(chats)
	}
	apart(t, at, outgoingPace)
}

// The wait Telegram asks for at one chat is for them all.
func TestPacedForwardsFloodWait(t *testing.T) {
	s, asked := pacedStore(t, func(n int, _ int64) error {
		if n == 2 {
			return tgerr.New(420, "FLOOD_WAIT_1")
		}
		return nil
	})
	forwardToAll(t, s)
	waitOutgoing(t, s, 0)
	chats, at := asked()
	if !slices.Equal(chats, []int64{11, 12, 12, 13, 14}) {
		t.Fatal(chats)
	}
	if d := at[2].Sub(at[1]); d < time.Second {
		t.Fatalf("asked again after %v", d)
	}
}

// An account restricted for spam does not ask for the other chats too: the
// messages stay, failed, for the user to send or take back.
func TestPacedForwardsPeerFlood(t *testing.T) {
	// Only what is queued by then is ended, and a slow machine may still be
	// queueing the last of them.
	queued := make(chan struct{})
	s, asked := pacedStore(t, func(n int, _ int64) error {
		if n == 2 {
			<-queued
			return tgerr.New(400, "PEER_FLOOD")
		}
		return nil
	})
	for chat := int64(11); chat <= 14; chat++ {
		s.history.histories[chat] = &model.History{}
	}
	forwardToAll(t, s)
	close(queued)
	waitOutgoing(t, s, 3)
	deadline := time.Now().Add(10 * time.Second)
	for chat := int64(12); chat <= 14; chat++ {
		for {
			if ms := s.History(chat).Messages; len(ms) == 1 && ms[0].SendError != "" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("not failed", chat)
			}
			time.Sleep(time.Millisecond)
		}
	}
	time.Sleep(3 * outgoingPace)
	if chats, _ := asked(); !slices.Equal(chats, []int64{11, 12}) {
		t.Fatal("asked on", chats)
	}
}

func TestPacedStories(t *testing.T) {
	s, asked := pacedStore(t, func(int, int64) error { return nil })
	story := model.Message{Key: model.MessageKey{ChatID: 5, MessageID: model.StoryMessage(3)}, Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: "photo"}, Text: "caption", SenderName: "Friend"}
	for i, chat := range []int64{11, 12} {
		s.history.histories[chat] = &model.History{}
		if err := s.QueueMessage(context.Background(), chat, model.OutgoingMessage{RandomID: int64(i + 1), Story: &story, Paced: true}); err != nil {
			t.Fatal(err)
		}
	}
	if ms := s.History(12).Messages; len(ms) != 1 || ms[0].StoryOf == nil || ms[0].StoryOf.ID != 3 || ms[0].StoryOf.From != "Friend" || ms[0].Media == nil {
		t.Fatalf("the story on its way: %+v", ms)
	}
	waitOutgoing(t, s, 0)
	chats, at := asked()
	if !slices.Equal(chats, []int64{11, 12}) {
		t.Fatal(chats)
	}
	apart(t, at, outgoingPace)
}

// On its way too, what the account wrote in Saved Messages is no forward.
func TestForwardFromSavedOnItsWay(t *testing.T) {
	s := testStore(t)
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Name: "Me", Rights: peerRights{Self: true}}
	s.history.peers[11] = peerRecord{Kind: "user", ID: 11}
	key := func(id model.MessageID) model.MessageKey {
		return model.MessageKey{AccountID: "a", ChatID: 5, MessageID: id}
	}
	s.history.histories[5] = &model.History{Messages: []model.Message{
		{Key: key(10), Text: "a note", Date: time.Unix(100, 0)},
		{Key: key(12), Text: "kept", Date: time.Unix(200, 0), ForwardFromID: 7, ForwardName: "Bob", ForwardDate: time.Unix(50, 0)},
	}}
	s.history.histories[11] = &model.History{}
	if err := s.ForwardMessages(context.Background(), 5, []model.MessageID{10, 12}, 11); err != nil {
		t.Fatal(err)
	}
	ms := s.History(11).Messages
	if len(ms) != 2 || ms[0].ForwardName != "" || !ms[0].ForwardDate.IsZero() || ms[1].ForwardName != "Bob" || ms[1].ForwardDate.IsZero() {
		t.Fatalf("on their way: %+v", ms)
	}
}
