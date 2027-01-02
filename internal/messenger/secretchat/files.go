// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"crypto/aes"
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/gotd/ige"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

// Attachment is the presentation part only. Keys, locations and file bytes
// never enter the conversation snapshot.
type Attachment struct {
	WebPage    *model.WebPreview `json:",omitempty"`
	Screenshot bool
	Kind       model.MessageKind
	Media      *model.MessageMedia
	Contact    *model.Contact
	Place      *model.Place
	Group      int64
}

type Upload struct {
	Attachment
	TTL            int // override in seconds for this file, zero inherits the chat timer
	ThumbW, ThumbH int
	Data           []byte
	Open           func() (io.ReadCloser, error)
	Prepare        func() (Upload, error)
	Sticker        *StickerDocument

	// Set by stage: the message the encrypted parts are kept for, and what
	// opens them.
	random int64
	sealed *fileRef
}

// Telegram sends public sticker documents by reference inside the layer.
type StickerDocument struct {
	ID, AccessHash int64
	DC             int
}

type fileRef struct {
	Sticker *StickerDocument
	Key, IV []byte
	Remote  *tg.EncryptedFile
}

type fileAPI interface {
	uploader.Client
	MessagesSendEncryptedFile(context.Context, *tg.MessagesSendEncryptedFileRequest) (tg.MessagesSentEncryptedMessageClass, error)
}

var _ fileAPI = (*tg.Client)(nil)

// Telegram uses this check value for the file key, separately from
// the encrypted message that carries the key and IV.
func (r fileRef) fingerprint() int {
	h := md5.New()
	h.Write(r.Key)
	h.Write(r.IV)
	sum := h.Sum(nil)
	return int(int32(binary.LittleEndian.Uint32(sum) ^ binary.LittleEndian.Uint32(sum[4:])))
}

func sealFile(data []byte) (fileRef, []byte, error) {
	if len(data) == 0 || len(data) > model.MaxMediaBytes {
		return fileRef{}, nil, ErrOperation
	}
	r := fileRef{Key: make([]byte, 32), IV: make([]byte, 32)}
	rand.Read(r.Key)
	rand.Read(r.IV)
	b, _ := aes.NewCipher(r.Key)
	plain := make([]byte, (len(data)+15)&^15)
	defer clear(plain)
	copy(plain, data)
	rand.Read(plain[len(data):])
	ciphertext := make([]byte, len(plain))
	ige.EncryptBlocks(b, r.IV, ciphertext, plain)
	return r, ciphertext, nil
}

func (r fileRef) valid(size int64) bool {
	if s := r.Sticker; s != nil {
		return size > 0 && size <= model.MaxMediaBytes && s.ID != 0 && s.DC > 0 && s.DC <= 1000 && r.Remote == nil && len(r.Key)+len(r.IV) == 0
	}
	if len(r.Key) != 32 || len(r.IV) != 32 || size <= 0 || size > MaxFileSize {
		return false
	}
	if f := r.Remote; f != nil {
		return f.ID != 0 && f.DCID > 0 && f.Size >= size && f.Size <= ((size+15)&^15) && int32(f.KeyFingerprint) == int32(r.fingerprint())
	}
	return true
}

func (m *mutation) storeAttachment(id int64, view Attachment, ref fileRef, body []byte) error {
	if view.Media != nil {
		view.Media.ID = fmt.Sprintf("secret/%d/%d", m.ID, id)
	}
	meta, err := json.Marshal(view)
	if err != nil {
		return err
	}
	defer clear(meta)
	loc, err := json.Marshal(ref)
	if err != nil {
		return err
	}
	defer clear(loc)
	if view.Media == nil {
		loc = nil
	}
	return m.exec("INSERT INTO secret_media(chat,random,metadata,location,body) VALUES(?,?,?,?,?)", m.ID, id, meta, loc, body)
}

// FileFetcher reads an encrypted file through the account's media DC.
type FileFetcher func(context.Context, int, tg.InputFileLocationClass, int64) ([]byte, error)

