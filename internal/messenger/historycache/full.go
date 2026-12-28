// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/telegram/updates"
	"github.com/ncruces/go-sqlite3"

	"komarugram/internal/crash"
	"komarugram/internal/diskspace"
	"komarugram/internal/messenger/model"
)

// ErrFull is a write the disk had no room for, after ordinary media gave
// theirs. The database is as it was before it.
var ErrFull = errors.New("historycache: the disk is full")

const (
	// roomStep is the least ordinary media are asked to free at once, for
	// the writes that follow not to ask each again.
	roomStep = 32 << 20
	// smallRoomStep is the same of the small media in the database, which
	// leave free pages in it.
	smallRoomStep = 8 << 20
	// mediaReserve is the room left on the volume for messages: media are
	// not kept past it.
	mediaReserve = 64 << 20
	// roomPause is how long media are left alone after they gave room and
	// the write failed again: another program fills the disk.
	roomPause = 30 * time.Second
	// roomCheck is how long the free space of the volume is taken as read.
	roomCheck = 2 * time.Second
)

// fullDisk is what the cache knows of the room on its volume.
type fullDisk struct {
	// making lets one write at a time ask media for room.
	making sync.Mutex
	paused time.Time // guarded by making
	// full is set while writes find no room.
	full atomic.Bool
	// checked is when the free space was read, and scarce what it told.
	checked atomic.Int64
	scarce  atomic.Bool
	// simulated makes every write find the disk full (SimulateFull).
	simulated atomic.Bool

	mu     sync.Mutex
	notify func(full bool)
}

// OnFull sets the function told, on a goroutine of its own, when writes
// start to find no room on the disk, and when they find it again.
func (c *Cache) OnFull(notify func(full bool)) {
	c.disk.mu.Lock()
	defer c.disk.mu.Unlock()
	c.disk.notify = notify
}

// Full reports whether the last writes found no room on the disk.
func (c *Cache) Full() bool { return c.disk.full.Load() }

// SimulateFull makes the writes of the cache fail as on a full disk, or
// work again: for the tests of what stands on the cache.
func (c *Cache) SimulateFull(full bool) {
	c.disk.simulated.Store(full)
	c.disk.checked.Store(0)
}

// diskFull reports whether err is of a disk without room. SQLite's driver
// tells of one as of any failed write: it looks for the system's error where
// os.File wraps it (go-sqlite3 v0.35.5, vfs/os_unix.go), and drops it. A
// failed write on a volume with next to no room left is taken for one.
func (c *Cache) diskFull(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrFull) || errors.Is(err, sqlite3.FULL) || errors.Is(err, errNoSpace) || errors.Is(err, errQuota) {
		return true
	}
	if !errors.Is(err, sqlite3.IOERR) {
		return false
	}
	c.disk.checked.Store(0)
	return c.roomScarce()
}

// setFull keeps whether writes find no room, and tells of a change.
func (c *Cache) setFull(full bool) {
	if c.disk.full.Swap(full) == full {
		return
	}
	if full {
		log.Printf("historycache: the disk of %s is full: what comes is shown, and not kept", c.path)
	} else {
		log.Printf("historycache: the disk of %s has room again", c.path)
	}
	c.disk.mu.Lock()
	notify := c.disk.notify
	c.disk.mu.Unlock()
	if notify != nil {
		go func() {
			defer crash.Recover("historycache: full disk notice", nil)
			notify(full)
		}()
	}
}

// roomy runs write, a transaction that leaves nothing when it fails. On a
// full disk ordinary media give room for it, and it runs once more; ErrFull
// is what it returns when that was not enough. It runs without the locks of
// the cache held.
func (c *Cache) roomy(write func() error) error {
	if c.readOnly {
		return ErrReadOnly
	}
	run := func() error {
		if c.disk.simulated.Load() {
			return sqlite3.FULL
		}
		return write()
	}
	err := run()
	if c.diskFull(err) && c.makeRoom(0) {
		if err = run(); c.diskFull(err) {
			c.disk.making.Lock()
			c.disk.paused = time.Now().Add(roomPause)
			c.disk.making.Unlock()
		}
	}
	if c.diskFull(err) {
		c.setFull(true)
		if !errors.Is(err, ErrFull) {
			err = fmt.Errorf("%w: %w", ErrFull, err)
		}
		return err
	}
	// A small write may pass on a disk as good as full: it has room once
	// media may be kept again.
	if err == nil && c.disk.full.Load() && !c.roomScarce() {
		c.setFull(false)
	}
	return err
}

