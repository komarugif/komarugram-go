// SPDX-License-Identifier: Unlicense OR MIT

package keylock

import (
	"sync"
	"testing"
)

// One name is held by one at a time, another does not wait for it, and a
// name no one uses is forgotten.
func TestLocks(t *testing.T) {
	var l Locks
	held := l.Lock("a")
	l.Lock("b")() // Would hang on a lock they share.
	n := 0
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			defer l.Lock("a")()
			n++
		})
	}
	if n != 0 {
		t.Fatal("a held name was taken")
	}
	held()
	wg.Wait()
	if n != 20 || len(l.locks) != 0 {
		t.Fatal(n, len(l.locks))
	}
}
