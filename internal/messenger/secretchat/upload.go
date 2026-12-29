// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"errors"
	"sync/atomic"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"komarugram/internal/messenger/model"
)

type activeUpload struct {
	cancel context.CancelFunc
	done   atomic.Int64
	total  int64
}

func (i *Inbox) UploadStatus(key model.MessageKey) (model.UploadStatus, bool) {
	v, ok := i.uploads.Load(key)
	if !ok {
		return model.UploadStatus{}, false
	}
	u := v.(*activeUpload)
	return model.UploadStatus{Done: u.done.Load(), Total: u.total}, true
}

func (i *Inbox) CancelUpload(key model.MessageKey) {
	if v, ok := i.uploads.LoadAndDelete(key); ok {
		u := v.(*activeUpload)
		u.cancel()
	}
}

// stopUploads ends the uploads of a chat that closes.
func (i *Inbox) stopUploads(chat int) {
	dialog := model.SecretDialogID(chat)
	i.uploads.Range(func(key, _ any) bool {
		if k := key.(model.MessageKey); k.ChatID == dialog {
			i.CancelUpload(k)
		}
		return true
	})
}

var errUploadCancelled = errors.New("secret chat: upload cancelled")

// Reuse the Telegram upload ID and confirmed prefix across restarts. The
// bytes of an outbox entry are immutable. Never skip an unconfirmed part.
func (h *Handshake) upload(ctx context.Context, api fileAPI, chat, seq int, id int64, ref fileRef) (tg.InputEncryptedFileClass, error) {
	db := h.inbox.db
	var total int64
	err := db.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(length(body),0),(SELECT sum(length(body)) FROM secret_parts WHERE chat=? AND random=?),0) FROM secret_media WHERE chat=? AND random=?`, chat, id, chat, id).Scan(&total)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errUploadCancelled // deleted meanwhile
	}
	if err != nil {
		return nil, err
	}
	if total <= 0 || total > MaxFileSize || total%16 != 0 {
		return nil, ErrExchange
	}
	parts := int((total + PartSize - 1) / PartSize)
	key := model.MessageKey{ChatID: model.SecretDialogID(chat), MessageID: model.MessageID(seq + 1)}
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	u := &activeUpload{cancel: cancel, total: total}
	h.inbox.uploads.Store(key, u)
	file, err := func() (tg.InputEncryptedFileClass, error) {
		var fileID, stamp int64
		var next int
		err := db.QueryRowContext(work, "SELECT file,next,updated FROM secret_uploads WHERE chat=? AND random=?", chat, id).Scan(&fileID, &next, &stamp)
		if err != nil {
			if err := work.Err(); err != nil {
				return nil, err
			}
			fileID = 0 // from the start
		}
		if fileID == 0 || time.Since(time.Unix(stamp, 0)) > time.Hour || next > parts || next < 0 {
			fileID = randomID()
			next = 0
		}
		big := total > 10<<20
		hash := md5.New()
		u.done.Store(min(total, int64(next)*PartSize))
		for j := 0; j < parts; j++ {
			if big && j < next {
				continue
			}
			var data []byte
			if err := db.QueryRowContext(work, `SELECT COALESCE((SELECT body FROM secret_parts WHERE chat=? AND random=? AND part=?),substr(body,?,?)) FROM secret_media WHERE chat=? AND random=?`, chat, id, j, j*PartSize+1, PartSize, chat, id).Scan(&data); errors.Is(err, sql.ErrNoRows) {
				return nil, errUploadCancelled
			} else if err != nil {
				return nil, err
			}
			if int64(len(data)) != min(PartSize, total-int64(j)*PartSize) {
				return nil, ErrExchange
			}
			if !big {
				hash.Write(data)
			}
			if j < next {
				continue
			}
			var ok bool
			if big {
				ok, err = api.UploadSaveBigFilePart(work, &tg.UploadSaveBigFilePartRequest{FileID: fileID, FilePart: j, FileTotalParts: parts, Bytes: data})
			} else {
				ok, err = api.UploadSaveFilePart(work, &tg.UploadSaveFilePartRequest{FileID: fileID, FilePart: j, Bytes: data})
			}
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, ErrExchange
			}
			// Where to go on from after a restart: the upload does without it.
			_, _ = db.ExecContext(work, `INSERT INTO secret_uploads(chat,random,file,next,updated) VALUES(?,?,?,?,?)
 ON CONFLICT(chat,random) DO UPDATE SET file=excluded.file,next=excluded.next,updated=excluded.updated`, chat, id, fileID, j+1, time.Now().Unix())
			if err := work.Err(); err != nil {
				return nil, err
			}
			u.done.Store(min(total, int64(j+1)*PartSize))
		}
		if big {
			return &tg.InputEncryptedFileBigUploaded{ID: fileID, Parts: parts, KeyFingerprint: ref.fingerprint()}, nil
		}
		return &tg.InputEncryptedFileUploaded{ID: fileID, Parts: parts, MD5Checksum: hex.EncodeToString(hash.Sum(nil)), KeyFingerprint: ref.fingerprint()}, nil
	}()
	// Cancellation ends at the handoff to messages.sendEncryptedFile. Fill
	// the reserved sequence with its precomputed deletion on cancellation.
	if _, ok := h.inbox.uploads.LoadAndDelete(key); !ok {
		ctx, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer finish()
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		m := mutation{ctx: ctx, tx: tx, exchange: &exchange{Chat: Chat{ID: chat}}}
		if e = m.remove(id); e != nil {
			return nil, e
		}
		if e = tx.Commit(); e != nil {
			return nil, e
		}
		return nil, errUploadCancelled
	}
	return file, err
}

func (h *Handshake) forgetUpload(ctx context.Context, chat int, id int64, err error) {
	if err == nil || tgerr.Is(err, "FILE_PART_MISSING", "FILE_PARTS_INVALID", "FILE_ID_INVALID", "FILE_PART_INVALID") {
		_, _ = h.inbox.db.ExecContext(ctx, "DELETE FROM secret_uploads WHERE chat=? AND random=?", chat, id)
	}
}
