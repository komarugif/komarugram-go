// SPDX-License-Identifier: Unlicense OR MIT

package proxy

import (
	"context"
	"errors"
	"log"
	"os"
	"slices"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/filelock"
)

// The messenger with windows and the one in a terminal keep one list, as they
// do the settings (preferences.Store.Share): each reads it again before it
// changes it, in its turn, and looks now and then whether the other has.

const (
	followEvery  = time.Second
	turnPatience = 2 * time.Second
)

// Share has the store read its file again before each change, for a client
// that may run beside another one. It is called before the store is used.
func (s *Store) Share() { s.shared = true }

// Follow has a shared store take what another process changes in the list, and
// the proxy in use with it, until stop is called.
func (s *Store) Follow() (stop func()) {
	if !s.shared || s.path == "" {
		return func() {}
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		defer crash.Recover("follow the proxies", nil)
		ticker := time.NewTicker(followEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.look()
			case <-quit:
				return
			}
		}
	}()
	return sync.OnceFunc(func() { close(quit); <-done })
}

// look reads the file again if it is another one than the store read or wrote.
func (s *Store) look() {
	info, err := os.Stat(s.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
	s.mu.Lock()
	changed := false
	if s.persistent && !s.seenLocked(info) {
		// In its turn: Windows replaces no file that is being read.
		var end func()
		if changed, end, err = s.turnLocked(); err != nil {
			log.Printf("read the proxies again: %v", err)
		}
		end()
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

func (s *Store) seenLocked(info os.FileInfo) bool {
	if info == nil || s.seen == nil {
		return info == nil && s.seen == nil
	}
	return os.SameFile(s.seen, info) && s.seen.ModTime().Equal(info.ModTime()) && s.seen.Size() == info.Size()
}

// turnLocked begins a change of a shared list: no other process writes the
// file until end is called, and what they have written is read. s.mu must be
// held for as long. It reports whether that differs from what the store had,
// and fails when it cannot be read: another process may have switched the
// protection of the local data.
func (s *Store) turnLocked() (changed bool, end func(), err error) {
	if !s.shared || s.path == "" || !s.persistent {
		return false, func() {}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), turnPatience)
	defer cancel()
	unlock, err := filelock.Wait(ctx, s.path+".lock")
	if err != nil {
		log.Printf("lock the proxies: %v", err)
		unlock = func() {}
	}
	changed, err = s.refreshLocked()
	return changed, unlock, err
}

// refreshLocked reads the file again, and reports whether it has another list.
func (s *Store) refreshLocked() (changed bool, err error) {
	file, info, err := s.read()
	s.seen = info
	if errors.Is(err, os.ErrNotExist) {
		// Nothing is kept of an empty list.
		file, err = fileData{}, nil
	}
	if err != nil {
		return false, err
	}
	list, active := s.list, s.active
	s.list, s.active = file.Proxies, file.Active
	if !s.knownLocked(s.active) {
		s.active = DirectID
	}
	return active != s.active || !slices.Equal(list, s.list), nil
}
