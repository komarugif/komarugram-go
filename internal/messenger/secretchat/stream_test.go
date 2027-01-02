// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"bytes"
	"context"
	"crypto/aes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gotd/ige"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

type partServer struct {
	*endpoint
	f         *os.File
	fileID    int64
	next      int
	interrupt bool
	stop      func()
}

func (s *partServer) save(id int64, part int, data []byte) (bool, error) {
	if s.fileID == 0 {
		s.fileID = id
	}
	if id != s.fileID || part != s.next || len(data) > PartSize {
		return false, ErrExchange
	}
	if s.stop != nil {
		s.stop()
		return false, context.Canceled
	}
	if s.interrupt && part == 1 {
		s.interrupt = false
		return false, offline
	}
	_, err := s.f.Write(data)
	s.next++
	return err == nil, err
}
func (s *partServer) UploadSaveFilePart(_ context.Context, r *tg.UploadSaveFilePartRequest) (bool, error) {
	return s.save(r.FileID, r.FilePart, r.Bytes)
}
func (s *partServer) UploadSaveBigFilePart(_ context.Context, r *tg.UploadSaveBigFilePartRequest) (bool, error) {
	return s.save(r.FileID, r.FilePart, r.Bytes)
}
func (s *partServer) MessagesSendEncryptedFile(ctx context.Context, r *tg.MessagesSendEncryptedFileRequest) (tg.MessagesSentEncryptedMessageClass, error) {
	info, err := s.f.Stat()
	if err != nil {
		return nil, err
	}
	f := &tg.EncryptedFile{ID: s.fileID, AccessHash: 77, Size: info.Size(), DCID: 2}
	switch v := r.File.(type) {
	case *tg.InputEncryptedFileUploaded:
		f.KeyFingerprint = v.KeyFingerprint
	case *tg.InputEncryptedFileBigUploaded:
		f.KeyFingerprint = v.KeyFingerprint
	default:
		return nil, ErrOperation
	}
	_, err = s.transmit(ctx, &tg.EncryptedMessage{RandomID: r.RandomID, ChatID: r.Peer.ChatID, Date: s.date, Bytes: r.Data, File: f})
	return &tg.MessagesSentEncryptedFile{Date: s.date, File: f}, err
}

type pattern struct{}

