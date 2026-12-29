// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gotd/ige"
	"github.com/gotd/td/tg"
)

// 4000 ordinary Telegram upload parts. Keep the byte count representable
// in the signed 32-bit document constructor understood by older peers.
const PartSize = 512 << 10
const MaxFileSize = 4000 * PartSize

// IGE continues with the last ciphertext and plaintext blocks. Checkpoints
// are sensitive and belong only in the protected database.
func continuation(ciphertext, plain []byte) []byte {
	v := make([]byte, 32)
	copy(v, ciphertext[len(ciphertext)-16:])
	copy(v[16:], plain[len(plain)-16:])
	return v
}

// stage encrypts the files of a message to be queued into the protected
// database, each under the number its message will have. drop removes the
// parts of those that were not queued after all; after a crash Resume does.
func (i *Inbox) stage(ctx context.Context, chat int, files []Upload) (out []Upload, drop func(), err error) {
	drop = func() {
		for _, u := range out {
			if u.sealed == nil {
				continue
			}
			clear(u.sealed.Key)
			clear(u.sealed.IV)
			_, _ = i.db.ExecContext(context.WithoutCancel(ctx), `DELETE FROM secret_parts WHERE chat=? AND random=? AND NOT EXISTS
 (SELECT 1 FROM secret_media WHERE chat=? AND random=?)`, chat, u.random, chat, u.random)
		}
	}
	for _, u := range files {
		prepared := u.Prepare != nil
		if prepared {
			if u, err = u.Prepare(); err != nil {
				return out, drop, err
			}
		}
		if u.Media == nil || u.Sticker != nil {
			out = append(out, u)
			continue
		}
		size := u.Media.Size
		if size <= 0 || size > MaxFileSize || u.Open == nil && int64(len(u.Data)) != size {
			return out, drop, refused(fmt.Sprintf("invalid file size: %d bytes, %d read", size, len(u.Data)))
		}
		var src io.ReadCloser = io.NopCloser(bytes.NewReader(u.Data))
		if u.Open != nil {
			if src, err = u.Open(); err != nil {
				return out, drop, err
			}
		}
		ref := fileRef{Key: make([]byte, 32), IV: make([]byte, 32)}
		u.random, u.sealed = randomID(), &ref
		out = append(out, u)
		err = i.sealParts(ctx, chat, u.random, ref, src, size)
		src.Close()
		if prepared {
			// Made for this message alone, and encrypted now.
			clear(u.Data)
		}
		out[len(out)-1].Data = nil
		if err != nil {
			return out, drop, err
		}
	}
	return out, drop, nil
}

func (i *Inbox) sealParts(ctx context.Context, chat int, id int64, ref fileRef, src io.Reader, size int64) error {
	rand.Read(ref.Key)
	rand.Read(ref.IV)
	block, _ := aes.NewCipher(ref.Key)
	plain, body := make([]byte, PartSize), make([]byte, PartSize)
	defer clear(plain)
	iv := ref.IV
	for part := 0; size > 0; part++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := int(min(size, PartSize))
		padded := (n + 15) &^ 15
		if _, err := io.ReadFull(src, plain[:n]); err != nil {
			return err
		}
		rand.Read(plain[n:padded])
		ige.EncryptBlocks(block, iv, body[:padded], plain[:padded])
		if err := persist(ctx, func() error {
			_, err := i.db.ExecContext(ctx, "INSERT INTO secret_parts(chat,random,part,iv,body) VALUES(?,?,?,?,?)", chat, id, part, iv, body[:padded])
			return err
		}); err != nil {
			return err
		}
		iv = continuation(body[:padded], plain[:padded])
		size -= int64(n)
	}
	if n, err := src.Read(plain[:1]); n != 0 || err != io.EOF {
		return refused("the file changed while it was read")
	}
	return nil
}

// FetchPart receives ciphertext only. The reader never registers a cloud
// document, file path or cache entry.
type FetchPart func(ctx context.Context, dc int, loc *tg.InputEncryptedFileLocation, offset int64) ([]byte, error)

type partReader struct {
	mu           sync.Mutex
	ctx          context.Context
	cancel       context.CancelFunc
	i            *Inbox
	chat         int
	random, size int64
	ref          fileRef
	fetch        FetchPart
	legacy       bool
	index        int
	plain        []byte
}

