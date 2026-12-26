// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// The media of a message are known by the objects their keys belong to
// (model.MediaObject): media_refs says which messages reference which
// objects, and with what kind, so that the storage section can count the
// media of a chat and of a category, and so that the media no download
// can bring back are kept (docs/DATA_AND_STORAGE.md, "Protected media").
//
// A reference of source refMessage is a message as it is; one of
// refEdit, an earlier version of it the cache keeps (edits). A reference
// is protected when its message was deleted by Telegram and kept here, or
// is such an earlier version, kept while deleted messages were too:
// Telegram has neither any more, and their media may not download again. A
// protected object is never evicted.
const refsSchema = `
 CREATE TABLE IF NOT EXISTS media_refs(object TEXT NOT NULL,chat INTEGER NOT NULL,message INTEGER NOT NULL,source INTEGER NOT NULL,kind INTEGER NOT NULL,protected INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(object,chat,message,source)) WITHOUT ROWID;
 CREATE INDEX IF NOT EXISTS media_refs_message ON media_refs(chat,message);
 CREATE INDEX IF NOT EXISTS media_refs_protected ON media_refs(object) WHERE protected=1;`

const (
	refMessage = 0
	refEdit    = 1
)

// refsDone is the value of the kv key refsProgress once every message
// and edit kept before media_refs was has its references, and every
// medium its object.
const (
	refsProgress = "storage/refs"
	refsDone     = "done"
	refsBatch    = 500
)

// refs is what the cache knows of the protection of its media, read
// without its mutex: the media files evict under a mutex of their own,
// which never waits for the cache's.
type refs struct {
	// ready is set once the backfill is done: until then, which media are
	// protected is not known, and nothing is evicted.
	ready atomic.Bool
	// protected is the set of protected objects.
	protected atomic.Pointer[map[string]bool]
	// exempt is the chats whose media are kept for ever, and the objects
	// they reference (retention.go).
	exempt struct {
		sync.RWMutex
		chats   map[int64]bool
		objects map[string]bool
	}
}

// stays tells whether nothing but the user removes the medium of key: it is
// protected, or of a chat whose media are kept for ever.
func (r *refs) stays(key string) bool {
	if r.isProtected(key) {
		return true
	}
	r.exempt.RLock()
	defer r.exempt.RUnlock()
	return r.exempt.objects[model.MediaObject(key)]
}

// hold keeps the media of m from now on, when its chat's are kept for ever.
// It may run before m is saved: an object too many stays until the exempt are
// read again.
func (r *refs) hold(m *model.Message) {
	r.exempt.Lock()
	defer r.exempt.Unlock()
	if !r.exempt.chats[m.Key.ChatID] {
		return
	}
	for object := range objectsOf(m) {
		r.exempt.objects[object] = true
	}
}

// isProtected tells whether the medium of key may not be evicted: it is
// protected, or the references are not known yet.
func (r *refs) isProtected(key string) bool {
	if !r.ready.Load() {
		return true
	}
	p := r.protected.Load()
	return p != nil && (*p)[model.MediaObject(key)]
}

// objectsOf are the objects m references, each with the first kind met.
func objectsOf(m *model.Message) map[string]model.MediaKind {
	out := map[string]model.MediaKind{}
	m.EachMedia(func(key string, kind model.MediaKind) {
		object := model.MediaObject(key)
		if _, ok := out[object]; !ok {
			out[object] = kind
		}
	})
	return out
}

