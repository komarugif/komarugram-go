// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/securedb"
	"komarugram/internal/messenger/security"
)

// OfflineCleanup opens only an existing index. In particular it never
// starts migration, eviction, orphan collection or a Telegram session.
func OfflineCleanup(path, dir, id string, p *security.Manager, write bool, fn func(*Cache) error) error {
	defer offline.Lock(path)()
	// Its files, should fn open them (Sweep), move no media from the table.
	c := &Cache{path: path, account: id, mediaDir: dir, protection: p, encrypted: p != nil && p.Enabled(), mediaBudget: mediaBudget, mediaBytes: -1, movingStarted: true}
	file := c.databaseFile()
	info, err := os.Lstat(file)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || p != nil && p.Disabling() {
		return ErrBusy
	}
	if c.encrypted {
		open := securedb.OpenReadOnly
		if write {
			open = securedb.Open
		}
		c.db, err = open(p, file, id)
	} else {
		mode := "ro"
		if write {
			mode = "rw"
		}
		uri, e := securedb.FileURI(file, url.Values{"mode": {mode}})
		if e != nil {
			return e
		}
		c.db, err = sql.Open("sqlite3", uri)
	}
	if err != nil {
		return err
	}
	defer c.db.Close()
	defer func() {
		if c.mediaFiles != nil {
			c.mediaFiles.close()
		}
	}()
	c.db.SetMaxOpenConns(1)
	b, err := c.getLocked(refsProgress)
	if err != nil {
		return err
	}
	c.refs.ready.Store(string(b) == refsDone)
	return fn(c)
}
func (c *Cache) databaseFile() string {
	if c.encrypted {
		return c.path + ".secure"
	}
	return c.path + ".plain"
}

type Cleanup struct {
	account string
	db      os.FileInfo
	objects map[string]*storedObject
}

