// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"testing"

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
