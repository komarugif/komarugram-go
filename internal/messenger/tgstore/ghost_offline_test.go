// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// acting is an account of s that sends requests through its middleware, as
// the client's are.
func acting(s *Store, fail func(in bin.Encoder) error) func(in bin.Encoder) {
	invoke := s.Middleware().Handle(telegram.InvokeFunc(func(_ context.Context, in bin.Encoder, _ bin.Decoder) error { return fail(in) }))
	return func(in bin.Encoder) { _ = invoke.Invoke(context.Background(), in, nil) }
}

// heldTimer is a timer that goes off when the test says.
type heldTimer struct {
	after   time.Duration
	off     func()
	stopped bool
}

func (h *heldTimer) Stop() bool               { h.stopped = true; return true }
func (h *heldTimer) Reset(time.Duration) bool { panic("not used") }

// What shows the account online is taken back once, offlineAfter from the
// last of it: each request starts the wait over.
func TestOfflineAfterActing(t *testing.T) {
	s := testStore(t)
	api := &ghostAPI{}
	s.history.api = api.client()
	var timers []*heldTimer
	s.ghost.after = func(d time.Duration, off func()) patienceTimer {
		timers = append(timers, &heldTimer{after: d, off: off})
		return timers[len(timers)-1]
	}
	do := acting(s, func(bin.Encoder) error { return nil })
	for range 8 {
		do(&tg.MessagesSendMessageRequest{})
	}
	last := timers[len(timers)-1]
	for i, timer := range timers {
		if timer.after != offlineAfter || timer.stopped != (timer != last) {
			t.Fatalf("wait %d of %d: %+v", i+1, len(timers), timer)
		}
		if timer != last {
			// One stopped too late, as it goes off, is not heeded.
			timer.off()
		}
	}
	if told := api.wait(t, 0); len(told) != 0 {
		t.Fatalf("told %q before the last wait ended", told)
	}
	last.off()
	if told := api.wait(t, 1); len(told) != 1 || told[0] != "offline true" {
		t.Fatalf("told %q, want one status", told)
	}
	// Nothing is left to wait for, until the account acts again.
	n := len(timers)
	do(&tg.MessagesReadReactionsRequest{})
	if len(timers) != n+1 {
		t.Fatalf("%d waits after one request more, want 1", len(timers)-n)
	}
	timers[n].off()
	if told := api.wait(t, 2); len(told) != 2 || told[1] != "offline true" {
		t.Fatalf("told %q", told)
	}
}

// Nothing is told of what does not show the account online, was refused, or
// is not hidden.
func TestNoOfflineWithoutNeed(t *testing.T) {
	s := testStore(t)
	api := &ghostAPI{}
	s.history.api = api.client()
	do := acting(s, func(bin.Encoder) error { return nil })
	later := &tg.MessagesSendMessageRequest{}
	later.SetScheduleDate(1)
	for _, in := range []bin.Encoder{later, &tg.MessagesGetHistoryRequest{}, &tg.MessagesSaveDraftRequest{}, &tg.UploadSaveFilePartRequest{}, &tg.AccountUpdateStatusRequest{}} {
		do(in)
	}
	acting(s, func(bin.Encoder) error { return errors.New("refused") })(&tg.MessagesSendMessageRequest{})
	s.SetGhost(model.Ghost{SendOnline: true})
	do(&tg.MessagesSendMessageRequest{})
	time.Sleep(2 * offlineAfter)
	if told := api.wait(t, 0); len(told) != 0 {
		t.Fatalf("told %q", told)
	}
}

// A status that found no connection is told once there is one, and a window
// closed meanwhile tells it itself.
func TestOfflineIsNotLost(t *testing.T) {
	s := testStore(t)
	do := acting(s, func(bin.Encoder) error { return nil })
	do(&tg.MessagesSendMessageRequest{})
	time.Sleep(2 * offlineAfter)
	api := &ghostAPI{}
	s.history.mu.Lock()
	s.history.api = api.client()
	s.history.mu.Unlock()
	if told := api.wait(t, 1); told[0] != "offline true" {
		t.Fatalf("told %q", told)
	}
	do(&tg.MessagesSendMessageRequest{})
	s.TellOffline()
	if told := api.wait(t, 2); len(told) != 2 || told[1] != "offline true" {
		t.Fatalf("told %q", told)
	}
	time.Sleep(2 * offlineAfter)
	if told := api.wait(t, 2); len(told) != 2 {
		t.Fatalf("told again: %q", told)
	}
}
