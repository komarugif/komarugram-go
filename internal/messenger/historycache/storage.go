// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"slices"
	"strings"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/securedb"
	"komarugram/internal/messenger/security"
)

// OfflineStorage avoids Open's migrations, indexing and background writers.
func OfflineStorage(ctx context.Context, path string, p *security.Manager, a *model.AccountStorage) error {
	secure := p != nil && p.Enabled()
	suffix := ".plain"
	if secure {
		suffix = ".secure"
	}
	if _, err := os.Stat(path + suffix); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if _, other := os.Stat(path + map[bool]string{true: ".plain", false: ".secure"}[secure]); errors.Is(other, os.ErrNotExist) {
				return nil
			}
		}
		return err
	}
	var db *sql.DB
	var err error
	if secure {
		db, err = securedb.OpenReadOnly(p, path+suffix, a.ID)
	} else {
		uri, e := securedb.FileURI(path+suffix, url.Values{"mode": {"ro"}})
		if e != nil {
			return e
		}
		db, err = sql.Open("sqlite3", uri)
	}
	if err != nil {
		return err
	}
	defer db.Close()
	return scanStorage(ctx, db, nil, a)
}

func (c *Cache) Storage(ctx context.Context, a *model.AccountStorage) error {
	c.filesMu.Lock()
	f := c.mediaFiles
	c.filesMu.Unlock()
	c.mu.Lock()
	db, closed := c.db, c.closed
	c.mu.Unlock()
	if closed {
		return errClosed
	}
	return scanStorage(ctx, db, f, a)
}

type storedObject struct {
	used int64
	// told is who told the kind (tell).
	told      teller
	busy      bool
	files     []*mediaEntry
	size      int64
	kind      model.MediaKind
	protected bool
	chats     []int64
}

// teller is who tells what an object is, by how much is known of it there.
type teller uint8

const (
	// tellsNothing is no one, or a preview's and an instant view's
	// message, which says where the medium is and not what it is.
	tellsNothing teller = iota
	// tellsRow is what a rendition was saved as.
	tellsRow
	// tellsLookup is a message the history lacks, by what was drawn of it.
	tellsLookup
	// tellsMessage is a message of the history.
	tellsMessage
)

// tell takes that object id is of kind k when by knows better than who told
// before. A story is one whoever says it.
func (o *storedObject) tell(id string, k model.MediaKind, by teller) {
	k = model.KindOf(id, k)
	switch k {
	case model.MediaUnknown:
		return
	case model.MediaWebPreview, model.MediaOther:
		by = tellsNothing
	}
	switch {
	case o.kind == model.MediaStory:
	case k == model.MediaStory, o.kind == model.MediaUnknown, by > o.told, by == o.told && k < o.kind:
		o.kind, o.told = k, by
	}
}

// settle names what nothing told of: a photo of Telegram's is one, a link's
// too.
func (o *storedObject) settle(id string) {
	if o.told == tellsNothing && o.kind != model.MediaStory && strings.HasPrefix(id, "photo/") {
		o.kind = model.MediaPhoto
	}
}

func (o *storedObject) add(t *model.StorageTotals) {
	t.Bytes += o.size
	if o.protected {
		t.Protected += o.size
	}
	if len(o.chats) > 1 {
		t.Shared += o.size
	}
	a := &t.Categories[o.kind.Category()]
	a.Bytes += o.size
	a.Count++
}

// Release the single database connection between batches. Count a Telegram
// object once, with all its renditions, even if a chat references it twice.
func scanStorage(ctx context.Context, db *sql.DB, f *mediaFiles, a *model.AccountStorage) error {
	objects := map[string]*storedObject{}
	if err := scanObjects(ctx, db, f, objects); err != nil {
		return err
	}
	return summarize(ctx, db, objects, a)
}