func (i *Inbox) Stream(ctx context.Context, chat, local int, mediaID string, fetch FetchPart) (io.ReaderAt, int64, func(), error) {
	seq := local
	if seq < 0 {
		seq = -seq
	}
	if seq <= 0 || chat == 0 {
		return nil, 0, nil, ErrOperation
	}
	r := &partReader{i: i, chat: chat, index: -1, fetch: fetch}
	var meta, location []byte
	err := i.db.QueryRowContext(ctx, `SELECT a.random,a.metadata,a.location,COALESCE(length(a.body),0)>0 FROM secret_messages m JOIN secret_media a ON a.chat=m.chat AND a.random=m.random
 WHERE m.chat=? AND m.outgoing=? AND m.seq=? AND (m.expires=0 OR m.expires>?) AND (m.outgoing=1 OR m.ttl=0 OR m.seen=1)`, chat, local > 0, seq-1, time.Now().Unix()).Scan(&r.random, &meta, &location, &r.legacy)
	if err != nil {
		return nil, 0, nil, err
	}
	defer clear(location)
	var a Attachment
	if json.Unmarshal(meta, &a) != nil || a.Media == nil || a.Media.ID != mediaID || json.Unmarshal(location, &r.ref) != nil || r.ref.Sticker != nil || !r.ref.valid(a.Media.Size) {
		return nil, 0, nil, ErrOperation
	}
	r.ctx, r.cancel = context.WithCancel(ctx)
	r.size = a.Media.Size
	return r, r.size, r.close, nil
}

func (r *partReader) close() {
	r.cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.ref.Key)
	clear(r.ref.IV)
	clear(r.plain)
}

func (r *partReader) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if off < 0 {
		return 0, ErrOperation
	}
	n := 0
	for len(p) > 0 {
		if off >= r.size {
			return n, io.EOF
		}
		if err := r.ctx.Err(); err != nil {
			return n, err
		}
		var live bool
		err := r.i.db.QueryRowContext(r.ctx, "SELECT EXISTS(SELECT 1 FROM secret_messages WHERE chat=? AND random=? AND (expires=0 OR expires>?))", r.chat, r.random, time.Now().Unix()).Scan(&live)
		if err != nil {
			return n, err
		}
		if !live {
			return n, ErrOperation
		}
		part := int(off / PartSize)
		if part != r.index {
			if err := r.load(part); err != nil {
				return n, err
			}
		}
		count := copy(p, r.plain[off%PartSize:])
		n += count
		off += int64(count)
		p = p[count:]
	}
	return n, nil
}

func (r *partReader) load(target int) error {
	var iv, body []byte
	read := func(part int) error {
		return r.i.db.QueryRowContext(r.ctx, "SELECT iv,body FROM secret_parts WHERE chat=? AND random=? AND part=?", r.chat, r.random, part).Scan(&iv, &body)
	}
	block, _ := aes.NewCipher(r.ref.Key)
	err := read(target)
	start := target
	if errors.Is(err, sql.ErrNoRows) {
		// A seek ahead still needs the chain up to the requested point.
		if err := r.i.db.QueryRowContext(r.ctx, "SELECT COALESCE(MAX(part),-1) FROM secret_parts WHERE chat=? AND random=? AND part<?", r.chat, r.random, target).Scan(&start); err != nil {
			return err
		}
		if start < 0 {
			iv = r.ref.IV
			start = 0
			body = nil
		} else if err := read(start); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	for part := start; part <= target; part++ {
		off := int64(part) * PartSize
		n := int(min(PartSize, r.size-off))
		if len(iv) != 32 || n <= 0 {
			return ErrOperation
		}
		if body == nil {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			if r.legacy {
				err = r.i.db.QueryRowContext(r.ctx, "SELECT substr(body,?,?) FROM secret_media WHERE chat=? AND random=?", off+1, PartSize, r.chat, r.random).Scan(&body)
				if err != nil {
					return err
				}
			} else {
				f := r.ref.Remote
				if f == nil || r.fetch == nil {
					return ErrNotReady
				}
				body, err = r.fetch(r.ctx, f.DCID, &tg.InputEncryptedFileLocation{ID: f.ID, AccessHash: f.AccessHash}, off)
				if err != nil {
					return err
				}
			}
			if len(body) != (n+15)&^15 {
				return ErrOperation
			}
			result, err := r.i.db.ExecContext(r.ctx, `INSERT INTO secret_parts(chat,random,part,iv,body)
 SELECT chat,random,?,?,? FROM secret_messages WHERE chat=? AND random=? AND (expires=0 OR expires>?)
 ON CONFLICT(chat,random,part) DO UPDATE SET body=excluded.body,iv=excluded.iv`, part, iv, body, r.chat, r.random, time.Now().Unix())
			if err != nil {
				return err
			}
			if rows, err := result.RowsAffected(); err != nil || rows != 1 {
				return ErrOperation
			}
		}
		if len(body) != (n+15)&^15 {
			return ErrOperation
		}
		plain := make([]byte, len(body))
		ige.DecryptBlocks(block, iv, plain, body)
		if part == target {
			clear(r.plain)
			r.plain = plain[:n]
			r.index = part
			return nil
		}
		iv = continuation(body, plain)
		clear(plain)
		body = nil
	}
	return ErrOperation
}
