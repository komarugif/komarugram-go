// SPDX-License-Identifier: Unlicense OR MIT

package preferences

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"os"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/filelock"
)

// Two processes may keep their settings in one file: the messenger with
// windows and the one in a terminal. Each reads the file again before a change
// of its own, in its turn (Share), so that it writes over nothing the other
// has changed, and looks now and then whether the other has (Follow).

const (
	// followEvery is how often Follow looks at the file.
	followEvery = time.Second
	// turnPatience is how long a change waits for the other process to write
	// its own.
	turnPatience = 2 * time.Second
)

// Share has the store read its file again before each change, for a client
// that may run beside another one. It is called before the store is used.
func (s *Store) Share() { s.shared = true }

// Follow has a shared store take what another process changes in its file, and
// tell the subscribers of it, until stop is called.
func (s *Store) Follow() (stop func()) {
	if !s.shared || s.path == "" {
		return func() {}
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		defer crash.Recover("follow the settings", nil)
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

// look has a shared store read its file again, if it is another one than the
// store read or wrote.
func (s *Store) look() {
	if !s.shared || s.path == "" {
		return
	}
	info, err := os.Stat(s.path)
	if err != nil {
		return
	}
	s.mu.Lock()
	changed := false
	if !s.seenLocked(info) {
		// In its turn: Windows replaces no file that is being read.
		var end func()
		changed, end = s.turnLocked()
		end()
	}
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

func (s *Store) seenLocked(info os.FileInfo) bool {
	return s.seen != nil && os.SameFile(s.seen, info) && s.seen.ModTime().Equal(info.ModTime()) && s.seen.Size() == info.Size()
}

// turnLocked begins a change of a shared store: no other process writes the
// file until end is called, and what they have written is read. s.mu must be
// held for as long. It reports whether that differs from what the store had.
func (s *Store) turnLocked() (changed bool, end func()) {
	if !s.shared || s.path == "" {
		return false, func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), turnPatience)
	defer cancel()
	unlock, err := filelock.Wait(ctx, s.path+".lock")
	if err != nil {
		// Where files cannot be locked a change is lost at worst, when two
		// come at once.
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("lock the settings: %v", err)
		}
		unlock = func() {}
	}
	return s.refreshLocked(), unlock
}

// refreshLocked reads the file of a shared store again, and reports whether it
// has other settings. s.mu must be held.
func (s *Store) refreshLocked() bool {
	info, err := os.Stat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	var b []byte
	var data fileData
	if err == nil {
		b, err = os.ReadFile(s.path)
	}
	if err == nil {
		data, err = parse(b, false)
	}
	if err != nil {
		log.Printf("read the settings again: %v", err)
		return false
	}
	if data.Accounts == nil {
		data.Accounts = make(map[string]json.RawMessage)
	}
	// The file has them indented; changeAccount has them as they are encoded.
	for id, raw := range data.Accounts {
		data.Accounts[id] = compact(raw)
	}
	migrateArchiveVisibility(data.Accounts, data.Global.ChatArchive)
	// Replaced since, the file is looked at again.
	s.seen = info
	same := func(a, b json.RawMessage) bool { return bytes.Equal(compact(a), compact(b)) }
	if data.Global.Equal(s.global) && maps.EqualFunc(data.Accounts, s.accounts, same) {
		return false
	}
	s.global, s.accounts, s.parsed = data.Global, data.Accounts, nil
	return true
}

func compact(raw json.RawMessage) json.RawMessage {
	var out bytes.Buffer
	if json.Compact(&out, raw) != nil {
		return raw
	}
	return out.Bytes()
}

// notify tells the subscribers of a change. s.mu must not be held.
func (s *Store) notify() {
	s.mu.Lock()
	callbacks := make([]func(), 0, len(s.subscribers))
	for _, callback := range s.subscribers {
		callbacks = append(callbacks, callback)
	}
	s.mu.Unlock()
	for _, callback := range callbacks {
		callback()
	}
}