func scanObjects(ctx context.Context, db *sql.DB, f *mediaFiles, objects map[string]*storedObject) error {
	add := func(key string, n int64, k model.MediaKind, used int64, file *mediaEntry) {
		if n <= 0 && file == nil {
			return
		}
		id := model.MediaObject(key)
		o := objects[id]
		if o == nil {
			o = &storedObject{}
			objects[id] = o
		}
		o.size += n
		o.used = max(o.used, used)
		if file != nil {
			o.busy = o.busy || file.refs > 0
			o.files = append(o.files, file)
		}
		o.tell(id, k, tellsRow)
	}
	if f != nil {
		f.mu.Lock()
		for _, e := range f.entries {
			add(e.id, e.present, e.kind, e.used, e)
		}
		f.mu.Unlock()
	} else {
		rows, err := db.QueryContext(ctx, `SELECT id,size,chunks,kind,coalesce(used,0),name FROM media_files`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e mediaEntry
			if err = rows.Scan(&e.id, &e.size, &e.chunks, &e.kind, &e.used, &e.name); err != nil {
				return err
			}
			if e.size <= 0 || len(e.chunks) != (e.count()+7)/8 {
				continue
			}
			for i := range e.count() {
				if e.has(i) {
					e.present += e.chunkLen(i)
				}
			}
			add(e.id, e.present, e.kind, e.used, &e)
		}
		if err = rows.Err(); err != nil {
			return err
		}
	}
	const batch = 1024
	var last int64
	for {
		rows, err := db.QueryContext(ctx, `SELECT rowid,key,length(data),kind,coalesce(used,0) FROM media WHERE rowid>? ORDER BY rowid LIMIT ?`, last, batch)
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			var key string
			var size, used int64
			var k model.MediaKind
			if err = rows.Scan(&last, &key, &size, &k, &used); err != nil {
				rows.Close()
				return err
			}
			add(key, size, k, used, nil)
			n++
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if n < batch {
			break
		}
	}
	var id string
	var chat, msg, source int64
	for {
		rows, err := db.QueryContext(ctx, `SELECT object,chat,message,source,kind,protected FROM media_refs WHERE (object,chat,message,source)>(?,?,?,?) ORDER BY object,chat,message,source LIMIT ?`, id, chat, msg, source, batch)
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			var k model.MediaKind
			var protected bool
			if err = rows.Scan(&id, &chat, &msg, &source, &k, &protected); err != nil {
				rows.Close()
				return err
			}
			n++
			o := objects[id]
			if o == nil {
				continue
			}
			by := tellsMessage
			if source == 2 {
				by = tellsLookup
			}
			o.tell(id, k, by)
			o.protected = o.protected || protected
			if chat != 0 && (len(o.chats) == 0 || o.chats[len(o.chats)-1] != chat) {
				o.chats = append(o.chats, chat)
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if n < batch {
			break
		}
	}
	for id, o := range objects {
		o.settle(id)
	}
	return nil
}
func summarize(ctx context.Context, db *sql.DB, objects map[string]*storedObject, a *model.AccountStorage) error {
	chats := map[int64]*model.ChatStorage{}
	a.Items = make([]model.StorageItem, 0, len(objects))
	for id, o := range objects {
		if err := ctx.Err(); err != nil {
			return err
		}
		if o.size == 0 {
			continue
		}
		o.add(&a.StorageTotals)
		a.Items = append(a.Items, model.StorageItem{Key: model.StorageKey{Account: a.ID, Object: id}, Category: o.kind.Category(), Bytes: o.size, Protected: o.protected, Chats: o.chats})
		if len(o.chats) > 1 {
			a.Overlaps = append(a.Overlaps, model.StorageOverlap{Chats: o.chats, Bytes: o.size})
		}
		for _, id := range o.chats {
			c := chats[id]
			if c == nil {
				c = &model.ChatStorage{ID: id, Account: a.ID}
				chats[id] = c
			}
			o.add(&c.StorageTotals)
		}
	}
	exceptions, err := exceptionsOf(ctx, db)
	if err != nil {
		return err
	}
	if len(chats) > 0 || len(a.Names) > 0 || len(exceptions) > 0 {
		known, err := readChats(ctx, db)
		if err != nil {
			return err
		}
		for id, c := range chats {
			c.Title = known.titles[id]
			c.Rule, _ = known.rule(id)
		}
		for id := range a.Names {
			a.Names[id] = known.titles[id]
		}
		for id, keep := range exceptions {
			rule, _ := known.rule(id)
			a.Exceptions = append(a.Exceptions, model.StorageException{Chat: id, Title: known.titles[id], Rule: rule, Keep: keep})
		}
		slices.SortFunc(a.Exceptions, func(x, y model.StorageException) int {
			return cmp.Or(cmp.Compare(x.Title, y.Title), cmp.Compare(x.Chat, y.Chat))
		})
	}
	for _, o := range objects {
		if o.protected || slices.ContainsFunc(o.chats, func(chat int64) bool {
			keep, ok := exceptions[chat]
			return ok && keep == model.KeepForever
		}) {
			a.Held += o.size
		}
	}
	for _, c := range chats {
		a.Chats = append(a.Chats, *c)
	}
	slices.SortFunc(a.Chats, func(x, y model.ChatStorage) int {
		return cmp.Or(cmp.Compare(y.Bytes, x.Bytes), cmp.Compare(x.ID, y.ID))
	})
	return db.QueryRowContext(ctx, `SELECT page_count*page_size,freelist_count*page_size,
 (SELECT coalesce(sum(length(payload)),0) FROM messages),
 (SELECT coalesce(sum(length(block)),0) FROM message_text_data)
 FROM pragma_page_count,pragma_page_size,pragma_freelist_count`).Scan(&a.Database, &a.Reusable, &a.Messages, &a.Search)
}
