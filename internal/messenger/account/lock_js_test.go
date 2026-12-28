// SPDX-License-Identifier: Unlicense OR MIT

package account

import (
	"errors"
	"testing"

	"komarugram/internal/filelock"
)

// The lock of an auth key is the origin's, not the tab's: a second taker,
// here in the same page, is refused at once while the first holds it, and
// gets it once it is let go. Another key's lock is apart. Run in a
// browser: Node has no Web Locks.
func TestLockFileExcludes(t *testing.T) {
	unlock, err := filelock.Lock("/locks/1234abcd.lock")
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}
	if _, err := filelock.Lock("/elsewhere/1234abcd.lock"); !errors.Is(err, filelock.ErrHeld) {
		t.Fatalf("second lock of the key: %v, want filelock.ErrHeld", err)
	}
	other, err := filelock.Lock("/locks/feedface.lock")
	if err != nil {
		t.Fatalf("another key's lock: %v", err)
	}
	other()
	unlock()
	unlock() // a second unlock does nothing
	again, err := filelock.Lock("/locks/1234abcd.lock")
	if err != nil {
		t.Fatalf("lock after unlock: %v", err)
	}
	again()
}

// The account's lock refuses the account to another tab.
func TestRunRefusesHeldKey(t *testing.T) {
	m := &Manager{lockDir: "/locks"}
	unlock, err := filelock.Lock("/locks/0badc0de.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	a := &Account{ID: "a", keyID: "0badc0de", hold: make(chan struct{}, 1)}
	err = m.Run(t.Context(), a, nil)
	if !errors.Is(err, ErrInUse) {
		t.Fatalf("Run on a held key: %v, want ErrInUse", err)
	}
}
