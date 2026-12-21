// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"

	"komarugram/internal/crash"
	"komarugram/internal/diskspace"
	"komarugram/internal/messenger/model"
)

// ErrBusy is returned, at once, by the reads a window makes in a frame
// while the cache is compacted: they would wait for it, and the window
// would hang.
var ErrBusy = errors.New("historycache: compacting")

// compaction is the cache's Compaction, and the function told when it
// changes.
type compaction struct {
	mu     sync.Mutex
	state  model.Compaction
	notify func()
}

// Compaction tells where the compaction of the cache stands. It does not
// wait for the cache.
func (c *Cache) Compaction() model.Compaction {
	c.compaction.mu.Lock()
	defer c.compaction.mu.Unlock()
	return c.compaction.state
}

// OnCompaction sets the function told, on a goroutine of its own, when the
// compaction of the cache starts and when it ends.
func (c *Cache) OnCompaction(notify func()) {
	c.compaction.mu.Lock()
	defer c.compaction.mu.Unlock()
	c.compaction.notify = notify
}

// setCompaction changes the compaction's state and tells of it. It runs
// with mu held: the function told is called on another goroutine, and may
// read the state at once, which takes no lock of the cache's.
func (c *Cache) setCompaction(change func(*model.Compaction)) {
	c.compaction.mu.Lock()
	change(&c.compaction.state)
	notify := c.compaction.notify
	c.compaction.mu.Unlock()
	if notify != nil {
		go func() {
			defer crash.Recover("historycache: compaction notice", nil)
			notify()
		}()
	}
}

// lockUnlessCompacting takes mu, unless the cache is being compacted: then
// it returns false at once. A read a window makes in a frame takes the
// cache so.
func (c *Cache) lockUnlessCompacting() bool {
	c.compaction.mu.Lock()
	running := c.compaction.state.Running
	c.compaction.mu.Unlock()
	if running || c.cleaning.Load() {
		return false
	}
	c.mu.Lock()
	return true
}

// compact gives back to the disk the pages the database has free past
// compactFree, those of the media moved to files above all: once, rewriting
// it with auto_vacuum=INCREMENTAL (VACUUM), so that the free pages of later
// can be given back without rewriting it. The cache is held for all that
// time, seconds for a large one; Compaction tells of it meanwhile.
func (c *Cache) compact() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.compactLocked()
}
func (c *Cache) compactLocked() {
	if c.closed {
		return
	}
	var auto, free, page int64
	if c.db.QueryRow(`PRAGMA auto_vacuum`).Scan(&auto) != nil ||
		c.db.QueryRow(`PRAGMA freelist_count`).Scan(&free) != nil ||
		c.db.QueryRow(`PRAGMA page_size`).Scan(&page) != nil || free*page < compactFree {
		return
	}
	pages := c.pageCount()
	if !c.compactRoom(pages*page, free*page, auto != 2) {
		return
	}
	c.setCompaction(func(s *model.Compaction) { s.Running = true })
	if auto == 2 {
		_, _ = c.db.Exec(`PRAGMA incremental_vacuum`)
	} else {
		c.vacuumLocked()
	}
	freed := max(0, pages-c.pageCount()) * page
	c.setCompaction(func(s *model.Compaction) { s.Running, s.Done, s.Freed = false, s.Done+1, freed })
}

// compactRoom reports whether the disk has the room compacting takes: the
// database written again, in a temporary file and in its journal, by
// VACUUM; the pages moved, in its journal, by the incremental one, which
// frees them after. Without it the pages stay the database's, to be written
// to, until the next compaction.
func (c *Cache) compactRoom(size, freed int64, whole bool) bool {
	need, dirs := min(size, freed), []string{filepath.Dir(c.path)}
	if whole {
		need = size
		dirs = append(dirs, os.TempDir())
	}
	volumes := map[string]int64{}
	for _, dir := range dirs {
		id, _, free := diskspace.Volume(dir)
		if id == "" {
			continue
		}
		volumes[id] += need
		if free < volumes[id]+roomStep {
			log.Printf("historycache: %s is not compacted: %d bytes free, %d needed", c.path, free, volumes[id]+roomStep)
			return false
		}
	}
	return true
}

// pageCount is the number of pages of the database, 0 when not known.
func (c *Cache) pageCount() int64 {
	var n int64
	_ = c.db.QueryRow(`PRAGMA page_count`).Scan(&n)
	return n
}

// compactFree is the free space of the database worth giving back.
const compactFree = 32 << 20

// vacuumLocked rewrites the database with auto_vacuum=INCREMENTAL. VACUUM
// builds the copy in a temporary database, which temp_store=memory keeps in
// SQLite's memory: 256 MB a connection, and a cache larger than that made
// SQLite run out of it, which its driver turns into a panic. The copy goes
// to a temporary file instead, which the encrypted database's VFS seals
// with a key of its own, and the connection keeps its other temporary
// tables in memory again after.
func (c *Cache) vacuumLocked() {
	ctx := context.Background()
	conn, err := c.db.Conn(ctx)
	if err != nil {
		return
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA temp_store=FILE`); err != nil {
		return
	}
	defer conn.ExecContext(ctx, `PRAGMA temp_store=MEMORY`)
	_, _ = conn.ExecContext(ctx, `PRAGMA auto_vacuum=INCREMENTAL; VACUUM`)
}