// roomScarce reports whether what is left on the volume is for messages.
func (c *Cache) roomScarce() bool {
	if c.disk.simulated.Load() {
		return true
	}
	now := time.Now().UnixNano()
	if at := c.disk.checked.Load(); at != 0 && now-at < int64(roomCheck) && now >= at {
		return c.disk.scarce.Load()
	}
	// Not known where the system does not tell: the writes tell then.
	free, total, ok := diskspace.Free(filepath.Dir(c.path))
	scarce := ok && free < min(mediaReserve, total/20)
	c.disk.scarce.Store(scarce)
	c.disk.checked.Store(now)
	return scarce
}

// mediaRoom reports whether a medium of size bytes may be kept: what is
// left on a disk as good as full is for messages, and older media give way
// to a newer.
func (c *Cache) mediaRoom(size int64) bool {
	if !c.roomScarce() {
		return true
	}
	if c.makeRoom(size) && !c.roomScarce() {
		return true
	}
	c.setFull(true)
	return false
}

// makeRoom frees size bytes at least, roomStep in any case, of ordinary
// media used longest ago, and reports whether anything was. Protected media
// stay, and those of chats kept for ever; all of them do while it is not known
// which they are.
func (c *Cache) makeRoom(size int64) bool {
	c.disk.making.Lock()
	defer c.disk.making.Unlock()
	if c.disk.simulated.Load() || time.Now().Before(c.disk.paused) {
		return false
	}
	size = max(size, roomStep)
	var freed int64
	if f, err := c.files(); err == nil {
		base, _, _ := diskspace.Volume(filepath.Dir(c.path))
		media, _, _ := diskspace.Volume(f.dir)
		if base == media {
			freed = f.free(size)
		}
	}
	if freed == 0 {
		freed = c.freeSmall(smallRoomStep)
	}
	c.disk.checked.Store(0)
	if freed == 0 {
		c.disk.paused = time.Now().Add(roomPause)
		return false
	}
	log.Printf("historycache: the disk of %s is full: %d bytes of media used longest ago make room", c.path, freed)
	return true
}

// free removes the files used longest ago, of those no one uses and that
// are not protected, until size bytes are free, and returns what they took.
func (f *mediaFiles) free(size int64) int64 {
	f.operations.RLock()
	defer f.operations.RUnlock()
	f.mu.Lock()
	var freed int64
	if !f.closed {
		var idle []*mediaEntry
		for _, e := range f.entries {
			if e.refs == 0 && !f.c.refs.stays(e.id) {
				idle = append(idle, e)
			}
		}
		sort.Slice(idle, func(i, j int) bool { return idle[i].used < idle[j].used })
		for _, e := range idle {
			if freed >= size {
				break
			}
			freed += e.present
			f.removeLocked(e)
		}
		f.slack = 0
	}
	f.mu.Unlock()
	if freed > 0 {
		// Without the index saved the files are missed when it is read.
		_ = f.flush(false)
	}
	return freed
}

// freeSmall drops the ordinary small media used longest ago, size bytes of
// them, whose pages the database writes to again, and returns what they
// took.
func (c *Cache) freeSmall(size int64) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.refs.ready.Load() {
		return 0
	}
	const ordinary = `object IS NOT NULL AND object NOT IN (` + heldObjects + `)`
	var freed int64
	rows, err := c.db.Query(`DELETE FROM media WHERE key IN (SELECT key FROM (SELECT key,SUM(length(data)) OVER (ORDER BY used,key) AS total FROM media WHERE `+ordinary+`) WHERE total<=?) RETURNING length(data)`, size)
	if err != nil {
		return 0
	}
	defer rows.Close()
	for rows.Next() {
		var n int64
		if rows.Scan(&n) == nil {
			freed += n
		}
	}
	c.mediaBytes, c.mediaSlack = -1, 0
	if rows.Err() != nil {
		return 0
	}
	return freed
}