// refMessageTx records the objects m references, as source. A message's
// own references replace those it had; an edit's are added.
func refMessageTx(ctx context.Context, tx querier, m *model.Message, source int, protected bool) error {
	if source == refMessage {
		if _, err := tx.ExecContext(ctx, `DELETE FROM media_refs WHERE chat=? AND message=? AND source IN (0,2)`, m.Key.ChatID, m.Key.MessageID); err != nil {
			return err
		}
	}
	p := 0
	if protected {
		p = 1
	}
	for object, kind := range objectsOf(m) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO media_refs(object,chat,message,source,kind,protected) VALUES(?,?,?,?,?,?) ON CONFLICT DO UPDATE SET kind=excluded.kind,protected=max(protected,excluded.protected)`, object, m.Key.ChatID, m.Key.MessageID, source, kind, p); err != nil {
			return err
		}
	}
	return nil
}

// loadProtectedLocked reads the protected objects. It runs with mu held.
func (c *Cache) loadProtectedLocked() error {
	rows, err := c.db.Query(`SELECT DISTINCT object FROM media_refs WHERE protected=1`)
	if err != nil {
		return err
	}
	defer rows.Close()
	set := map[string]bool{}
	for rows.Next() {
		var object string
		if err := rows.Scan(&object); err != nil {
			return err
		}
		set[object] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	c.refs.protected.Store(&set)
	return nil
}

// ProtectedMedia tells whether the medium of key is protected: referenced
// by a message Telegram deleted that the cache keeps, or by an earlier
// version of an edited one.
func (c *Cache) ProtectedMedia(key string) bool {
	p := c.refs.protected.Load()
	return p != nil && (*p)[model.MediaObject(key)]
}

// backfillRefs gives the messages and edits kept before media_refs was
// their references, and the media their objects, in batches, letting the
// history have the cache between them. Until it is done nothing is
// evicted.
func (c *Cache) backfillRefs() {
	defer crash.Recover("historycache: media references", nil)
	for {
		select {
		case <-c.stop:
			return
		default:
		}
		done, err := c.refsBatch()
		if err != nil {
			log.Printf("historycache: media references: %v", err)
			return
		}
		if done {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// refsBatch does a batch of the backfill: messages by rowid, then edits,
// then the objects of the media in the table and in files.
func (c *Cache) refsBatch() (done bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return true, nil
	}
	b, err := c.getLocked(refsProgress)
	if err != nil {
		return false, err
	}
	stage, after := "messages", int64(0)
	if s := string(b); s == refsDone {
		return true, c.refsReadyLocked()
	} else if s != "" {
		var rest string
		stage, rest, _ = strings.Cut(s, ":")
		after, _ = strconv.ParseInt(rest, 10, 64)
	}
	next := func(stage string, last int64) error {
		return c.putLocked(refsProgress, []byte(stage+":"+strconv.FormatInt(last, 10)))
	}
	tx, err := c.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	ctx := context.Background()
	var query string
	switch stage {
	case "messages":
		query = `SELECT rowid, payload, deleted FROM messages WHERE rowid>? AND payload IS NOT NULL ORDER BY rowid LIMIT ?`
	case "edits":
		query = `SELECT rowid, payload, 0 FROM edits WHERE rowid>? ORDER BY rowid LIMIT ?`
	case "media":
		if _, err := c.objectsLocked(ctx, tx); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		if err := c.putLocked(refsProgress, []byte(refsDone)); err != nil {
			return false, err
		}
		return true, c.refsReadyLocked()
	default:
		return false, c.putLocked(refsProgress, nil)
	}
	rows, err := tx.QueryContext(ctx, query, after, refsBatch)
	if err != nil {
		return false, err
	}
	type row struct {
		payload []byte
		deleted int
	}
	var batch []row
	last := after
	for rows.Next() {
		var r row
		if err := rows.Scan(&last, &r.payload, &r.deleted); err != nil {
			rows.Close()
			return false, err
		}
		batch = append(batch, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	q := prepared(tx)
	for _, r := range batch {
		var m model.Message
		if json.Unmarshal(r.payload, &m) != nil {
			continue
		}
		var err error
		if stage == "edits" {
			err = refMessageTx(ctx, q, &m, refEdit, true)
		} else {
			err = refMessageTx(ctx, q, &m, refMessage, r.deleted == deletedKept)
		}
		if err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if len(batch) < refsBatch {
		if stage == "messages" {
			return false, next("edits", 0)
		}
		return false, next("media", 0)
	}
	return false, next(stage, last)
}

// objectsLocked gives the media in the table and in the index of files
// that have none their object and the kind their key tells.
func (c *Cache) objectsLocked(ctx context.Context, tx *sql.Tx) (int, error) {
	n := 0
	for _, table := range []string{"media", "media_files"} {
		column := "key"
		if table == "media_files" {
			column = "id"
		}
		rows, err := tx.QueryContext(ctx, `SELECT rowid, `+column+` FROM `+table+` WHERE object IS NULL`)
		if err != nil {
			return n, err
		}
		type row struct {
			rowid int64
			key   string
		}
		var all []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.rowid, &r.key); err != nil {
				rows.Close()
				return n, err
			}
			all = append(all, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return n, err
		}
		for _, r := range all {
			if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET object=?, kind=? WHERE rowid=?`, model.MediaObject(r.key), model.KindOfKey(r.key), r.rowid); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// refsReadyLocked reads the protected objects and lets eviction run.