func (c *Cache) PlanCleanup(ctx context.Context, req model.CleanupRequest, activity *model.MediaActivity, total *model.CleanupPlan) (*Cleanup, error) {
	chats, ok := req.Accounts[c.account]
	if !ok || !c.refs.ready.Load() {
		return nil, ErrBusy
	}
	c.filesMu.Lock()
	f := c.mediaFiles
	c.filesMu.Unlock()
	c.mu.Lock()
	db, closed, path := c.db, c.closed, c.databaseFile()
	c.mu.Unlock()
	if closed {
		return nil, errClosed
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	items := map[string]*storedObject{}
	if err := scanObjects(ctx, db, f, items); err != nil {
		return nil, err
	}
	plan := &Cleanup{account: c.account, db: info, objects: map[string]*storedObject{}}
	for id, o := range items {
		if req.Objects != nil && !req.Objects[model.StorageKey{Account: c.account, Object: id}] {
			continue
		}
		if o.size == 0 || !req.Categories[o.kind.Category()] || strings.HasPrefix(id, "outbox/") {
			continue
		}
		if chats != nil {
			n := 0
			for _, chat := range o.chats {
				if chats[chat] {
					n++
				}
			}
			if n == 0 {
				continue
			}
			if n != len(o.chats) {
				total.Shared += o.size
				continue
			}
		}
		if o.busy || activity.Busy(id) {
			total.Busy += o.size
			continue
		}
		a := &total.Ordinary
		if o.protected {
			a = &total.Protected
		}
		a.Bytes += o.size
		a.Count++
		o.files = nil
		plan.objects[id] = o
	}
	return plan, nil
}

type Allocation func(string, os.FileInfo) (int64, bool)

func (c *Cache) RunCleanup(ctx context.Context, plan *Cleanup, activity *model.MediaActivity, include bool, allocated Allocation, progress func(int64), result *model.CleanupResult) error {
	c.mediaGate.Lock()
	defer c.mediaGate.Unlock()
	c.cleaning.Store(true)
	defer c.cleaning.Store(false)
	c.filesMu.Lock()
	defer c.filesMu.Unlock()
	f := c.mediaFiles
	if f != nil {
		f.operations.Lock()
		defer f.operations.Unlock()
		if err := f.flush(false); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.refs.ready.Load() || c.account != plan.account {
		return ErrBusy
	}
	path := c.databaseFile()
	info, err := os.Stat(path)
	if err != nil || !os.SameFile(info, plan.db) {
		return ErrBusy
	}
	items := map[string]*storedObject{}
	if err := scanObjects(ctx, c.db, f, items); err != nil {
		return err
	}
	if f == nil {
		dir := c.mediaDir
		if dir == "" {
			dir = c.path + ".media"
		}
		f = &mediaFiles{c: c, dir: dir}
		if err := f.setKeys(c.encrypted); err != nil {
			return err
		}
	}
	var ids []string
	for id, old := range plan.objects {
		if old.protected && !include {
			continue
		}
		o := items[id]
		if o == nil || o.busy || o.kind != old.kind || o.size != old.size || o.used != old.used || o.protected != old.protected || !slices.Equal(o.chats, old.chats) {
			result.Partial = true
			continue
		}
		ids = append(ids, id)
	}
	before, _ := allocated(path, info)
	start := result.Removed.Count
	defer func() {
		if result.Removed.Count == start {
			return
		}
		c.mediaBytes, c.mediaSlack = -1, 0
		c.epoch.Add(1)
		c.compactLocked()
		if st, e := os.Stat(path); e == nil {
			after, _ := allocated(path, st)
			result.Freed += before - after
		} else {
			result.Partial = true
		}
	}()
	for batch := range slices.Chunk(ids, 128) {
		if err := ctx.Err(); err != nil {
			return err
		}
		count := result.Removed.Count
		err := activity.Clear(batch, func(keys []string) error {
			return c.deleteObjects(ctx, f, keys, items, allocated, result)
		})
		if err != nil {
			return err
		}
		if result.Removed.Count-count != int64(len(batch)) {
			result.Partial = true
		}
		if progress != nil {
			progress(result.Removed.Count)
		}
	}
	return nil
}

// Commit the index first. If interrupted after commit, normal startup
// collects orphan segments. Never unlink a file still needed by a rollback.
func (c *Cache) deleteObjects(ctx context.Context, f *mediaFiles, keys []string, items map[string]*storedObject, allocated Allocation, result *model.CleanupResult) error {
	// The directory is in the user's cache, which they may have emptied:
	// then the index alone goes.
	var root *os.Root
	st, err := os.Lstat(f.dir)
	if err == nil && !st.IsDir() {
		return errors.New("invalid media directory")
	}
	if err == nil {
		if root, err = os.OpenRoot(f.dir); err == nil {
			defer root.Close()
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, id := range keys {
		if root == nil {
			break
		}
		for _, e := range items[id].files {
			if e.name != f.nameOf(e.id) {
				// Another key's: its name is not to be trusted with a
				// path. Opening the files collects what it left.
				continue
			}
			st, err := root.Lstat(e.name[:2])
			if err != nil && !errors.Is(err, os.ErrNotExist) || err == nil && !st.IsDir() {
				return errors.New("invalid segment directory")
			}
		}
	}
	index := func() error {
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, id := range keys {
			for _, q := range []string{"DELETE FROM media WHERE object=?", "DELETE FROM media_files WHERE object=?"} {
				if _, err := tx.ExecContext(ctx, q, id); err != nil {
					return err
				}
			}
		}
		return tx.Commit()
	}
	files := func() {
		for _, id := range keys {
			for _, e := range items[id].files {
				f.mu.Lock()
				e.closeFiles()
				if f.entries[e.id] != nil {
					delete(f.entries, e.id)
					f.bytes -= e.present
				}
				f.slack = 0
				f.mu.Unlock()
				if root == nil || e.name != f.nameOf(e.id) {
					continue
				}
				for k := range e.segments() {
					name := filepath.Join(e.name[:2], e.name+"-"+strconv.Itoa(k))
					st, err := root.Lstat(name)
					if errors.Is(err, os.ErrNotExist) {
						continue
					}
					if err != nil || !st.Mode().IsRegular() {
						result.Partial = true
						continue
					}
					n, _ := allocated(filepath.Join(f.dir, name), st)
					if root.Remove(name) != nil {
						result.Partial = true
						continue
					}
					result.Freed += n
				}
			}
		}
	}
	err = index()
	if c.diskFull(err) {
		// The index has no room even to shrink, on the disk the user clears
		// for want of it: the files go first. It names files that are gone
		// should this end here, which reading it finds.
		files()
		err = index()
	}
	if err != nil {
		return err
	}
	files()
	for _, id := range keys {
		result.Removed.Count++
		result.Removed.Bytes += items[id].size
	}
	return nil
}
