// SPDX-License-Identifier: Unlicense OR MIT

// Package filelock keeps processes that share files apart: the messenger with
// windows and the one in a terminal, two tabs of a browser. A lock is of a
// file of its own, not of the file it guards, which may be replaced.
package filelock

import (
	"context"
	"errors"
	"time"
)

// ErrHeld is Lock's answer when another process has the lock.
var ErrHeld = errors.New("held by another process")

// poll is how often Wait tries a lock another process has.
const poll = 10 * time.Millisecond

// Wait is Lock that waits for the lock until ctx ends. It is for a lock held
// for the length of a write.
func Wait(ctx context.Context, path string) (unlock func(), err error) {
	for {
		unlock, err := Lock(path)
		if !errors.Is(err, ErrHeld) {
			return unlock, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(poll):
		}
	}
}
