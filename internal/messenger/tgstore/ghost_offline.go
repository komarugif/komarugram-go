// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"strings"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/pkg/middlewares/readonly"
)

// Telegram shows the account online after a request that changes something:
// a message sent, a chat read, a reaction. While Ghost hides that, the
// account is told offline again shortly after, as AyuGram's "Go Offline
// Automatically".

var (
	// offlineAfter is how long after the last such request the account goes
	// offline: each one starts the wait over, so that messages sent one
	// after another take one status, not one each.
	offlineAfter = 2 * time.Second
	// offlineRetry is how long a status Telegram was not told waits to be
	// told again.
	offlineRetry = 5 * time.Second
)

// onlineLasts is how long Telegram may show the account online after a
// request: later the status has nothing left to take back.
const onlineLasts = 5 * time.Minute

// quietChanges are the requests that are not reads, and are not something
// the account does where others see it: a draft, a file on its way before
// its message, a page kept open.
var quietChanges = map[string]bool{
	"messages.saveDraft":            true,
	"messages.uploadMedia":          true,
	"messages.translateText":        true,
	"messages.prolongWebView":       true,
	"messages.checkChatInvite":      true,
	"messages.reportFeedEvents":     true,
	"messages.requestUrlAuth":       true,
	"payments.checkCanSendGift":     true,
	"feed.translatePosts":           true,
	"chatlists.checkChatlistInvite": true,
}

// quietSpaces are the parts of the schema whose requests are the client's
// or the account's settings, not what the account does in its chats.
var quietSpaces = map[string]bool{
	"": true, "account": true, "auth": true, "help": true, "langpack": true, "updates": true, "upload": true, "wallet": true,
}

// bringsOnline reports whether Telegram shows the account online after in.
// A message scheduled does not: that is what sending later is for.
func bringsOnline(in bin.Encoder) bool {
	if wrapped, ok := in.(interface{ Unwrap() bin.Encoder }); ok {
		in = wrapped.Unwrap()
	}
	named, ok := in.(interface{ TypeName() string })
	if !ok {
		return false
	}
	method := named.TypeName()
	space, _, found := strings.Cut(method, ".")
	if !found || quietSpaces[space] || quietChanges[method] || readonly.Reads(method) {
		return false
	}
	if later, ok := in.(interface{ GetScheduleDate() (int, bool) }); ok {
		if _, scheduled := later.GetScheduleDate(); scheduled {
			return false
		}
	}
	return true
}

// wentOnline notes that Telegram shows the account online by what it did:
// while Ghost hides that, it goes offline once it did nothing for
// offlineAfter.
func (s *Store) wentOnline() {
	gs := &s.ghost
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if gs.silent || gs.ghost.SendOnline {
		return
	}
	gs.offlineOwed = time.Now().Add(onlineLasts)
	s.offlineIn(offlineAfter)
}

// holdOffline starts the wait to go offline over, if there is one, as a
// request that brings the account online leaves: what it does would undo
// the status.
func (s *Store) holdOffline() {
	gs := &s.ghost
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if gs.offlineTimer != nil {
		s.offlineIn(offlineAfter)
	}
}

// offlineIn has the account go offline in d, and not when it was to before.
// The caller holds the lock of what it tells.
func (s *Store) offlineIn(d time.Duration) {
	gs := &s.ghost
	if gs.offlineTimer != nil {
		gs.offlineTimer.Stop()
	}
	// A timer that went off already may be waiting for the lock: its turn
	// is no longer the last.
	gs.offlineTurn++
	turn := gs.offlineTurn
	off := func() { s.goOffline(turn) }
	if gs.after != nil {
		gs.offlineTimer = gs.after(d, off)
		return
	}
	gs.offlineTimer = time.AfterFunc(d, off)
}

// goOffline tells Telegram the account is offline, if that is still owed
// and turn is the last wait started.
func (s *Store) goOffline(turn uint64) {
	defer crash.Recover("offline", nil)
	if s.closing() {
		return
	}
	gs := &s.ghost
	gs.mu.Lock()
	if turn != gs.offlineTurn {
		gs.mu.Unlock()
		return
	}
	gs.offlineTimer = nil
	owed := gs.offlineOwed
	gs.offlineOwed = time.Time{}
	send := !gs.ghost.SendOnline && time.Now().Before(owed)
	gs.mu.Unlock()
	if !send {
		return
	}
	sent := s.goSend("status", func(ctx context.Context, api *tg.Client) error {
		_, err := api.AccountUpdateStatus(ctx, true)
		if err != nil {
			s.oweOffline(owed)
		}
		return err
	})
	if !sent {
		s.oweOffline(owed)
	}
}

// oweOffline has a status Telegram was not told told again, until owed.
func (s *Store) oweOffline(owed time.Time) {
	if s.closing() {
		return
	}
	gs := &s.ghost
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if owed.After(gs.offlineOwed) {
		gs.offlineOwed = owed
	}
	if gs.offlineTimer == nil {
		s.offlineIn(offlineRetry)
	}
}

// stopOffline ends the wait for the next status, as the store closes.
func (s *Store) stopOffline() {
	gs := &s.ghost
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if gs.offlineTimer != nil {
		gs.offlineTimer.Stop()
		gs.offlineTimer = nil
	}
}

func (s *Store) closing() bool {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	return s.history.closing
}