func (c *Cache) refsReadyLocked() error {
	if err := c.loadProtectedLocked(); err != nil {
		return err
	}
	if !c.refs.ready.Swap(true) {
		c.mediaSlack = 0
		c.filesSlackReset.Store(true)
	}
	return nil
}

// Source 2 belongs only to a lookup. History replaces it, and eviction
// forgets it once neither the table nor a file holds the object.
const forgetLookup = `
 DELETE FROM media_refs WHERE source=2 AND object=old.object
 AND NOT EXISTS(SELECT 1 FROM media WHERE object=old.object)
 AND NOT EXISTS(SELECT 1 FROM media_files WHERE object=old.object);
 END;`
const storageSchema = `
 CREATE INDEX IF NOT EXISTS media_object ON media(object);
 CREATE INDEX IF NOT EXISTS files_object ON media_files(object);
 CREATE TRIGGER IF NOT EXISTS forget_media AFTER DELETE ON media BEGIN` + forgetLookup + `
 CREATE TRIGGER IF NOT EXISTS forget_file AFTER DELETE ON media_files BEGIN` + forgetLookup

// NoteMedia also runs on a hit in another chat. Never put search results
// into the contiguous message history. A medium saved before its kind was kept
// has it from now on.
func (c *Cache) NoteMedia(ctx context.Context, m *model.Message) {
	if m.Media == nil {
		return
	}
	id, kind := m.Media.ID, m.CachedKind(m.Media.ID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if kind != model.MediaUnknown {
		_, _ = c.db.ExecContext(ctx, `UPDATE media SET kind=? WHERE key=? AND kind=0`, kind, id)
	}
	if m.Key.ChatID == 0 || m.Key.MessageID == 0 {
		return
	}
	c.refs.hold(m)
	// A video's poster, noted first, does not tell that it is a video.
	_, _ = c.db.ExecContext(ctx, `INSERT INTO media_refs(object,chat,message,source,kind)
 SELECT ?,?,?,2,? WHERE NOT EXISTS(SELECT 1 FROM messages WHERE chat=? AND id=?)
 ON CONFLICT DO UPDATE SET kind=excluded.kind WHERE media_refs.kind IN (0,1) AND excluded.kind NOT IN (0,1)`,
		model.MediaObject(id), m.Key.ChatID, m.Key.MessageID, kind, m.Key.ChatID, m.Key.MessageID)
}

func (c *Cache) noteLookups(ctx context.Context, msgs []model.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errClosed
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := prepared(tx)
	for i := range msgs {
		m := &msgs[i]
		if m.Key.ChatID == 0 || m.Key.MessageID == 0 {
			continue
		}
		c.refs.hold(m)
		for object, kind := range objectsOf(m) {
			_, err = q.ExecContext(ctx, `INSERT OR IGNORE INTO media_refs(object,chat,message,source,kind)
 SELECT ?1,?2,?3,2,?4 WHERE NOT EXISTS(SELECT 1 FROM messages WHERE chat=?2 AND id=?3)
 AND (EXISTS(SELECT 1 FROM media WHERE object=?1) OR EXISTS(SELECT 1 FROM media_files WHERE object=?1))`,
				object, m.Key.ChatID, m.Key.MessageID, kind)
			if err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
