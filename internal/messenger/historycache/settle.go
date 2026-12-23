// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"errors"
	"os"
	"runtime"
)

// ErrNotKept is Settle's answer where the cache goes with the page.
var ErrNotKept = errors.New("historycache: the cache is in memory only")

// Settle returns once what was committed is there whatever becomes of the
// client. A system keeps the writes of a program that was killed. A browser
// has some of them still on their way to the disk when a tab is closed: the
// last one of a transaction, which takes the journal away, SQLite does not
// sync, and with the journal back the transaction is undone. An fsync of any
// file puts there all that was done before it (web/store-worker.js).
func (c *Cache) Settle() error {
	if runtime.GOOS != "js" {
		return nil
	}
	if os.Getenv("KOMARUGRAM_STORE") != "disk" {
		return ErrNotKept
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	path := c.path + ".plain"
	if c.encrypted {
		path = c.path + ".secure"
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
