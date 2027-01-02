// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"testing"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestDeleteMessagesUpToTopic(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	peer := &tg.PeerChannel{ChannelID: 10}
	chat := peerID(peer)
	message := func(id, topic int) *tg.Message {
		m := &tg.Message{ID: id, PeerID: peer, Message: "example", Date: id}
		if topic != 1 {
			m.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: topic}
		}
		return m
	}
	raw := []tg.MessageClass{message(9, 5), message(10, 6), message(11, 1), message(12, 5), message(13, 5)}
	page, err := s.ingest(ctx, raw, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	c := s.history
	// 9 is only on disk. 12 is also in a thread and in a lookup.
	c.histories[chat] = &model.History{Messages: append([]model.Message(nil), page[1:]...)}
	thread := c.topicChat(chat, model.Topic{ID: 5})
	c.histories[thread.ID] = &model.History{Messages: []model.Message{page[3], page[4]}, Counted: true, Count: 2}
	c.lookups = map[model.MessageKey]*lookup{page[3].Key: {msg: page[3], state: model.LookupFound}}
	c.pinned = map[int64]*pinned{chat: {IDs: []model.MessageID{10, 12, 13}}}
	remove := func(topic, limit int) {
		t.Helper()
		u := &tg.UpdateDeleteMessagesUpTo{Peer: peer, MaxID: limit}
		u.SetTopMsgID(topic)
		if err := s.Handle(ctx, &tg.UpdateShort{Update: u}); err != nil {
			t.Fatal(err)
		}
	}
	remove(5, 12)
	remove(5, 8)
	if got := s.History(chat).Messages; len(got) != 3 || got[0].Key.MessageID != 10 || got[1].Key.MessageID != 11 || got[2].Key.MessageID != 13 {
		t.Fatalf("history: %v", got)
	}
	if h := s.History(thread.ID); len(h.Messages) != 1 || h.Messages[0].Key.MessageID != 13 || h.Count != 1 {
		t.Fatalf("thread: %+v", h)
	}
	if c.lookups[page[3].Key].state != model.LookupGone || len(c.pinned[chat].IDs) != 2 {
		t.Fatal("lookup or pin survived")
	}
	for id, want := range map[int]bool{9: false, 10: true, 11: true, 12: false, 13: true} {
		if _, ok, err := s.Cache().Message(ctx, chat, id); err != nil || ok != want {
			t.Errorf("cached %d: %v, %v", id, ok, err)
		}
	}
	remove(1, 11)
	late, err := s.ingest(ctx, []tg.MessageClass{message(7, 5), message(11, 1), message(10, 6), message(13, 5)}, false, ^uint64(0))
	if err != nil || len(late) != 2 || late[0].Key.MessageID != 10 || late[1].Key.MessageID != 13 {
		t.Fatalf("late page: %+v %v", late, err)
	}
}

func TestDeleteMessagesUpToKeep(t *testing.T) {
	s := testStore(t)
	s.SetKeep(model.Keep{Deleted: true})
	ctx := t.Context()
	peer := &tg.PeerUser{UserID: 5}
	var raw []tg.MessageClass
	for i := 1; i <= 260; i++ {
		raw = append(raw, &tg.Message{PeerID: peer, ID: i, Date: i, Message: "kept"})
	}
	page, err := s.ingest(ctx, raw, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.history.histories[5] = &model.History{Messages: page[257:]}
	if err := s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateDeleteMessagesUpTo{Peer: peer, MaxID: 259}}); err != nil {
		t.Fatal(err)
	}
	if got := s.History(5).Messages; len(got) != 3 || !got[0].Deleted || !got[1].Deleted || got[2].Deleted {
		t.Fatalf("history: %v", got)
	}
	for _, id := range []int{1, 256, 257, 259, 260} {
		if m, ok, err := s.Cache().Message(ctx, 5, id); err != nil || !ok || m.Deleted != (id <= 259) || m.Text != "kept" {
			t.Fatalf("cache %d: %+v, %v", id, m, err)
		}
	}
}

func TestDeleteMessagesUpToDialog(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	peer := &tg.PeerUser{UserID: 5}
	// Incoming messages increment the counter of an existing dialog.
	s.chats = []model.Chat{{ID: 5, Kind: model.KindUser}}
	for _, p := range []tg.PeerClass{peer, &tg.PeerChannel{ChannelID: 10}} {
		m := &tg.Message{PeerID: p, ID: 42, Date: 100, Message: "newest"}
		if err := s.applyMessageUpdates(ctx, []tg.MessageClass{m}, true); err != nil {
			t.Fatal(err)
		}
	}
	if ch := chatPreview(t, s, 5); ch.Unread != 1 || ch.Last.ID != 42 {
		t.Fatalf("expected one unread message before deletion: %+v", ch)
	}
	for _, limit := range []int{41, 42, 42} {
		if err := s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateDeleteMessagesUpTo{Peer: peer, MaxID: limit}}); err != nil {
			t.Fatal(err)
		}
		ch := chatPreview(t, s, 5)
		if limit == 41 && (ch.Last.Text != "newest" || ch.Unread != 1) {
			t.Fatalf("new message lost: %+v", ch)
		}
		if limit == 42 && (!ch.Last.IsZero() || ch.Unread != 0 || ch.ReadInbox != 42) {
			t.Fatalf("stale preview or counter: %+v", ch)
		}
		if chatPreview(t, s, superChat(10)).Last.Text != "newest" {
			t.Fatal("unrelated dialog changed")
		}
	}
}
