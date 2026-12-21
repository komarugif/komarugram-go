// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"

	"komarugram/internal/keylock"
	"komarugram/internal/messenger/securedb"
	"komarugram/internal/messenger/security"
	"komarugram/pkg/sealedfile"
)

// Protect and Unprotect run before the account manager visits inactive stores.
func (c *Cache) Protect() error   { return c.switchProtection(true) }
func (c *Cache) Unprotect() error { return c.switchProtection(false) }

func (c *Cache) switchProtection(encrypt bool) error {
	c.filesMu.Lock()
	defer c.filesMu.Unlock()
	c.mu.Lock()
	skip := c.closed || c.encrypted == encrypt
	c.mu.Unlock()
	if skip {
		return nil
	}
	f := c.mediaFiles
	if f != nil {
		f.operations.Lock()
		defer f.operations.Unlock()
		// Include chunks written through handles still held by a player.
		if err := f.flush(true); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	if f != nil {
		f.closeSegments()
		c.mediaFiles = nil
	}
	m := c.migration(encrypt)
	if err := m.prepare(); err != nil {
		return err
	}
	if err := c.db.Close(); err != nil {
		return err
	}
	c.db = nil
	if err := c.open(); err != nil {
		return err
	}
	return m.finish()
}

// ProtectFile switches an inactive account, including an interrupted switch.
func ProtectFile(path, dir, account string, p *security.Manager) error {
	return switchFile(path, dir, account, p, true)
}

// UnprotectFile runs while the old key is still available.
func UnprotectFile(path, dir, account string, p *security.Manager) error {
	return switchFile(path, dir, account, p, false)
}

// Offline cleanup and protection must never open the same inactive
// database for writing at the same time: it is locked by its path.
var offline keylock.Locks

func switchFile(path, dir, account string, p *security.Manager, encrypt bool) error {
	defer offline.Lock(path)()
	c := &Cache{path: path, mediaDir: dir, account: account, protection: p, encrypted: !encrypt}
	m := c.migration(encrypt)
	if _, err := os.Stat(m.source); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := os.Stat(m.target); err == nil {
		return m.finish()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var err error
	if encrypt {
		c.db, err = sql.Open("sqlite3", m.source)
	} else {
		c.db, err = securedb.Open(p, m.source, account)
	}
	if err != nil {
		return err
	}
	err = m.prepare()
	if closeErr := c.db.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return m.finish()
}

// The destination database is the commit record. Before its rename the
// source owns the old directory, even if the new one is already in place.
// After it, only cleanup may be repeated: never overwrite newer writes.
type mediaMigration struct {
	c                              *Cache
	encrypt                        bool
	source, target, dir, old, next string
}

func (c *Cache) migration(encrypt bool) mediaMigration {
	dir := c.mediaDir
	if dir == "" {
		dir = c.path + ".media"
	}
	dir = filepath.Clean(dir)
	source, target := c.path+".plain", c.path+".secure"
	if !encrypt {
		source, target = target, source
	}
	return mediaMigration{c: c, encrypt: encrypt, source: source, target: target, dir: dir, old: dir + ".rekey-old", next: dir + ".rekey-new"}
}

func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func (m mediaMigration) rollback() error {
	if _, err := os.Stat(m.old); err == nil {
		// Both directory renames may have completed before interruption.
		if _, err := os.Stat(m.dir); err == nil {
			if err := os.Rename(m.dir, m.next); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Rename(m.old, m.dir); err != nil {
			return err
		}
		if err := syncDir(filepath.Dir(m.dir)); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(m.next)
}

func (m mediaMigration) finish() error {
	if err := syncDir(filepath.Dir(m.target)); err != nil {
		return err
	}
	if err := os.RemoveAll(m.old); err != nil {
		return err
	}
	if err := syncDir(filepath.Dir(m.dir)); err != nil {
		return err
	}
	var err error
	if m.encrypt {
		err = removePlain(m.c.path)
	} else {
		err = removeSecure(m.c.path)
	}
	if err != nil {
		return err
	}
	return syncDir(filepath.Dir(m.source))
}

func (m mediaMigration) prepare() (err error) {
	if _, err := os.Stat(m.target); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = m.rollback(); err != nil {
		return err
	}
	stage := m.target + ".rekey"
	cleanStage := func() error {
		for _, suffix := range []string{"", "-journal", "-wal", "-shm", ".tmp"} {
			if err := os.Remove(stage + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	}
	if err = cleanStage(); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, m.rollback(), cleanStage())
		}
	}()
	if err = m.stage(stage); m.c.diskFull(err) && m.dropOrdinary() {
		if err = errors.Join(os.RemoveAll(m.next), cleanStage()); err == nil {
			err = m.stage(stage)
		}
	}
	if m.c.diskFull(err) {
		need, free, _ := SwitchRoom(m.c.path, m.encrypt)
		err = fmt.Errorf("%w: %w: %w", ErrFull, &security.RoomError{Need: need, Free: free}, err)
	}
	if err != nil {
		return err
	}
	if err = m.install(); err != nil {
		return err
	}
	return os.Rename(stage, m.target)
}

// dropOrdinary removes the files of the media the switch leaves behind
// before it is done, for the copies to have their room, and reports whether
// there were any. The index names files that are gone then, should the
// switch fail after all, which reading it finds.
func (m mediaMigration) dropOrdinary() bool {
	c := m.c
	progress, err := c.getLocked(refsProgress)
	if err != nil || string(progress) != refsDone {
		return false
	}
	f := &mediaFiles{c: c, dir: m.dir}
	if f.setKeys(!m.encrypt) != nil {
		return false
	}
	defer clear(f.key)
	defer clear(f.nameKey)
	rows, err := c.db.Query(`SELECT name,id,size FROM media_files WHERE object IS NOT NULL AND NOT EXISTS
 (SELECT 1 FROM media_refs WHERE media_refs.object=media_files.object AND protected=1)`)
	if err != nil {
		return false
	}
	defer rows.Close()
	dropped := 0
	for rows.Next() {
		var e mediaEntry
		if rows.Scan(&e.name, &e.id, &e.size) != nil || e.size <= 0 || e.name != f.nameOf(e.id) {
			continue
		}
		for k := range e.segments() {
			if os.Remove(f.pathOf(e.name, k)) == nil {
				dropped++
			}
		}
	}
	if dropped > 0 {
		log.Printf("historycache: the disk of %s is full: %d files of ordinary media make room for the switch of its protection", c.path, dropped)
	}
	return dropped > 0
}

func (m mediaMigration) install() error {
	if err := os.Rename(m.dir, m.old); err != nil {
		return err
	}
	if err := os.Rename(m.next, m.dir); err != nil {
		return err
	}
	return syncDir(filepath.Dir(m.dir))
}

func (m mediaMigration) stage(path string) (err error) {
	c := m.c
	var db *sql.DB
	if m.encrypt {
		if err = securedb.CopyEncrypted(c.db, path, c.account, c.protection); err != nil {
			return err
		}
		db, err = securedb.Open(c.protection, path, c.account)
	} else {
		if err = c.dropProtectedLocked(); err != nil {
			return err
		}
		if err = securedb.CopyPlain(c.db, path); err != nil {
			return err
		}
		db, err = sql.Open("sqlite3", path)
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err = os.MkdirAll(m.dir, 0700); err != nil {
		return err
	}
	if err = os.Mkdir(m.next, 0700); err != nil {
		return err
	}
	var files bool
	if err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='media_files')").Scan(&files); err != nil {
		return err
	}
	if files {
		if err = m.copyFiles(db); err != nil {
			return err
		}
	}
	return syncDir(m.next)
}

func (m mediaMigration) copyFiles(db *sql.DB) error {
	old := &mediaFiles{c: m.c, dir: m.dir}
	next := &mediaFiles{c: m.c, dir: m.next}
	if err := old.setKeys(!m.encrypt); err != nil {
		return err
	}
	defer clear(old.key)
	defer clear(old.nameKey)
	if err := next.setKeys(m.encrypt); err != nil {
		return err
	}
	defer clear(next.key)
	defer clear(next.nameKey)
	progress, err := m.c.getLocked(refsProgress)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Until the backfill finishes any file may be the only remaining copy.
	if string(progress) == refsDone {
		if _, err = tx.Exec(`DELETE FROM media_files WHERE object IS NOT NULL AND NOT EXISTS
 (SELECT 1 FROM media_refs WHERE media_refs.object=media_files.object AND protected=1)`); err != nil {
			return err
		}
	}
	rows, err := tx.Query("SELECT name,id,size,chunks FROM media_files")
	if err != nil {
		return err
	}
	defer rows.Close()
	var entries []mediaEntry
	var broken []string
	for rows.Next() {
		var e mediaEntry
		if err = rows.Scan(&e.name, &e.id, &e.size, &e.chunks); err != nil {
			return err
		}
		if e.name != old.nameOf(e.id) || e.size <= 0 || len(e.chunks) != (e.count()+7)/8 {
			// Another key's, or broken: no file of it can be read, and
			// opening the files drops it as well (load).
			broken = append(broken, e.name)
			continue
		}
		entries = append(entries, e)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, name := range broken {
		if _, err = tx.Exec("DELETE FROM media_files WHERE name=?", name); err != nil {
			return err
		}
	}
	buf := make([]byte, MediaChunk)
	defer clear(buf)
	lost := 0
	for i := range entries {
		e := &entries[i]
		name := next.nameOf(e.id)
		for k := range e.segments() {
			n, err := copySegment(old, next, e, name, k, buf)
			if err != nil {
				return fmt.Errorf("historycache: migrate segment %d: %w", k, err)
			}
			lost += n
		}
		if !slices.ContainsFunc(e.chunks, func(b byte) bool { return b != 0 }) {
			_, err = tx.Exec("DELETE FROM media_files WHERE name=?", e.name)
		} else {
			_, err = tx.Exec("UPDATE media_files SET name=?,chunks=? WHERE name=?", name, e.chunks, e.name)
		}
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if lost > 0 || len(broken) > 0 {
		log.Printf("historycache: switching the protection left behind %d chunks of media that could not be read and %d broken entries", lost, len(broken))
	}
	return nil
}

// lostChunk reports whether err says that what was read is gone, and not
// that it cannot be read just now. The map of chunks may be ahead of the
// files: a write cut short by a crash (docs/MEDIA_STORE.md), or the cache
// directory cleaned by the user. Giving up on one would leave the account
// locked for good, as every unlock runs the switch again. A disk that went
// away is not taken for it: the copy is written beside, and fails.
func lostChunk(err error) bool {
	var path *fs.PathError
	return errors.Is(err, sealedfile.ErrCorrupt) || errors.Is(err, fs.ErrNotExist) ||
		errors.As(err, &path) && path.Op == "read"
}

// copySegment copies the chunks of segment k that e lists, and forgets
// those that are lost, which it counts. The file is made with the first
// chunk read. Another error, to open the segment or to write its copy,
// stops the switch, which can be tried again: nothing is lost yet.
func copySegment(old, next *mediaFiles, e *mediaEntry, name string, k int, buf []byte) (lost int, err error) {
	start := k * segmentChunks
	end := min(start+segmentChunks, e.count())
	forget := func(i int) {
		if e.has(i) {
			e.chunks[i/8] &^= 1 << (i % 8)
			lost++
		}
	}
	first := start
	for first < end && !e.has(first) {
		first++
	}
	if first == end {
		return 0, nil
	}
	suffix := "/" + strconv.Itoa(k)
	src, err := sealedfile.Open(old.pathOf(e.name, k), old.key, e.name+suffix)
	if err == nil {
		defer src.Close()
		if src.Size() != e.segmentSize(k) || (src.Algorithm() == sealedfile.Plain) != (old.alg == sealedfile.Plain) {
			err = sealedfile.ErrCorrupt
		}
	}
	if err != nil {
		if !lostChunk(err) {
			return 0, err
		}
		for i := first; i < end; i++ {
			forget(i)
		}
		return lost, nil
	}
	path := next.pathOf(name, k)
	var dst *sealedfile.File
	defer func() {
		if dst != nil {
			err = errors.Join(err, dst.Close())
		}
	}()
	for i := first; i < end; i++ {
		if !e.has(i) {
			continue
		}
		data, err := src.ReadChunk(i-start, buf)
		if err != nil {
			if !lostChunk(err) {
				return lost, err
			}
			forget(i)
			continue
		}
		if dst == nil {
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return lost, err
			}
			if dst, err = sealedfile.Create(path, next.key, next.alg, src.Size(), name+suffix); err != nil {
				return lost, err
			}
		}
		if err = dst.WriteChunk(i-start, data); err != nil {
			return lost, err
		}
	}
	if dst == nil {
		return lost, nil
	}
	if err = dst.Sync(); err != nil {
		return lost, err
	}
	return lost, syncDir(filepath.Dir(path))
}
