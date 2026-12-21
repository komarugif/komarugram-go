// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
)

// clearedChat is a store whose chat Telegram has messages of, but for gone,
// which it deleted and the cache kept, cleared whole.
func clearedChat(t *testing.T, chat int64, last int, gone ...int) (*Store, []int) {
	t.Helper()
	s := testStore(t)
	ctx := context.Background()
	s.SetKeep(model.Keep{Deleted: true})
	s.history.peers[chat] = peerRecord{ID: chat, Hash: 1, Kind: "user"}
	all := idsFrom(1, last, 1)
	cacheMessages(t, s, chat, all)
	cache := s.Cache()
	if _, err := cache.AddSpan(ctx, chat, 1, last); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.MarkDeleted(ctx, chat, gone, nil); err != nil {
		t.Fatal(err)
	}
	if err := cache.Put(ctx, "peers", s.history.peers); err != nil {
		t.Fatal(err)
	}
	clearChat(t, s, chat)
	return s, slices.DeleteFunc(all, func(id int) bool { return slices.Contains(gone, id) })
}

func clearChat(t *testing.T, s *Store, chat int64) {
	t.Helper()
	var plan model.MessagesPlan
	cache, ctx := s.Cache(), context.Background()
	cleared, err := cache.PlanMessages(ctx, map[int64]bool{chat: true}, time.Time{}, &plan)
	if err != nil {
		t.Fatal(err)
	}
	size := func(string, os.FileInfo) (int64, bool) { return 0, true }
	if err := cache.RunMessages(ctx, cleared, size, nil, s.MessagesCleared, new(model.CleanupResult)); err != nil {
		t.Fatal(err)
	}
	if plan.Clear.Count == 0 {
		t.Fatal("nothing to clear")
	}
}

// Read again from Telegram, a chat cleared has the messages kept deleted in
// their places, once each, page by page to its start.
func TestClearedChatIsReadAgain(t *testing.T) {
	const chat, last = int64(5), 300
	gone := []int{3, 40, 150, 151, 280}
	s, there := clearedChat(t, chat, last, gone...)
	s.history.top[chat] = last
	s.history.api = tg.NewClient(telegram.InvokeFunc(serveIDs(there)))
	s.OpenChat(chat)
	h := waitHistory(t, s, chat)
	for h.HasOlder {
		h = pageOlder(t, s, chat)
	}
	if got := historyIDs(h); !slices.Equal(got, idsFrom(1, last, 1)) {
		t.Fatalf("%d messages: %v", len(got), got)
	}
	for _, m := range h.Messages {
		if m.Deleted != slices.Contains(gone, int(m.Key.MessageID)) {
			t.Fatalf("message %d deleted: %v", m.Key.MessageID, m.Deleted)
		}
	}
	if span, ok, _, err := s.Cache().SpanOf(context.Background(), chat, 0); err != nil || !ok || span.High < last || span.Low > 1 {
		t.Fatalf("the cache has %v whole (%v)", span, err)
	}
}

// Offline, a chat cleared shows nothing until there is a connection, not the
// messages kept, one next to another as if nothing were between them.
func TestClearedChatOffline(t *testing.T) {
	const chat = int64(5)
	s, _ := clearedChat(t, chat, 100, 10, 90)
	s.OpenChat(chat)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		h := s.History(chat)
		if got := historyIDs(h); len(got) != 0 {
			t.Fatalf("shown: %v", got)
		}
		if h.Offline && !h.LoadingOlder {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("still loading")
		}
	}
}

// Of a chat gone from Telegram since, the messages kept are all there is to
// show, and are shown.
func TestClearedChatGone(t *testing.T) {
	const chat = int64(5)
	s, _ := clearedChat(t, chat, 100, 10, 90)
	s.history.api = tg.NewClient(telegram.InvokeFunc(func(context.Context, bin.Encoder, bin.Decoder) error {
		return tgerr.New(400, "CHANNEL_PRIVATE")
	}))
	s.OpenChat(chat)
	h := waitHistory(t, s, chat)
	if got := historyIDs(h); !slices.Equal(got, []int{10, 90}) || h.HasOlder || h.Err != nil {
		t.Fatalf("shown: %v (%v)", got, h.Err)
	}
}

// A chat cleared while its new messages come as updates: the next one does not
// follow what is not there any more.
func TestClearedChatIsNotLive(t *testing.T) {
	const chat, last = int64(5), 100
	s, there := clearedChat(t, chat, last)
	ctx := context.Background()
	s.history.top[chat] = last
	s.history.api = tg.NewClient(telegram.InvokeFunc(serveIDs(there)))
	s.OpenChat(chat)
	waitHistory(t, s, chat)
	if err := s.Handle(ctx, newMessage(chat, last+1)); err != nil {
		t.Fatal(err)
	}
	if span, _, _, _ := s.Cache().SpanOf(ctx, chat, 0); span.High != last+1 {
		t.Fatalf("the newest message is not in the span %v", span)
	}
	// Without the store told, as when the message comes before it is.
	cleared, err := s.Cache().PlanMessages(ctx, nil, time.Time{}, new(model.MessagesPlan))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Cache().RunMessages(ctx, cleared, func(string, os.FileInfo) (int64, bool) { return 0, true }, nil, nil, new(model.CleanupResult)); err != nil {
		t.Fatal(err)
	}
	if err := s.Handle(ctx, newMessage(chat, last+2)); err != nil {
		t.Fatal(err)
	}
	if span, _, _, _ := s.Cache().SpanOf(ctx, chat, 0); span != (historycache.Span{}) {
		t.Fatalf("%v is told whole after it was cleared", span)
	}
}
