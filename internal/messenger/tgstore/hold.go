// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"sync"
)

// storeHold is the store's hold of its account: see Store.Hold.
type storeHold struct {
	mu      sync.Mutex
	release func()
	closed  bool
}

// Hold has the store hold its account, which take takes for it, unless it does
// already. It is held from before Configure opens the cache until Close has
// closed it, whether the account is connected or not: what the store keeps in
// memory is written to the cache without a connection too.
func (s *Store) Hold(take func() (release func(), err error)) error {
	h := &s.hold
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("tgstore: the store is closed")
	}
	if h.release != nil {
		return nil
	}
	release, err := take()
	if err != nil {
		return err
	}
	h.release = release
	return nil
}

// LetGo lets go of the account while the store has no cache open: it was not
// opened after all.
func (s *Store) LetGo() {
	if s.Cache() == nil {
		s.hold.letGo(false)
	}
}

func (h *storeHold) close() { h.letGo(true) }

func (h *storeHold) letGo(closed bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = h.closed || closed
	if h.release != nil {
		h.release()
		h.release = nil
	}
}
