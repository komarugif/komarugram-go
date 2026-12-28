// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"log"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/instance"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/accountrun"
)

// The client in a terminal takes an account from the running messenger, and
// gives it back as it ends. The session that ran the account ends, its store
// closed, and another one takes its place, in its window if it has one: it
// follows the other client, reading what that one keeps (tgstore.Store.Follow),
// and its window can change nothing (tgstore.Follower). Until there is
// something to follow, a cover says where the account is (ui.Services.LentOut).
// Once the loan is over, a session of the usual kind takes its place in turn.

// loan is an account lent, until over.
type loan struct {
	*instance.Loan
	over chan struct{}
}

// lend gives the account asked for to another client, and returns once it is
// back. It returns at once, which refuses it, when it cannot be lent.
func (h *accountWindows) lend(asked *instance.Loan) {
	id := asked.Account
	l := &loan{Loan: asked, over: make(chan struct{})}
	h.mu.Lock()
	if h.quitting || h.leaving[id] || h.loans[id] != nil {
		h.mu.Unlock()
		return
	}
	h.loans[id] = l
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.loans, id)
		h.mu.Unlock()
		close(l.over)
		log.Printf("account %s: back from another client", id)
		h.swap(id, false)
	}()
	select {
	case <-h.swap(id, true):
	case <-l.Over():
		return
	}
	log.Printf("account %s: lent to another client", id)
	if l.Grant() == nil {
		<-l.Over()
	}
}

// swap ends the session of account id, if it runs, for one that follows the
// client the account is lent to, or for one that has the account again; it
// does nothing once the account is lent, or not, otherwise. The channel is
// closed once the session before has let go of the account.
func (h *accountWindows) swap(id string, follows bool) (released <-chan struct{}) {
	h.mu.Lock()
	for h.opening[id] && !h.quitting {
		// The window under way has the session of now: it comes first.
		h.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		h.mu.Lock()
	}
	defer h.mu.Unlock()
	a, old := h.accounts[id], h.sessions[id]
	switch {
	case h.quitting || h.leaving[id] || (h.loans[id] != nil) != follows || a == nil || old == nil:
		// One that does not run is started as it is to be: see runAccount.
		none := make(chan struct{})
		close(none)
		return none
	case old.follows == follows:
		return old.before
	}
	s := h.newSession()
	s.follows, s.before = follows, old.stopped
	s.id.Store(id)
	s.locked.Store(old.locked.Load())
	s.openChat.Store(old.openChat.Load())
	if app := old.app.Load(); app != nil {
		if chat, _ := app.Showing(); chat != 0 {
			s.openChat.Store(chat)
		}
	}
	h.sessions[id] = s
	old.swapped.Store(true)
	window := old.window.Load()
	go func() {
		defer crash.Recover("swap a session", nil)
		s.start(func(ctx context.Context) { h.runAccount(ctx, a, s) })
		if window != nil {
			// The old session stops as its content leaves the window.
			h.replace(window, h.windowSpec(a, s, false))
			return
		}
		old.stop()
	}()
	return old.stopped
}

// follow shows account a in s while it is lent.
func (h *accountWindows) follow(ctx context.Context, a *account.Account, s *accountSession) {
	if card, ok := h.card(a.ID); ok {
		s.store.Remember(accountrun.Profile(a, card))
	}
	s.store.SetMediaDir(a.MediaPath())
	s.store.Follow(ctx, a.ID, a.HistoryPath(), h.security)
}

// loanOf is the loan of account id, nil when it is not lent.
func (h *accountWindows) loanOf(id string) *loan {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.loans[id]
}

// lentOut reports whether the account of s is lent and there is nothing of it
// to show.
func (h *accountWindows) lentOut(s *accountSession) bool {
	return h.loanOf(s.accountID()) != nil && !(s.follows && s.store.Following())
}

// takeBack asks the other client for account id.
func (h *accountWindows) takeBack(id string) {
	if l := h.loanOf(id); l != nil {
		l.TakeBack()
	}
}
