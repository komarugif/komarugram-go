// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"errors"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// The database can fail: a full disk, a row nobody can read. What must be
// written before a packet goes (the counters of the chat, the packet itself,
// the key of its file) is tried again, as a number used twice makes the peer
// close the chat. All else is optional, and never keeps a message back.

// databaseFault tells a failure of the database from one of the network or
// of the protocol.
func databaseFault(err error) bool {
	var e *sqlite3.Error
	var code sqlite3.ErrorCode
	return errors.As(err, &e) || errors.As(err, &code)
}

// persist does f, a transaction of its own, again if the database fails.
func persist(ctx context.Context, f func() error) error {
	for _, delay := range []time.Duration{50 * time.Millisecond, 250 * time.Millisecond} {
		err := f()
		if err == nil || !databaseFault(err) || !wait(ctx, delay) {
			return err
		}
	}
	return f()
}

func wait(ctx context.Context, delay time.Duration) bool {
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// The delays between the attempts at what waits in the database.
var firstRetry, lastRetry = time.Second, 5 * time.Minute

// backoff is the delay before the next attempt, zero after a success.
type backoff time.Duration

func (b *backoff) next() time.Duration {
	*b = backoff(min(max(2*time.Duration(*b), firstRetry), lastRetry))
	return time.Duration(*b)
}

// optional does f within the transaction of m, and undoes it alone if it
// fails. The error is one that ended the transaction itself.
func (m *mutation) optional(f func() error) error {
	if err := m.exec("SAVEPOINT optional"); err != nil {
		return err
	}
	saved := m.Stream
	if err := f(); err != nil {
		if m.Stream.Renewal != saved.Renewal {
			m.Stream.abandon()
		}
		m.Stream = saved
		// Some failures roll back the whole transaction. Nothing may be
		// written after that: it would be outside of any.
		if lost := m.exec("ROLLBACK TO optional"); lost != nil {
			return errors.Join(err, lost)
		}
	}
	return m.exec("RELEASE optional")
}
