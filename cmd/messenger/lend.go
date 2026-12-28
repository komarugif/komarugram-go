// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"log"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/instance"
)

// The client in a terminal takes an account from the running messenger, and
// gives it back as it ends. The session that ran the account ends, its store
// closed, and another one waits in its place, with a store that has no cache:
// what the window would show, and write, is the other client's now. The window
// says so over all of it (ui.Services.LentOut), and the account runs in it
// again once the loan is over, reading what the other client kept.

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
	stopped, ok := h.startLoan(id, l)
	if !ok {
		return
	}
	defer func() {
		h.mu.Lock()
		delete(h.loans, id)
		s := h.sessions[id]
		h.mu.Unlock()
		close(l.over)
		if s != nil {
			s.invalidate()
		}
		log.Printf("account %s: back from another client", id)
	}()
	select {
	case <-stopped:
	case <-l.Over():
		return
	}
	log.Printf("account %s: lent to another client", id)
	if l.Grant() == nil {
		<-l.Over()
	}
}

// startLoan registers l and ends the session of its account, if it runs, for
// one that waits. stopped is closed once nothing of this process has the
// account.
func (h *accountWindows) startLoan(id string, l *loan) (stopped <-chan struct{}, ok bool) {
	h.mu.Lock()
	for h.opening[id] {
		// The window under way has the session of now: it comes first.
		h.mu.Unlock()
		select {
		case <-l.Over():
			return nil, false
		case <-time.After(20 * time.Millisecond):
		}
		h.mu.Lock()
	}
	defer h.mu.Unlock()
	if h.quitting || h.leaving[id] || h.loans[id] != nil {
		return nil, false
	}
	h.loans[id] = l
	a, old := h.accounts[id], h.sessions[id]
	if a == nil || old == nil {
		// It does not run, or is not known before the local data are
		// unlocked: started meanwhile, it waits.
		none := make(chan struct{})
		close(none)
		return none, true
	}
	s := h.newSession()
	s.id.Store(id)
	s.locked.Store(old.locked.Load())
	s.openChat.Store(old.openChat.Load())
	if app := old.app.Load(); app != nil {
		if chat, _ := app.Showing(); chat != 0 {
			s.openChat.Store(chat)
		}
	}
	h.sessions[id] = s
	old.lent.Store(true)
	window := old.window.Load()
	go func() {
		defer crash.Recover("lend an account", nil)
		s.start(func(ctx context.Context) { h.runAccount(ctx, a, s.store) })
		if window != nil {
			// The old session stops as its content leaves the window.
			h.replace(window, h.windowSpec(a, s, false))
			return
		}
		old.stop()
	}()
	return old.stopped, true
}

// loanOf is the loan of account id, nil when it is not lent.
func (h *accountWindows) loanOf(id string) *loan {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.loans[id]
}

// waitLoan waits while account id is lent; it is false when ctx ended first.
func (h *accountWindows) waitLoan(ctx context.Context, id string) bool {
	for {
		l := h.loanOf(id)
		if l == nil {
			return ctx.Err() == nil
		}
		select {
		case <-l.over:
		case <-ctx.Done():
			return false
		}
	}
}

// takeBack asks the other client for account id.
func (h *accountWindows) takeBack(id string) {
	if l := h.loanOf(id); l != nil {
		l.TakeBack()
	}
}
