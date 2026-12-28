// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/securedb"
	"komarugram/internal/messenger/security"
	"komarugram/pkg/sealedfile"
)

// A cache another process writes can be read beside it: SQLite's locks keep
// the two apart, a page being read while the other process commits waits for
// it, and the other way round. Nothing of it is written, removed or tidied
// here: the database is opened for reading alone, so that a write no one
// thought of fails instead of damaging what the other process keeps.

// ErrReadOnly is a write to a cache opened by OpenReadOnly. It is an ErrFull:
// what stands on the cache goes on without what is not kept, as on a full
// disk.
var ErrReadOnly = fmt.Errorf("historycache: opened for reading: %w", ErrFull)

// readBusy is how many milliseconds a read waits for the other process's
// commit: a frame of the window may wait on it.
const readBusy = 300

// OpenReadOnly opens the cache of account for reading, which another process
// writes. It fails while that one commits, and where it has died in the middle
// of a commit, until the cache is opened for writing again.
func OpenReadOnly(path, dir, account string, protection *security.Manager) (*Cache, error) {
	c := &Cache{path: path, mediaDir: dir, account: account, protection: protection, readOnly: true, movingStarted: true, mediaBytes: -1, stop: make(chan struct{}), envIDs: map[model.RenderEnvironment]int64{}, heightLimits: defaultHeightLimits}
	c.encrypted = protection != nil && protection.Enabled()
	var err error
	if c.encrypted {
		c.db, err = securedb.OpenReadOnly(protection, c.databaseFile(), account)
	} else {
		if _, err = os.Stat(c.databaseFile()); err != nil {
			return nil, err
		}
		var uri string
		if uri, err = securedb.FileURI(c.databaseFile(), url.Values{"mode": {"ro"}}); err == nil {
			c.db, err = sql.Open("sqlite3", uri)
		}
	}
	if err != nil {
		return nil, err
	}
	c.db.SetMaxOpenConns(1)
	// Whether there is one to read shows only once something is read.
	_, err = c.db.Exec(fmt.Sprintf(`PRAGMA busy_timeout=%d; PRAGMA temp_store=memory`, readBusy))
	if err == nil {
		_, err = c.LastRow(context.Background())
	}
	if err != nil {
		c.db.Close()
		return nil, err
	}
	return c, nil
}

// ReadOnly reports whether the cache was opened by OpenReadOnly.
func (c *Cache) ReadOnly() bool { return c.readOnly }

// Version changes each time another process has written to the database.
func (c *Cache) Version(ctx context.Context) (v int64, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, errClosed
	}
	err = c.db.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&v)
	return v, err
}

// LastRow is the row of the message kept last for the first time.
func (c *Cache) LastRow(ctx context.Context) (row int64, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	err = c.db.QueryRowContext(ctx, `SELECT coalesce(max(rowid),0) FROM messages`).Scan(&row)
	return row, err
}

// KeptSince returns up to limit messages kept for the first time after row,
// in that order, and the row of the last: ones just come, and pages of a
// history read again alike.
func (c *Cache) KeptSince(ctx context.Context, row int64, limit int) (msgs []model.Message, last int64, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	last = row
	if err = c.db.QueryRowContext(ctx, `SELECT coalesce(max(rowid),?) FROM (SELECT rowid FROM messages WHERE rowid>? ORDER BY rowid LIMIT ?)`, row, row, limit).Scan(&last); err != nil {
		return nil, row, err
	}
	rows, err := c.db.QueryContext(ctx, `SELECT payload FROM messages WHERE rowid>? AND rowid<=? AND deleted=0 AND payload IS NOT NULL ORDER BY rowid`, row, last)
	if err != nil {
		return nil, row, err
	}
	if msgs, err = readMessages(rows); err != nil {
		return nil, row, err
	}
	return msgs, last, nil
}

// Between returns the messages of chat from low to high as they are now.
func (c *Cache) Between(ctx context.Context, chat int64, low, high int) ([]model.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rows, err := c.db.QueryContext(ctx, `SELECT payload FROM messages WHERE chat=? AND deleted!=1 AND id>=? AND id<=? ORDER BY id`, chat, low, high)
	if err != nil {
		return nil, err
	}
	return readMessages(rows)
}

// look finds medium id in the index as the other process left it, which it
// saves when a file is whole or let go of, and now and then. One it does not
// have is an entry without chunks, of size bytes, or nil for a size of 0.
func (f *mediaFiles) look(id string, size int64) (*mediaEntry, error) {
	e := &mediaEntry{id: id, name: f.nameOf(id), size: size}
	c := f.c
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errClosed
	}
	var kept int64
	err := c.db.QueryRow(`SELECT size, chunks, used, kind FROM media_files WHERE name=?`, e.name).Scan(&kept, &e.chunks, &e.used, &e.kind)
	c.mu.Unlock()
	switch {
	case errors.Is(err, sql.ErrNoRows):
		e.chunks = nil
	case err != nil:
		return nil, err
	case size > 0 && kept != size:
		e.chunks = nil
	default:
		e.size = kept
	}
	if e.size <= 0 || e.size > math.MaxInt64-MediaChunk {
		return nil, nil
	}
	if len(e.chunks) != (e.count()+7)/8 {
		if size <= 0 {
			return nil, nil
		}
		e.chunks = make([]byte, (e.count()+7)/8)
	}
	for i := range e.count() {
		if e.has(i) {
			e.present += e.chunkLen(i)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, errClosed
	}
	if old := f.entries[id]; old != nil && old.size == e.size {
		// Being read here already: it learns of the chunks that came.
		old.chunks, old.present = e.chunks, e.present
		e = old
	}
	f.entries[id] = e
	e.refs++
	return e, nil
}

// openSegment opens segment k of the medium named name: for reading alone in
// a cache that is.
func (f *mediaFiles) openSegment(name string, k int, context string) (*sealedfile.File, error) {
	path := f.pathOf(name, k)
	if !f.c.readOnly {
		return sealedfile.Open(path, f.key, context)
	}
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rel, err := filepath.Rel(f.dir, path)
	if err != nil {
		return nil, err
	}
	return sealedfile.OpenReadOnly(root, rel, f.key, context)
}
