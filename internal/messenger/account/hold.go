// SPDX-License-Identifier: Unlicense OR MIT

package account

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"komarugram/internal/filelock"
)

// An account is one process's at a time, its connections and its cache alike.
// Two clients on one auth key have Telegram end the session, and two stores on
// one cache write over each other: each keeps in memory what it takes the
// cache to have, as the index of the large media, and saves it whole. So
// whoever connects the account, or opens its cache to write, holds it: a store
// from before its cache opens until it has closed (tgstore.Store.Hold), and
// what works on the cache of an account that does not run, for as long as it
// does. Reading a cache takes no hold.

// Hold takes a for this process, until release is called, once or more. While
// another process holds it, it fails at once with ErrInUse; while this one
// does, it waits for that to end, or ctx.
func (m *Manager) Hold(ctx context.Context, a *Account) (release func(), err error) {
	select {
	case a.hold <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return m.lock(a)
}

// freePoll is how often WaitFree looks.
const freePoll = time.Second

// WaitFree waits until nobody holds a, or ctx ends. The lock tells nothing
// when it is let go of, so it is tried now and then.
func (m *Manager) WaitFree(ctx context.Context, a *Account) error {
	for {
		if release, err := m.tryHold(a); err == nil {
			release()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(freePoll):
		}
	}
}

// tryHold is Hold that does not wait: ErrInUse is told of this process too.
func (m *Manager) tryHold(a *Account) (release func(), err error) {
	select {
	case a.hold <- struct{}{}:
	default:
		return nil, ErrInUse
	}
	return m.lock(a)
}

// lock is the rest of a hold, once a.hold has it.
func (m *Manager) lock(a *Account) (release func(), err error) {
	unlock, err := filelock.Lock(m.lockPath(a))
	if err != nil {
		<-a.hold
		// A lock that cannot be made, for whatever reason, guards nothing.
		return nil, fmt.Errorf("%w: %v", ErrInUse, err)
	}
	return sync.OnceFunc(func() {
		unlock()
		<-a.hold
	}), nil
}

// held reports whether this process holds a.
func (a *Account) held() bool { return len(a.hold) > 0 }

// lockPath names the lock by the auth key, as builds of before did, which
// held it while they were connected.
func (m *Manager) lockPath(a *Account) string {
	return filepath.Join(m.lockDir, a.keyID+".lock")
}

// holdIdle holds the accounts nobody holds until release, for what works on
// all of them; those this process holds already are its own to look after. It
// is ErrInUse when another process has one.
func (m *Manager) holdIdle() (release func(), err error) {
	var releases []func()
	release = func() {
		for _, r := range releases {
			r()
		}
	}
	for _, a := range m.Accounts() {
		r, err := m.tryHold(a)
		if err != nil {
			if a.held() {
				continue
			}
			release()
			return nil, fmt.Errorf("account %s: %w", a.ID, err)
		}
		releases = append(releases, r)
	}
	return release, nil
}

var errNotHeld = errors.New("account: the account is not held")
