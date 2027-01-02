// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/gotd/td/tgerr"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/tgstore"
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

type fakeConnection struct {
	failed     chan error
	reconnects chan struct{}
}

func (c *fakeConnection) FailConnection(err error)    { c.failed <- err }
func (c *fakeConnection) Reconnects() <-chan struct{} { return c.reconnects }

func TestKeepConnected(t *testing.T) {
	c := &fakeConnection{failed: make(chan error, 1), reconnects: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	broken := errors.New("history cache: disk full")
	var calls atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		keepConnected(ctx, func(ctx context.Context) error {
			if calls.Add(1) == 1 {
				return broken
			}
			<-ctx.Done()
			return ctx.Err()
		}, c, nil)
	}()
	if err := <-c.failed; err != broken {
		t.Fatalf("told %v", err)
	}
	if calls.Load() != 1 {
		t.Fatal("connected again without being asked")
	}
	c.reconnects <- struct{}{}
	cancel()
	<-done
	if calls.Load() != 2 {
		t.Fatalf("connected %d times", calls.Load())
	}
	select {
	case err := <-c.failed:
		t.Fatalf("the window closing told as a failure: %v", err)
	default:
	}

	// Nor is a paused account whose SIM card was confirmed: it connects
	// again without being asked.
	calls.Store(0)
	ctx, cancel = context.WithCancel(context.Background())
	keepConnected(ctx, func(context.Context) error {
		if calls.Add(1) == 1 {
			return tgstore.ErrSimConfirmed
		}
		cancel()
		return context.Canceled
	}, c, nil)
	if calls.Load() != 2 || len(c.failed) != 0 {
		t.Fatalf("with the SIM card confirmed, connected %d times, told of %d failures", calls.Load(), len(c.failed))
	}

	// An ended session is not a connection to make again.
	ended := tgerr.New(401, "SESSION_REVOKED")
	keepConnected(context.Background(), func(context.Context) error { return ended }, c, nil)
	select {
	case err := <-c.failed:
		t.Fatalf("the ended session told as a failure: %v", err)
	default:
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

// fakeProxy is the proxy of the connections, which a test changes.
type fakeProxy struct {
	mu sync.Mutex
	ch chan struct{}
}

func newFakeProxy() *fakeProxy { return &fakeProxy{ch: make(chan struct{})} }

func (p *fakeProxy) ProxyChanged() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ch
}

func (p *fakeProxy) change() {
	p.mu.Lock()
	defer p.mu.Unlock()
	close(p.ch)
	p.ch = make(chan struct{})
}

// TestKeepConnectedFollowsTheProxy checks that a change of the proxy makes
// the connection again at once, whether it is running or was told as failed,
// and tells nothing as a failure.
func TestKeepConnectedFollowsTheProxy(t *testing.T) {
	for name, failing := range map[string]bool{"running": false, "failed": true} {
		t.Run(name, func(t *testing.T) {
			c := &fakeConnection{failed: make(chan error, 2), reconnects: make(chan struct{})}
			p := newFakeProxy()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls atomic.Int32
			started := make(chan int32, 4)
			done := make(chan struct{})
			go func() {
				defer close(done)
				keepConnected(ctx, func(ctx context.Context) error {
					n := calls.Add(1)
					started <- n
					if failing && n == 1 {
						return errors.New("no connection")
					}
					<-ctx.Done()
					return ctx.Err()
				}, c, p)
			}()
			if n := <-started; n != 1 {
				t.Fatalf("call %d first", n)
			}
			if failing {
				<-c.failed
			}
			p.change()
			select {
			case n := <-started:
				if n != 2 {
					t.Fatalf("call %d second", n)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the connection was not made again for the proxy")
			}
			cancel()
			<-done
			select {
			case err := <-c.failed:
				t.Fatalf("the change of the proxy told as a failure: %v", err)
			default:
			}
		})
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
