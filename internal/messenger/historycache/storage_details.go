// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/sealedfile"
)

// StorageDetails reads a page without acquiring a stream, starting the
// file store or updating last use. A missing thumbnail stays missing.
func (c *Cache) StorageDetails(ctx context.Context, keys []model.StorageKey, out map[model.StorageKey]model.StorageDetail) error {
	dir := c.MediaDir()
	c.mu.Lock()
	db, encrypted, closed := c.db, c.encrypted, c.closed
	c.mu.Unlock()
	if closed {
		return errClosed
	}
	f := &mediaFiles{c: c, dir: dir}
	if err := f.setKeys(encrypted); err != nil {
		return err
	}
	var root *os.Root
	if st, err := os.Lstat(dir); err == nil && st.IsDir() {
		root, _ = os.OpenRoot(dir)
		if root != nil {
			defer root.Close()
		}
	}
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		if key.Account != c.account {
			continue
		}
		d := messageDetail(ctx, db, key.Object)
		var data []byte
		// Prefer a complete small rendition over a stripped inline preview.
		if db.QueryRowContext(ctx, `SELECT data FROM media WHERE object=? AND length(data) BETWEEN 1 AND ? ORDER BY length(data) DESC LIMIT 1`, key.Object, smallMedia).Scan(&data) == nil {
			d.Preview = data
		} else if root != nil && len(d.Preview) == 0 {
			d.Preview = f.storedPreview(ctx, db, root, key.Object)
		}
		out[key] = d
	}
	return nil
}

func messageDetail(ctx context.Context, db *sql.DB, id string) model.StorageDetail {
	var d model.StorageDetail
	for _, q := range []string{
		`SELECT m.payload FROM media_refs r JOIN messages m ON m.chat=r.chat AND m.id=r.message WHERE r.object=? AND r.source=0 AND length(m.payload)<=1048576 LIMIT 2`,
		`SELECT m.payload FROM media_refs r JOIN edits m ON m.chat=r.chat AND m.id=r.message WHERE r.object=? AND r.source=1 AND length(m.payload)<=1048576 LIMIT 4`,
		`SELECT json_extract(CAST(a.payload AS TEXT),'$.Before') FROM media_refs r JOIN admin_log a ON a.chat=r.chat AND a.id=r.message WHERE r.object=? AND r.source=3 AND length(a.payload)<=1048576 LIMIT 4`,
	} {
		rows, err := db.QueryContext(ctx, q, id)
		if err != nil {
			continue
		}
		for rows.Next() {
			var b []byte
			var msg struct{ Media *model.MessageMedia }
			if rows.Scan(&b) != nil || json.Unmarshal(b, &msg) != nil || msg.Media == nil || model.MediaObject(msg.Media.ID) != id {
				continue
			}
			m := msg.Media
			d.Name = m.FileName
			if m.Title != "" {
				d.Name = m.Title
				if m.Performer != "" {
					d.Name = m.Performer + " — " + m.Title
				}
			}
			d.Preview = m.Preview
			if len(d.Preview) == 0 && m.Thumbnail != nil {
				d.Preview = m.Thumbnail.Preview
			}
			rows.Close()
			return d
		}
		rows.Close()
	}
	return d
}

// Only complete, bounded renditions in a single segment qualify. Reading
// directly also keeps eviction and the orphan collector out of browsing.
func (f *mediaFiles) storedPreview(ctx context.Context, db *sql.DB, root *os.Root, id string) []byte {
	var e mediaEntry
	if db.QueryRowContext(ctx, `SELECT id,name,size,chunks FROM media_files WHERE object=? AND size BETWEEN 1 AND 524288 ORDER BY size LIMIT 1`, id).Scan(&e.id, &e.name, &e.size, &e.chunks) != nil || e.name != f.nameOf(e.id) || len(e.chunks) != (e.count()+7)/8 {
		return nil
	}
	for i := range e.count() {
		if !e.has(i) {
			return nil
		}
	}
	path := filepath.Join(e.name[:2], e.name+"-0")
	if st, err := root.Lstat(path); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	file, err := sealedfile.OpenReadOnly(root, path, f.key, e.name+"/0")
	if err != nil {
		return nil
	}
	defer file.Close()
	if file.Size() != e.size || file.Algorithm() != f.alg {
		return nil
	}
	data := make([]byte, 0, e.size)
	for i := range e.count() {
		if ctx.Err() != nil {
			return nil
		}
		b, err := file.ReadChunk(i, nil)
		if err != nil {
			return nil
		}
		data = append(data, b...)
	}
	return data
}
