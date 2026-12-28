// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/appwindow"
	"komarugram/internal/instance"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/accountrun"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/motion"
)

// lending is a messenger with one account, whose window is played by the test,
// and the other client's own look at that account.
type lending struct {
	t *testing.T
	h *accountWindows
	// replaced are the contents that are to take the window.
	replaced chan appwindow.Spec
	other    *account.Manager
	a        *account.Account
}

func newLending(t *testing.T) *lending {
	root := testEnvironment(t)
	// The path of a socket is short.
	t.Chdir(t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", ".")
	open := func() *account.Manager {
		// Nothing listens there.
		m, err := accountrun.OpenManager("socks5://127.0.0.1:1", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { m.Close() })
		return m
	}
	settings, err := preferences.OpenPath(filepath.Join(root, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	p := &lending{t: t, replaced: make(chan appwindow.Spec, 1)}
	p.h = newAccountWindows(new(appwindow.Host), appwindow.Options{}, open(), nil, nil, settings, nil, nil)
	p.h.replace = func(_ *appwindow.Window, spec appwindow.Spec) { p.replaced <- spec }
	if _, err := p.h.manager.ImportTData(t.Context(), testArchive(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.h.start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	p.other = open()
	if err := p.other.Load(); err != nil {
		t.Fatal(err)
	}
	p.a = p.other.Accounts()[0]
	release, err := instance.Claim("", nil, nil, p.h.lend)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return p
}

func (p *lending) session() *accountSession {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	return p.h.sessions[p.a.ID]
}

// show builds what spec shows, as a window does.
func (p *lending) show(spec appwindow.Spec) *accountSession {
	p.t.Helper()
	content := spec.Build(&appwindow.Window{Motion: motion.Unwatched()})
	p.t.Cleanup(func() { content.(interface{ Close() }).Close() })
	return p.session()
}

func (p *lending) running(s *accountSession) {
	p.t.Helper()
	for end := time.Now().Add(20 * time.Second); s.store.Cache() == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			p.t.Fatal("the account does not run")
		}
	}
}

type taken struct {
	*instance.Lease
	err error
}

func (p *lending) take() <-chan taken {
	out := make(chan taken, 1)
	go func() {
		l, err := instance.Take(context.Background(), p.a.ID)
		out <- taken{l, err}
	}()
	return out
}

// hold is what the other client does with an account it was lent.
func (p *lending) hold() (release func()) {
	p.t.Helper()
	release, err := p.other.Hold(p.t.Context(), p.a)
	if err != nil {
		p.t.Fatalf("the account lent is not free: %v", err)
	}
	return release
}

func (p *lending) follows(s *accountSession) {
	p.t.Helper()
	for end := time.Now().Add(20 * time.Second); !s.store.Following(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			p.t.Fatal("the account lent is not followed")
		}
	}
	if !s.follows || !s.store.Cache().ReadOnly() || p.h.lentOut(s) {
		p.t.Fatalf("follows %v, read only %v, covered %v", s.follows, s.store.Cache().ReadOnly(), p.h.lentOut(s))
	}
}

// The account leaves the window for another client, which finds it free. The
// window follows that one meanwhile, and has the account again after.
func TestLendsTheAccountOfAWindow(t *testing.T) {
	p := newLending(t)
	first := p.h.windowSpec(p.h.accounts[p.a.ID], nil, false)
	s := p.show(first)
	p.running(s)
	if _, err := p.other.Hold(t.Context(), p.a); !errors.Is(err, account.ErrInUse) {
		t.Fatalf("the account runs, and is free: %v", err)
	}

	lease := p.take()
	spec := <-p.replaced
	select {
	case l := <-lease:
		t.Fatalf("lent while its window has it: %v", l.err)
	case <-s.stopped:
		t.Fatal("the store was closed under its window")
	case <-time.After(20 * time.Millisecond):
	}
	first.Closed()
	following := p.show(spec)
	l := <-lease
	if l.err != nil {
		t.Fatal(l.err)
	}
	release := p.hold()
	if following == s {
		t.Fatal("the window has the session that ended")
	}
	p.follows(following)
	if _, err := instance.Take(t.Context(), p.a.ID); !errors.Is(err, instance.ErrRefused) {
		t.Fatalf("lent twice: %v", err)
	}
	p.h.LogOut(p.a.ID)
	if p.h.leaving[p.a.ID] {
		t.Fatal("logged out of an account another client has")
	}

	p.h.takeBack(p.a.ID)
	<-l.Asked()
	release()
	l.Close()
	back := <-p.replaced
	spec.Closed()
	again := p.show(back)
	p.running(again)
	if again.follows || again.store.Cache().ReadOnly() || p.h.loanOf(p.a.ID) != nil || again.store.ConnectionFailed() != nil {
		t.Errorf("after the loan: follows %v, %v", again.follows, again.store.ConnectionFailed())
	}
	back.Closed()
	<-again.stopped
}

// An account that runs without a window is lent as well, and one that does not
// run is followed once it is started; one being logged out of is not lent.
func TestLendsAnAccountWithoutAWindow(t *testing.T) {
	p := newLending(t)
	// Something to follow.
	before := p.show(p.h.windowSpec(p.h.accounts[p.a.ID], nil, false))
	p.running(before)
	before.window.Store(nil)
	before.app.Store(nil)

	l := <-p.take()
	if l.err != nil {
		t.Fatal(l.err)
	}
	release := p.hold()
	following := p.session()
	if following == before || len(p.replaced) != 0 {
		t.Fatal("the account in the background was not lent as one")
	}
	p.follows(following)

	// As when the process starts while the account is lent.
	following.stop()
	p.h.forgetSession(p.a.ID, following)
	started := p.show(p.h.windowSpec(p.h.accounts[p.a.ID], nil, false))
	spec := <-p.replaced
	if started.store.Cache() != nil {
		t.Fatal("started while lent")
	}
	started.app.Store(nil)
	following = p.show(spec)
	p.follows(following)
	following.window.Store(nil)
	following.app.Store(nil)
	release()
	l.Close()
	for end := time.Now().Add(20 * time.Second); p.session() == following; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the account did not come back")
		}
	}
	back := p.session()
	p.running(back)

	p.h.mu.Lock()
	p.h.leaving[p.a.ID] = true
	p.h.mu.Unlock()
	if l := <-p.take(); !errors.Is(l.err, instance.ErrRefused) {
		t.Errorf("lent while it is logged out of: %v", l.err)
	}
	started.stop()
	back.stop()
}