func (pattern) ReadAt(b []byte, off int64) (int, error) {
	for i := range b {
		b[i] = byte((int64(i) + off) % 251)
	}
	return len(b), nil
}
func streamUpload(n int64) Upload {
	return Upload{Attachment: Attachment{Kind: model.MessageFile, Media: &model.MessageMedia{Size: n, FileName: "test.bin"}}, Open: func() (io.ReadCloser, error) { return io.NopCloser(io.NewSectionReader(pattern{}, 0, n)), nil }}
}
func TestPrivateStream(t *testing.T) { checkStream(t, 2*PartSize+31) }
func TestLargePrivateStream(t *testing.T) {
	if testing.Short() {
		t.Skip("transfer over the old limit")
	}
	checkStream(t, 65<<20+37)
}
func checkStream(t *testing.T, n int64) {
	a, b, id := conversationAt(t, int(time.Now().Unix()))
	ctx := t.Context()
	file, err := os.Create(filepath.Join(t.TempDir(), "wire"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	api := &partServer{endpoint: a, f: file, interrupt: true}
	a.h.api = api
	rows, err := a.h.Messages(ctx, id, Operation{Kind: SendFiles, Files: []Upload{streamUpload(n)}})
	if !errors.Is(err, offline) || len(rows) != 1 {
		t.Fatal("interruption", err)
	}
	a.restart(t)
	a.h.api = api
	if err := a.h.resume(ctx); err != nil {
		t.Fatal(err)
	}
	b.sync(t, Established)
	m := b.want(t, id, "")[0]
	if m.Attachment == nil || m.Attachment.Media.Size != n {
		t.Fatal("wrong size")
	}
	if n < 3*PartSize {
		var ref fileRef
		var raw []byte
		if err := b.local.db.QueryRow("SELECT location FROM secret_media WHERE chat=?", id).Scan(&raw); err != nil || json.Unmarshal(raw, &ref) != nil {
			t.Fatal("location")
		}
		cipherText := make([]byte, (n+15)&^15)
		if _, err := file.ReadAt(cipherText, 0); err != nil {
			t.Fatal(err)
		}
		block, _ := aes.NewCipher(ref.Key)
		plain, want := make([]byte, len(cipherText)), make([]byte, n)
		ige.DecryptBlocks(block, ref.IV, plain, cipherText)
		pattern{}.ReadAt(want, 0)
		if !bytes.Equal(plain[:n], want) {
			t.Fatal("wire bytes incompatible with one-shot IGE")
		}
	}
	var offset int64
	interrupt := true
	fetch := func(ctx context.Context, dc int, loc *tg.InputEncryptedFileLocation, off int64) ([]byte, error) {
		if off != offset || dc != 2 || loc.ID != api.fileID {
			t.Fatal("wrong or repeated range", off, offset)
		}
		if interrupt && off == PartSize {
			interrupt = false
			return nil, offline
		}
		data := make([]byte, min(PartSize, ((n+15)&^15)-off))
		_, err := file.ReadAt(data, off)
		offset += int64(len(data))
		return data, err
	}
	open := func(fetch FetchPart) (io.ReaderAt, func()) {
		r, size, closeStream, err := b.local.Stream(ctx, id, m.LocalID, m.Attachment.Media.ID, fetch)
		if err != nil || size != n {
			t.Fatal("open", err)
		}
		return r, closeStream
	}
	r, end := open(fetch)
	buf, want := make([]byte, 27), make([]byte, 27)
	if _, err := r.ReadAt(buf, n-27); !errors.Is(err, offline) {
		t.Fatal("download interruption", err)
	}
	end()
	b.restart(t)
	r, end = open(fetch)
	for _, start := range []int64{n - 27, 0, PartSize - 9} {
		pattern{}.ReadAt(want, start)
		if _, err := r.ReadAt(buf, start); err != nil || !bytes.Equal(buf, want) {
			t.Fatal("read", start, err)
		}
	}
	end()
	b.restart(t)
	r, end = open(nil)
	defer end()
	if _, err := r.ReadAt(buf, PartSize-9); err != nil || !bytes.Equal(buf, want) {
		t.Fatal("offline read", err)
	}
	b.op(t, id, Operation{Kind: ClearHistory})
	if _, err := r.ReadAt(buf, PartSize); err == nil {
		t.Fatal("read deleted file")
	}
	var count int
	if err := b.local.db.QueryRow("SELECT count(*) FROM secret_parts").Scan(&count); err != nil || count != 0 {
		t.Fatal("retained parts", count, err)
	}
}
func TestCancelPrivateUpload(t *testing.T) {
	a, b, id := conversationAt(t, int(time.Now().Unix()))
	ctx := t.Context()
	if _, err := a.local.Perform(ctx, id, Operation{Kind: SendFiles, Files: []Upload{streamUpload(PartSize + 17)}}); err != nil {
		t.Fatal(err)
	}
	msg := a.want(t, id, "")[0]
	key := model.MessageKey{ChatID: model.SecretDialogID(id), MessageID: model.MessageID(msg.LocalID)}
	api := &partServer{endpoint: a}
	api.stop = func() {
		if status, ok := a.local.UploadStatus(key); !ok || status.Total < PartSize {
			t.Fatal("missing progress")
		}
		a.local.CancelUpload(key)
	}
	a.h.api = api
	if err := a.h.resume(ctx); err != nil {
		t.Fatal(err)
	}
	a.send(t, id, "after cancellation")
	b.sync(t, Established)
	b.want(t, id, "after cancellation")
	a.want(t, id, "after cancellation")
}

func TestPrivatePreview(t *testing.T) {
	a, b, id := conversation(t)
	page := &model.WebPreview{URL: "https://example.org/article", Title: "Local preview"}
	text := "Read " + page.URL
	a.op(t, id, Operation{Kind: SendText, Text: text, WebPage: page})
	b.sync(t, Established)
	got := b.want(t, id, text)[0]
	if got.Attachment != nil || got.UnsupportedMedia {
		t.Fatal("received link must remain plain text until consent")
	}
	a.restart(t)
	local := a.want(t, id, text)[0].Attachment
	if local == nil || local.WebPage == nil || local.WebPage.Title != page.Title || local.WebPage.URL != page.URL {
		t.Fatal("lost the sender's local preview")
	}
}
