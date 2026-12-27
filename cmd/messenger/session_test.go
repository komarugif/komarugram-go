// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/preferences"
)

type fakeTray struct{ available bool }

func (t *fakeTray) Available() bool { return t.available }

func TestKeepInBackground(t *testing.T) {
	h := newAccountWindows(nil, appwindow.Options{}, nil, nil, nil, preferences.Memory(), nil, nil)
	if h.keepInBackground("a", false) {
		t.Fatal("kept without a tray")
	}
	icon := &fakeTray{available: true}
	h.tray = icon
	if !h.keepInBackground("a", false) {
		t.Fatal("account not kept with the icon shown")
	}
	if h.keepInBackground("", false) {
		t.Fatal("a window without an account kept its session")
	}
	icon.available = false
	if h.keepInBackground("a", false) {
		t.Fatal("kept although no panel shows the icon")
	}
	icon.available = true
	h.leaving["a"] = true
	if h.keepInBackground("a", false) {
		t.Fatal("an account being logged out of kept running")
	}
	h.Quit()
	if h.keepInBackground("b", false) {
		t.Fatal("kept while quitting")
	}
}

func TestSessionStopsOnce(t *testing.T) {
	holds := 0
	s := newSession(func() { holds++ }, func(*accountSession) {}, func(*accountSession) {})
	var finished atomic.Bool
	s.start(func(ctx context.Context) {
		<-ctx.Done()
		finished.Store(true)
	})
	s.stop()
	if !finished.Load() {
		t.Fatal("stop returned before the worker")
	}
	s.stop()
	if holds != 1 {
		t.Fatalf("hold released %d times", holds)
	}
}

// handOff lets the worker that hands the session on end, and what it held
// with it: the first window's sign-in worker held that window, which stayed
// in memory, closed to the tray, for as long as the account ran.
func TestHandOffLetsTheWorkerGo(t *testing.T) {
	s := newSession(func() {}, func(*accountSession) {}, func(*accountSession) {})
	defer s.stop()
	var gone weak.Pointer[[1 << 16]byte]
	running := make(chan struct{})
	s.start(func(ctx context.Context) {
		window := new([1 << 16]byte)
		gone = weak.Make(window)
		s.handOff(func(ctx context.Context) {
			close(running)
			<-ctx.Done()
		})
		runtime.KeepAlive(window)
	})
	<-running
	for i := 0; i < 100 && gone.Value() != nil; i++ {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
	if gone.Value() != nil {
		t.Fatal("what the handing worker held outlives it")
	}
}

// The tray brings back the account used last, whichever windows are open.
func TestTrayBringsBackTheLastAccount(t *testing.T) {
	prefs := preferences.Memory()
	h := newAccountWindows(nil, appwindow.Options{}, nil, nil, nil, prefs, nil, nil)
	h.accounts["a"], h.accounts["b"] = new(account.Account), new(account.Account)
	h.order = []string{"a", "b"}
	h.windows["a"] = new(appwindow.Window)
	if got := h.trayAccountLocked(); got != "a" {
		t.Errorf("with no account used the tray brings back %q, want the first", got)
	}
	if err := prefs.SetLastAccount("b"); err != nil {
		t.Fatal(err)
	}
	if got := h.trayAccountLocked(); got != "b" {
		t.Errorf("the tray brings back %q, want the last used, b", got)
	}
	if err := prefs.SetLastAccount("gone"); err != nil {
		t.Fatal(err)
	}
	if got := h.trayAccountLocked(); got != "a" {
		t.Errorf("with the last account removed the tray brings back %q, want the first", got)
	}
}
