// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"log"
	"sync"
	"sync/atomic"

	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/tgstore"
	"komarugram/internal/messenger/ui"
)

// accountSession is the store and connection of one account, or of a window
// signing in to one. It outlives its window while the application waits in
// the tray, so that updates keep arriving; the window attaches to it and
// detaches again.
type accountSession struct {
	ctx    context.Context
	cancel context.CancelFunc
	store  *tgstore.Store
	// id is the account, "" until a sign-in window has one.
	id atomic.Value
	// window is the attached window, nil while the session runs in the
	// background.
	window atomic.Pointer[appwindow.Window]
	// locked survives closing and recreating the window in the tray.
	locked atomic.Bool
	// follows is set for a session of an account lent to another client, and
	// swapped once another session takes the place of this one: it ends with
	// its window then. before is closed once the one before this has ended;
	// nil for none (lend.go).
	follows bool
	swapped atomic.Bool
	before  <-chan struct{}
	// app is the window's content while there is a window; openChat is a
	// chat for the next window to open.
	app      atomic.Pointer[ui.App]
	openChat atomic.Int64
	// music is the account's player, which goes on, with the window of
	// its music, while the account runs without a window.
	music *ui.Music
	// hold keeps the process running while the session does.
	hold    func()
	running atomic.Bool
	workers sync.WaitGroup
	stop    func()
	// stopped is closed once stop has closed the store.
	stopped chan struct{}
}

// newSession returns a session of no account yet. changed is called with
// the session whenever its store has read more.
func newSession(hold func(), changed func(*accountSession), openWindow func(*accountSession)) *accountSession {
	s := &accountSession{hold: hold, stopped: make(chan struct{})}
	s.music = ui.NewMusic(func() { openWindow(s) })
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.id.Store("")
	s.store = tgstore.New(func() { changed(s) })
	s.stop = sync.OnceFunc(func() {
		// What plays reads the store: it stops first.
		s.music.Close()
		s.cancel()
		s.workers.Wait()
		if err := s.store.Close(); err != nil {
			log.Printf("close history cache: %v", err)
		}
		close(s.stopped)
		s.hold()
	})
	return s
}

func (s *accountSession) accountID() string { return s.id.Load().(string) }

// start runs the session's worker, once; Stop waits for it.
func (s *accountSession) start(run func(ctx context.Context)) {
	if !s.running.CompareAndSwap(false, true) {
		return
	}
	s.workers.Add(1)
	go func() {
		defer crash.Recover("account "+s.accountID(), nil)
		defer s.workers.Done()
		run(s.ctx)
	}()
}

// handOff runs the session's work on from here with run, on a goroutine of
// its own, so that the caller's worker can end: a sign-in's worker holds
// its window, which would stay in memory, closed or not, for as long as
// the account ran on that worker. Stop waits for run too.
func (s *accountSession) handOff(run func(ctx context.Context)) {
	s.workers.Add(1)
	go func() {
		defer crash.Recover("account "+s.accountID(), nil)
		defer s.workers.Done()
		run(s.ctx)
	}()
}

// invalidate redraws the attached window, if any.
func (s *accountSession) invalidate() {
	if w := s.window.Load(); w != nil {
		w.Invalidate()
	}
}
