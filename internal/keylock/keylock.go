// SPDX-License-Identifier: Unlicense OR MIT

// Package keylock locks things apart by their names: the work on one waits
// for the work on it alone. The zero value is ready.
package keylock

import "sync"

// Locks is a mutex for each name asked for.
type Locks struct {
	mu    sync.Mutex
	locks map[string]*lock
}

type lock struct {
	sync.Mutex
	// users hold the lock or wait for it; with none it is let go.
	users int
}

// Lock locks name and returns what unlocks it, to be called once.
func (l *Locks) Lock(name string) (unlock func()) {
	l.mu.Lock()
	k := l.locks[name]
	if k == nil {
		if l.locks == nil {
			l.locks = map[string]*lock{}
		}
		k = new(lock)
		l.locks[name] = k
	}
	k.users++
	l.mu.Unlock()
	k.Lock()
	return func() {
		k.Unlock()
		l.mu.Lock()
		defer l.mu.Unlock()
		if k.users--; k.users == 0 {
			delete(l.locks, name)
		}
	}
}
