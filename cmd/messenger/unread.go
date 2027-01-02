// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/ui"
)

// unreadEvery is how often at most it is told what is unread.
const unreadEvery = time.Second

// unreadCounter tells of what is unread once it changed, whether or not a
// window draws: a browser's tab in the background does not. A nil one, as
// outside a browser and Android, does nothing.
type unreadCounter struct {
	tell func()

	mu      sync.Mutex
	waiting bool
}

// Changed has it told soon: once for the many changes a store
// tells of while it loads.
func (u *unreadCounter) Changed() {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.waiting {
		return
	}
	u.waiting = true
	time.AfterFunc(unreadEvery, func() {
		defer crash.Recover("count unread chats", nil)
		u.mu.Lock()
		u.waiting = false
		u.mu.Unlock()
		u.tell()
	})
}

// unreadChats counts the unmuted chats with unread messages of the accounts
// whose messages the settings tell of, as the folder of all chats does.
func (h *accountWindows) unreadChats() int {
	g := h.preferences.Global()
	h.mu.Lock()
	var sessions []*accountSession
	for id, s := range h.sessions {
		if g.Notify.AllAccounts || id == g.LastAccountID {
			sessions = append(sessions, s)
		}
	}
	h.mu.Unlock()
	n := 0
	for _, s := range sessions {
		n += ui.UnreadChats(s.store.Chats()) + s.store.SecretUnread()
	}
	return n
}