// SwitchRoom tells what switching the protection of the cache at path needs
// on its volume, and what is there; ok is false where that is not known.
// The database is copied before the old one goes. The media kept are too,
// for which the ordinary ones, which go with the switch, make room.
func SwitchRoom(path string, encrypt bool) (need, free int64, ok bool) {
	source := path + ".secure"
	if encrypt {
		source = path + ".plain"
	}
	info, err := os.Stat(source)
	if err != nil {
		return 0, 0, false
	}
	free, _, ok = diskspace.Free(filepath.Dir(path))
	return info.Size() + info.Size()/10 + roomStep, free, ok
}

// The writes of the cache that matter: each makes room for itself on a full
// disk (roomy).

// SaveMessages keeps msgs, all or none; in a browser in batches, each all
// or none (saveMessages).
func (c *Cache) SaveMessages(ctx context.Context, msgs []model.Message) error {
	return c.roomy(func() error { return c.saveMessages(ctx, msgs) })
}

func (c *Cache) Delete(ctx context.Context, chat int64, ids []int) error {
	return c.roomy(func() error { return c.delete(ctx, chat, ids) })
}

// MarkDeleted keeps messages Telegram deleted in the history, marked
// Deleted, and returns them; chat 0 is the ids of every chat but channels,
// which share their ids. A message of a chat skip returns true for, or any
// when deleted messages are not kept, is deleted as by Delete.
func (c *Cache) MarkDeleted(ctx context.Context, chat int64, ids []int, skip func(chat int64) bool) (kept []model.Message, err error) {
	err = c.roomy(func() (e error) { kept, e = c.markDeletedOnce(ctx, chat, ids, skip); return })
	return kept, err
}

// Reconcile removes messages absent from an authoritative server interval,
// or keeps them marked deleted when deleted messages are kept.
// IDs touched by newer live updates must be included in keep by the caller.
func (c *Cache) Reconcile(ctx context.Context, chat int64, low, high int, keep []int) (removed []int, kept []model.Message, err error) {
	err = c.roomy(func() (e error) { removed, kept, e = c.reconcile(ctx, chat, low, high, keep); return })
	return removed, kept, err
}

func (c *Cache) Put(ctx context.Context, key string, value any) error {
	return c.roomy(func() error { return c.put(ctx, key, value) })
}

// PutAll is Put of each value by its key, in one transaction: thousands of
// them, as the stickers of a picker's sets, are written in one go and not
// one by one.
func (c *Cache) PutAll(ctx context.Context, values map[string]any) error {
	return c.roomy(func() error { return c.putAll(ctx, values) })
}

// AddSpan records low..high of chat as complete, joined with the spans it
// overlaps or touches, and returns the span that holds it now.
func (c *Cache) AddSpan(ctx context.Context, chat int64, low, high int) (span Span, err error) {
	return c.AddSpanSince(ctx, c.MarkOf(chat), low, high)
}

// AddSpanSince is AddSpan for messages saved after since: ErrCut once some of
// the chat's were cleared after it.
func (c *Cache) AddSpanSince(ctx context.Context, since Mark, low, high int) (span Span, err error) {
	err = c.roomy(func() (e error) { span, e = c.addSpan(ctx, since, low, high); return })
	return span, err
}

// AddVerified records low..high of chat as verified at chain, joined with
// the ranges of chain it overlaps or touches, and drops the chat's ranges
// of older chains; nothing, when the chat has a range of a newer one.
func (c *Cache) AddVerified(ctx context.Context, chat int64, low, high int, chain int64) error {
	return c.AddVerifiedSince(ctx, c.MarkOf(chat), low, high, chain)
}

// AddVerifiedSince is AddVerified for messages read or saved after since:
// ErrCut once some of the chat's were cleared after it.
func (c *Cache) AddVerifiedSince(ctx context.Context, since Mark, low, high int, chain int64) error {
	return c.roomy(func() error { return c.addVerified(ctx, since, low, high, chain) })
}

// NoteLookups attaches cached media, including inline previews and hits
// from other chats, without retaining an index of every search result.
func (c *Cache) NoteLookups(ctx context.Context, msgs []model.Message) error {
	return c.roomy(func() error { return c.noteLookups(ctx, msgs) })
}

func (c *Cache) SaveLocalMedia(ctx context.Context, key string, data []byte) error {
	return c.roomy(func() error { return c.saveLocalMedia(ctx, key, data) })
}

func (c *Cache) changeState(ctx context.Context, id int64, f func(*updates.State)) error {
	return c.roomy(func() error { return c.changeStateOnce(ctx, id, f) })
}
