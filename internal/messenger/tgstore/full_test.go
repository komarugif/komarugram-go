// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"testing"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func hasMessage(h model.History, id int) bool {
	for _, m := range h.Messages {
		if int(m.Key.MessageID) == id {
			return true
		}
	}
	return false
}

// A message that comes while the disk is full shows, and is not kept: the
// next one, kept once there is room, does not join the span over it, and
// the state of the updates stays before it, for Telegram to tell of it
// again.
func TestFullDiskShowsNewMessages(t *testing.T) {
	s := testStore(t)
	chat := int64(5)
	ctx := context.Background()
	all := idsFrom(1, 100, 1)
	s.history.peers[chat] = peerRecord{ID: 5, Hash: 1, Kind: "user"}
	s.history.top[chat] = 100
	s.history.api = tg.NewClient(telegram.InvokeFunc(serveIDs(all)))
	cache := s.history.cache
	storage := s.newUpdateStates()
	if err := storage.SetState(ctx, 1, updates.State{Pts: 10}); err != nil {
		t.Fatal(err)
	}
	s.OpenChat(chat)
	waitHistory(t, s, chat)

	cache.SimulateFull(true)
	if err := s.Handle(ctx, newMessage(chat, 101)); err != nil {
		t.Fatal("the update failed:", err)
	}
	if !hasMessage(s.History(chat), 101) {
		t.Fatal("the message does not show")
	}
	if err := storage.SetPts(ctx, 1, 11); err != nil {
		t.Fatal(err)
	}
	cache.SimulateFull(false)
	if err := s.Handle(ctx, newMessage(chat, 102)); err != nil {
		t.Fatal(err)
	}
	if err := storage.SetPts(ctx, 1, 12); err != nil {
		t.Fatal(err)
	}
	if !hasMessage(s.History(chat), 101) || !hasMessage(s.History(chat), 102) {
		t.Fatal("the messages do not show")
	}
	span, ok, _, err := cache.SpanOf(ctx, chat, 0)
	if err != nil || !ok || span.High != 100 {
		t.Fatalf("the span runs to %d over a message the cache lacks (%v)", span.High, err)
	}
	if err := s.keepNow(ctx, false); err != nil {
		t.Fatal(err)
	}
	if state, ok, err := cache.GetState(ctx, 1); err != nil || !ok || state.Pts != 10 {
		t.Fatalf("the state kept went past what was missed: %+v %v", state, err)
	}
	// The manager of the next connection starts there, and keeps on.
	s.Updates()
	if err := s.history.later.states.Load().SetPts(ctx, 1, 12); err != nil {
		t.Fatal(err)
	}
	if err := s.keepNow(ctx, false); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := cache.GetState(ctx, 1); state.Pts != 12 {
		t.Fatal("the state is held for good")
	}
}

// A page of history that comes while the disk is full shows, apart from
// what the cache has of the chat with a hole before it, and once there is
// room the chat is read anew.
func TestFullDiskShowsHistory(t *testing.T) {
	s := testStore(t)
	chat := int64(5)
	ctx := context.Background()
	s.history.peers[chat] = peerRecord{ID: 5, Hash: 1, Kind: "user"}
	s.history.top[chat] = 500
	cache := s.history.cache
	var old []model.Message
	for id := 1; id <= 20; id++ {
		old = append(old, model.Message{Key: model.MessageKey{AccountID: "a", ChatID: chat, MessageID: model.MessageID(id)}, Text: "old"})
	}
	if err := cache.SaveMessages(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.AddSpan(ctx, chat, 1, 20); err != nil {
		t.Fatal(err)
	}
	s.history.api = tg.NewClient(telegram.InvokeFunc(serveIDs(idsFrom(1, 500, 1))))
	cache.SimulateFull(true)
	s.OpenChat(chat)
	h := waitHistory(t, s, chat)
	if h.Err != nil || !hasMessage(h, 500) || !hasMessage(h, 421) {
		t.Fatalf("the page does not show: %d messages, %v", len(h.Messages), h.Err)
	}
	if hasMessage(h, 20) {
		t.Fatal("old messages stand next to the page over a hole")
	}
	h = pageOlder(t, s, chat)
	if h.Err != nil || !hasMessage(h, 420) {
		t.Fatal("the page before does not show", h.Err)
	}
	cache.SimulateFull(false)
	if span, _, _, err := cache.SpanOf(ctx, chat, 0); err != nil || span.High != 20 {
		t.Fatal("the cache vouches for what it lacks", span, err)
	}
	s.Reload(chat)
	h = waitHistory(t, s, chat)
	if span, _, _, err := cache.SpanOf(ctx, chat, 0); err != nil || span.High < 500 {
		t.Fatal("the page is not kept though there is room", span, h.Err, err)
	}
}

// A message to be kept once Telegram deletes it is not lost for want of the
// room to mark it: it leaves the history, stays in the cache, and is marked
// when Telegram tells of it again.
func TestFullDiskKeepsDeleted(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, FirstName: "Ann"}}, nil)
	s.SetKeep(model.Keep{Deleted: true})
	s.history.histories[5] = &model.History{}
	if err := s.Handle(ctx, newMessage(5, 10)); err != nil {
		t.Fatal(err)
	}
	gone := &tg.UpdateShort{Update: &tg.UpdateDeleteMessages{Messages: []int{10}}}
	cache := s.history.cache
	cache.SimulateFull(true)
	if err := s.Handle(ctx, gone); err != nil {
		t.Fatal(err)
	}
	if hasMessage(s.History(5), 10) {
		t.Fatal("the deleted message shows as it was")
	}
	cache.SimulateFull(false)
	if m, ok, err := cache.Message(ctx, 5, 10); err != nil || !ok || m.Deleted || m.Text != "new" {
		t.Fatalf("the cache has %+v, %v", m, err)
	}
	if err := s.Handle(ctx, gone); err != nil {
		t.Fatal(err)
	}
	if m, ok, err := cache.Message(ctx, 5, 10); err != nil || !ok || !m.Deleted {
		t.Fatalf("not marked when told again: %+v, %v", m, err)
	}
}
