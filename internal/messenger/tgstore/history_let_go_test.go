// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// The chats opened one after another each kept their history for as long as
// the client ran.
func TestChatsLeftLetGoOfTheirHistories(t *testing.T) {
	s := New(nil)
	c := s.history
	const each = historyWindow / 2
	kept := int64(keptMessages / each)
	loaded := func(chat int64) bool { return c.histories[chat] != nil }
	show := func(chat int64) {
		if c.histories[chat] == nil {
			c.histories[chat] = &model.History{Messages: make([]model.Message, each)}
		}
		s.WatchChat("window", chat)
	}
	check := func(what string, want func(chat int64) bool) {
		t.Helper()
		for chat := int64(1); chat <= 30; chat++ {
			if loaded(chat) != want(chat) {
				t.Errorf("%s: chat %d is loaded: %t, want %t", what, chat, loaded(chat), want(chat))
			}
		}
	}
	show(1)
	c.histories[1].Messages[each-1].Sending = true
	show(2)
	c.histories[2].LoadingOlder = true
	for chat := int64(3); chat <= 30; chat++ {
		show(chat)
		show(chat) // A frame more of the same chat.
	}
	check("opened", func(chat int64) bool { return chat <= 2 || chat >= 30-kept })
	if want := int(2 + kept + 1); len(c.recent) != want {
		t.Errorf("%d chats noted, want the %d loaded", len(c.recent), want)
	}
	// Going back to the oldest kept keeps it over those shown after it.
	back := 30 - kept
	show(back)
	show(31)
	check("back", func(chat int64) bool { return chat <= 2 || chat >= back && chat != back+1 })
	// Nothing on its way any more, it goes with the rest; the chat on screen
	// stays, and one with a message not sent.
	c.histories[2].LoadingOlder = false
	epoch := c.epochs[30]
	s.ReleaseHistories()
	check("released", func(chat int64) bool { return chat == 1 })
	if !loaded(31) {
		t.Error("released: the chat on screen has no history")
	}
	if c.epochs[30] == epoch {
		t.Error("a page asked for before would be put into the history let go")
	}
}

// Told that messages are drawn another way, the store forgets where its chats
// were left, and has them read again; told the same again, it keeps them.
func TestKeepLayoutsOpensTheChatsAnew(t *testing.T) {
	s := New(nil)
	if _, ok := s.KeepLayouts(true); ok {
		t.Fatal("took the layout before its cache was open")
	}
	if err := s.Configure(context.Background(), "a", filepath.Join(t.TempDir(), "h.db"), nil); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := s.history
	leave := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for chat := int64(1); chat <= 2; chat++ {
			c.views[chat] = model.Viewport{AccountID: "a", ChatID: chat, AnchorMessageID: 5, UpdatedAt: time.Now()}
			c.histories[chat] = &model.History{Messages: make([]model.Message, 3), HasNewer: true}
		}
		// Not in the cache: read again, it would be gone.
		c.histories[2].Messages[2].Sending = true
	}
	leave()
	if changed, ok := s.KeepLayouts(false); changed || !ok {
		t.Fatalf("bubbles, as before: changed %v, %v", changed, ok)
	}
	if _, ok := s.Viewport(1); !ok || c.histories[1] == nil {
		t.Fatal("the chat was forgotten with nothing changed")
	}
	if changed, ok := s.KeepLayouts(true); !changed || !ok {
		t.Fatalf("plain: changed %v, %v", changed, ok)
	}
	for chat := int64(1); chat <= 2; chat++ {
		if v, ok := s.Viewport(chat); ok {
			t.Errorf("chat %d is still left at %+v", chat, v)
		}
	}
	if c.histories[1] != nil || c.histories[2] == nil {
		t.Errorf("histories loaded: of the chat left %v, of one with a message on its way %v", c.histories[1] != nil, c.histories[2] != nil)
	}
	leave()
	if changed, ok := s.KeepLayouts(true); changed || !ok {
		t.Fatalf("plain again: changed %v, %v", changed, ok)
	}
	if _, ok := s.Viewport(1); !ok {
		t.Error("the chat was forgotten with the layout the same")
	}
}
