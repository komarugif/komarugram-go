// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
)

// Read through a second opening so a test covers the final flush too.
func journalStore(t *testing.T, on bool) (*Store, *atomic.Int64, func() []model.JournalEvent) {
	t.Helper()
	var unix atomic.Int64
	unix.Store(10000000)
	path := filepath.Join(t.TempDir(), "history")
	s := New(nil)
	s.journal.clock = func() time.Time { return time.Unix(unix.Load(), 0) }
	if err := s.Configure(context.Background(), "a", path, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.SetJournal(on, 30)
	return s, &unix, func() []model.JournalEvent {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		cache, err := historycache.Open(path, "a", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer cache.Close()
		events, err := cache.Journal(context.Background(), model.JournalQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
}

func TestJournalSessions(t *testing.T) {
	s, clock, read := journalStore(t, true)
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 1, Contact: true, Self: true}, &tg.User{ID: 2, Contact: true, Bot: true}, &tg.User{ID: 3}, &tg.User{ID: 4, Contact: true}, &tg.User{ID: 5, Contact: true}}, nil)
	status := func(id int64, st tg.UserStatusClass) {
		if err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateUserStatus{UserID: id, Status: st}}}); err != nil {
			t.Fatal(err)
		}
	}
	start := int(clock.Load())
	for id := int64(1); id <= 5; id++ {
		status(id, &tg.UserStatusOnline{Expires: start + 60})
	}
	clock.Add(10)
	status(4, &tg.UserStatusOnline{Expires: start + 120})
	status(5, &tg.UserStatusRecently{})
	clock.Add(12)
	status(4, &tg.UserStatusOffline{WasOnline: start + 22})
	status(4, &tg.UserStatusOffline{WasOnline: start + 22})
	clock.Add(70)
	status(4, &tg.UserStatusOffline{WasOnline: start + 90})
	status(4, &tg.UserStatusLastMonth{})
	events := read()
	if len(events) != 3 || events[0].At.Unix() != int64(start+90) {
		t.Fatalf("events %+v", events)
	}
	for _, e := range events[1:] {
		until := map[int64]int{4: start + 22, 5: start + 60}[e.ChatID]
		if int(e.Until.Unix()) != until || int(e.At.Unix()) != start {
			t.Fatal(e)
		}
	}
}

func TestJournalMention(t *testing.T) {
	for _, on := range []bool{false, true} {
		s, clock, read := journalStore(t, on)
		m := &tg.Message{ID: 5, Date: int(clock.Load()) - 3600, PeerID: &tg.PeerUser{UserID: 5}, MediaUnread: true, Mentioned: true, Message: "mention"}
		for range 2 {
			if err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewMessage{Message: m}}}); err != nil {
				t.Fatal(err)
			}
		}
		events := read()
		if !on && len(events) != 0 {
			t.Fatal(events)
		}
		n := 0
		for _, e := range events {
			if e.Kind == model.JournalMention {
				n++
				if e.At.Unix() != int64(m.Date) || e.Message.Text != m.Message {
					t.Fatal(e)
				}
			}
		}
		if on && n != 1 {
			t.Fatal(events)
		}
	}
}

func TestJournalDialogs(t *testing.T) {
	s, _, read := journalStore(t, true)
	d := newDialogServer(3)
	s.history.api = tg.NewClient(telegram.InvokeFunc(d.invoke))
	d.load(t, s)
	d.mu.Lock()
	d.chats[1050] = &fakeDialog{date: 120000, top: 15}
	d.mu.Unlock()
	d.load(t, s)
	// A folder change and an archive move leave the same dialogs.
	if err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateFolderPeers{FolderPeers: []tg.FolderPeer{{Peer: &tg.PeerUser{UserID: 1000}, FolderID: 1}}},
		&tg.UpdateDialogFilters{},
	}}); err != nil {
		t.Fatal(err)
	}
	s.checkMissing(context.Background(), map[int64]model.Chat{1001: {ID: 1001}})
	s.setMembership(context.Background(), 1001, true, false)
	if err := s.chatDeleted(context.Background(), 1001); err != nil {
		t.Fatal(err)
	}
	if err := s.historyCleared(context.Background(), 1002, 10); err != nil {
		t.Fatal(err)
	}
	got := read()
	if len(got) != 3 || got[0].Kind != model.JournalChatCleared || got[1].Kind != model.JournalChatDeleted || got[2].ChatID != 1050 {
		t.Fatalf("%+v", got)
	}
}
