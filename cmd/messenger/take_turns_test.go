// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"encoding/hex"
	"net"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/motion"
	"komarugram/pkg/tdata"
)

// turns plays the one window the accounts take turns in: what the host has
// take its turn is built once what was there is closed, as the window's
// loop does.
type turns struct {
	t       *testing.T
	h       *accountWindows
	waiting []appwindow.Spec
	now     appwindow.Spec
}

func (p *turns) show(spec appwindow.Spec) {
	p.now = spec
	w := &appwindow.Window{Motion: motion.Unwatched()}
	content := spec.Build(w)
	p.t.Cleanup(func() {
		if c, ok := content.(interface{ Close() }); ok {
			c.Close()
		}
	})
}

func (p *turns) next() {
	p.t.Helper()
	if len(p.waiting) != 1 {
		p.t.Fatalf("%d contents wait for the window, want 1", len(p.waiting))
	}
	spec := p.waiting[0]
	p.waiting = nil
	p.now.Closed()
	p.show(spec)
}

// The accounts take turns in one window: the one that leaves runs on and
// comes back as it was, a sign-in goes back to the account it was opened
// from, and one logged out of gives way to the next.
func TestAccountsTakeTurns(t *testing.T) {
	root := testEnvironment(t)
	timeout := logOutTimeout
	logOutTimeout = 100 * time.Millisecond
	manager, err := account.NewManager(account.TDesktop(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Errorf("close account manager: %v", err)
		}
	})
	// Nothing listens where the accounts connect through.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	if err := manager.UseProxy(&proxy.Proxy{Kind: proxy.SOCKS5, Host: "127.0.0.1", Port: port}); err != nil {
		t.Fatal(err)
	}
	settings, err := preferences.OpenPath(filepath.Join(root, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	process := new(appwindow.Host)
	h := newAccountWindows(process, appwindow.Options{}, manager, nil, nil, settings, nil, nil)
	h.takeTurns = true
	p := &turns{t: t, h: h}
	h.replace = func(w *appwindow.Window, spec appwindow.Spec) {
		process.Replace(w, spec)
		p.waiting = append(p.waiting, spec)
	}
	release := process.Hold()
	_ = release // The test's process ends with the test.
	if _, err := h.start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	var sessions []tdata.TDataSession
	for i := range 2 {
		key := make([]byte, 256)
		for j := range key {
			key[j] = byte(j*7 + i)
		}
		sessions = append(sessions, tdata.TDataSession{AuthKey: hex.EncodeToString(key), UserID: uint64(42 + i), DC: 2})
	}
	archive, err := tdata.CreateZipBytes(sessions)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.importTData(t.Context(), archive, make(chan *account.Account, 1)); err != nil {
		t.Fatal(err)
	}
	if len(p.waiting) != 0 || len(h.All()) != 2 {
		t.Fatalf("%d windows opened for %d accounts imported, want them listed only", len(p.waiting), len(h.All()))
	}
	a, b := h.order[0], h.order[1]
	shown := func(id string) {
		t.Helper()
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.windows[id] == nil || h.window != h.windows[id] {
			t.Fatalf("the window is not of account %s", id)
		}
	}

	p.show(h.windowSpec(h.accounts[a], nil, false))
	shown(a)
	first := h.sessions[a]
	// A notification of an account that does not run brings it.
	h.openNotice(noticeTag(b, 7))
	p.next()
	shown(b)
	if h.clicked != (startNotice{}) {
		t.Fatal("the chat of the notification was not opened")
	}
	if h.sessions[a] != first || first.ctx.Err() != nil || h.windows[a] != nil {
		t.Fatal("the account that left the window stopped")
	}

	h.Add()
	h.Add()
	p.next()
	if h.signIn == nil || len(h.windows) != 0 {
		t.Fatal("the sign-in did not take the window")
	}
	h.signInLeaver()()
	p.next()
	shown(b)
	if h.signIn != nil {
		t.Fatal("the sign-in left is still there")
	}

	h.LogOut(b)
	p.next()
	shown(a)
	if h.sessions[a] != first {
		t.Fatal("the account came back with another session")
	}
	waitForRemoval(t, h, b)
	// The last one logged out of leaves a sign-in, with nothing to go
	// back to.
	h.LogOut(a)
	p.next()
	defer func() {
		// Its removal ends before the test's directory goes.
		waitForRemoval(t, h, a)
		logOutTimeout = timeout
	}()
	if h.signIn == nil || h.signInLeaver() != nil {
		t.Fatal("after the last account there is no sign-in, or it offers a way back")
	}
}

// waitForRemoval waits until account id, logged out of, is gone.
func waitForRemoval(t *testing.T, h *accountWindows, id string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		h.mu.Lock()
		gone := h.accounts[id] == nil
		h.mu.Unlock()
		if gone {
			return
		}
	}
	t.Error("the account logged out of was not removed")
}
