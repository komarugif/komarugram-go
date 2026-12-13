// SPDX-License-Identifier: Unlicense OR MIT

package account

import (
	"errors"
	"testing"
)

// The lock of an auth key is the origin's, not the tab's: a second taker,
// here in the same page, is refused at once while the first holds it, and
// gets it once it is let go. Another key's lock is apart. Run in a
// browser: Node has no Web Locks.
func TestLockFileExcludes(t *testing.T) {
	unlock, err := lockFile("/locks/1234abcd.lock")
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}
	if _, err := lockFile("/elsewhere/1234abcd.lock"); !errors.Is(err, errInUseByTab) {
		t.Fatalf("second lock of the key: %v, want errInUseByTab", err)
	}
	other, err := lockFile("/locks/feedface.lock")
	if err != nil {
		t.Fatalf("another key's lock: %v", err)
	}
	other()
	unlock()
	unlock() // a second unlock does nothing
	again, err := lockFile("/locks/1234abcd.lock")
	if err != nil {
		t.Fatalf("lock after unlock: %v", err)
	}
	again()
}

// Two connections of one account in one process are refused before the lock
// is asked for, and the account's lock refuses another tab's.
func TestRunClientRefusesHeldKey(t *testing.T) {
	m := &Manager{lockDir: "/locks"}
	unlock, err := lockFile("/locks/0badc0de.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	a := &Account{ID: "a", keyID: "0badc0de"}
	err = m.RunClient(t.Context(), a, nil, nil)
	if !errors.Is(err, ErrInUse) {
		t.Fatalf("RunClient on a held key: %v, want ErrInUse", err)
	}
}