func (i *Inbox) Media(ctx context.Context, chat, local int, mediaID string, fetch FileFetcher) ([]byte, error) {
	seq := local
	if seq < 0 {
		seq = -seq
	}
	if seq <= 0 || chat == 0 {
		return nil, ErrOperation
	}
	var metadata, location, body []byte
	var random int64
	err := i.db.QueryRowContext(ctx, `SELECT a.random,a.metadata,a.location,a.body FROM secret_messages m
 JOIN secret_media a ON a.chat=m.chat AND a.random=m.random
 WHERE m.chat=? AND m.outgoing=? AND m.seq=? AND (m.expires=0 OR m.expires>?) AND (m.outgoing=1 OR m.ttl=0 OR m.seen=1)`,
		chat, local > 0, seq-1, time.Now().Unix()).Scan(&random, &metadata, &location, &body)
	if err != nil {
		return nil, err
	}
	defer clear(location)
	var a Attachment
	var r fileRef
	if json.Unmarshal(metadata, &a) != nil || a.Media == nil || a.Media.ID != mediaID || json.Unmarshal(location, &r) != nil || !r.valid(a.Media.Size) {
		return nil, ErrOperation
	}
	defer clear(r.Key)
	defer clear(r.IV)
	size := a.Media.Size
	if size > model.MaxMediaBytes {
		return nil, model.ErrMediaTooLarge
	}
	padded := (size + 15) &^ 15
	if r.Sticker != nil {
		if a.Kind != model.MessageSticker {
			return nil, ErrOperation
		}
		padded = size
	}
	if len(body) == 0 && local > 0 && r.Sticker == nil {
		reader, n, closeStream, err := i.Stream(ctx, chat, local, mediaID, nil)
		if err != nil {
			return nil, err
		}
		defer closeStream()
		data := make([]byte, n)
		if _, err := io.ReadFull(io.NewSectionReader(reader, 0, n), data); err != nil {
			clear(data)
			return nil, err
		}
		return data, nil
	}
	if len(body) == 0 {
		if fetch == nil {
			return nil, ErrNotReady
		}
		if s := r.Sticker; s != nil {
			body, err = fetch(ctx, s.DC, &tg.InputDocumentFileLocation{ID: s.ID, AccessHash: s.AccessHash}, size)
		} else if f := r.Remote; f != nil {
			body, err = fetch(ctx, f.DCID, &tg.InputEncryptedFileLocation{ID: f.ID, AccessHash: f.AccessHash}, padded)
		} else {
			return nil, ErrNotReady
		}
		if err != nil {
			return nil, err
		}
		if int64(len(body)) != padded {
			return nil, ErrOperation
		}
		// A concurrent delete must not recreate the file or complete a stale read.
		result, err := i.db.ExecContext(ctx, `UPDATE secret_media SET body=? WHERE chat=? AND random=? AND EXISTS
 (SELECT 1 FROM secret_messages WHERE chat=? AND random=? AND (expires=0 OR expires>?))`, body, chat, random, chat, random, time.Now().Unix())
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return nil, ErrOperation
		}
	}
	if int64(len(body)) != padded {
		return nil, ErrOperation
	}
	if r.Sticker != nil {
		return body, nil
	}
	b, _ := aes.NewCipher(r.Key)
	plain := make([]byte, len(body))
	ige.DecryptBlocks(b, r.IV, plain, body)
	clear(plain[size:])
	return plain[:size:size], nil
}

func (h *Handshake) sendFile(ctx context.Context, peer tg.InputEncryptedChat, seq int, id int64, packet, location []byte, silent bool) (tg.MessagesSentEncryptedMessageClass, error) {
	var r fileRef
	if json.Unmarshal(location, &r) != nil {
		return nil, ErrExchange
	}
	if r.Sticker != nil {
		return h.api.MessagesSendEncrypted(ctx, &tg.MessagesSendEncryptedRequest{Silent: silent, Peer: peer, RandomID: id, Data: packet})
	}
	api, ok := h.api.(fileAPI)
	if !ok {
		return nil, ErrUnsupported
	}
	if len(r.Key) != 32 || len(r.IV) != 32 {
		return nil, ErrExchange
	}
	defer clear(r.Key)
	defer clear(r.IV)
	var file tg.InputEncryptedFileClass
	if f := r.Remote; f != nil {
		file = &tg.InputEncryptedFile{ID: f.ID, AccessHash: f.AccessHash}
	} else {
		var err error
		file, err = h.upload(ctx, api, peer.ChatID, seq, id, r)
		if err != nil {
			h.forgetUpload(ctx, peer.ChatID, id, err)
			return nil, err
		}
	}
	sent, err := api.MessagesSendEncryptedFile(ctx, &tg.MessagesSendEncryptedFileRequest{Silent: silent, Peer: peer, RandomID: id, Data: packet, File: file})
	if err != nil {
		h.forgetUpload(ctx, peer.ChatID, id, err)
		return nil, err
	}
	result, ok := sent.(*tg.MessagesSentEncryptedFile)
	if !ok {
		return nil, ErrExchange
	}
	f, ok := result.File.(*tg.EncryptedFile)
	if !ok || int32(f.KeyFingerprint) != int32(r.fingerprint()) {
		return nil, ErrExchange
	}
	r.Remote = f
	updated, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	defer clear(updated)
	// The message has gone: at worst its file is uploaded once more, should
	// the peer ask for it again.
	ctx = context.WithoutCancel(ctx)
	if _, err := h.inbox.db.ExecContext(ctx, "UPDATE secret_media SET location=? WHERE chat=? AND random=?", updated, peer.ChatID, id); err == nil {
		h.forgetUpload(ctx, peer.ChatID, id, nil)
	}
	return sent, nil
}
