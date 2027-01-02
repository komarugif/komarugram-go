// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

type testFileAPI struct {
	*endpoint
	parts map[int64][]byte
	files map[int64]*tg.EncryptedFile
	fail  bool
}

func (s *testFileAPI) UploadSaveFilePart(_ context.Context, r *tg.UploadSaveFilePartRequest) (bool, error) {
	s.parts[r.FileID] = append(s.parts[r.FileID], r.Bytes...)
	return true, nil
}
func (*testFileAPI) UploadSaveBigFilePart(context.Context, *tg.UploadSaveBigFilePartRequest) (bool, error) {
	return false, ErrOperation
}
func (s *testFileAPI) MessagesSendEncryptedFile(ctx context.Context, r *tg.MessagesSendEncryptedFileRequest) (tg.MessagesSentEncryptedMessageClass, error) {
	var f *tg.EncryptedFile
	switch x := r.File.(type) {
	case *tg.InputEncryptedFileUploaded:
		f = &tg.EncryptedFile{ID: x.ID, AccessHash: 77, Size: int64(len(s.parts[x.ID])), DCID: 2, KeyFingerprint: x.KeyFingerprint}
		s.files[f.ID] = f
	case *tg.InputEncryptedFile:
		f = s.files[x.ID]
	}
	if f == nil {
		return nil, ErrOperation
	}
	_, err := s.transmit(ctx, &tg.EncryptedMessage{RandomID: r.RandomID, ChatID: r.Peer.ChatID, Date: s.date, File: f, Bytes: r.Data})
	if err != nil {
		return nil, err
	}
	if s.fail {
		return nil, offline
	}
	return &tg.MessagesSentEncryptedFile{Date: s.date, File: f}, nil
}

func TestPrivateFiles(t *testing.T) {
	a, b, id := conversation(t)
	api := &testFileAPI{endpoint: a, parts: map[int64][]byte{}, files: map[int64]*tg.EncryptedFile{}}
	a.h.api = api
	plain := []byte("this is not a public document")
	kinds := []model.MessageKind{model.MessagePhoto, model.MessageVideo, model.MessageGIF, model.MessageFile, model.MessageVoice, model.MessageMusic, model.MessageRound, model.MessageSticker}
	var batch []Upload
	for _, kind := range kinds {
		meta := &model.MessageMedia{FileName: "file.bin", MIMEType: "video/mp4", Width: 120, Height: 120, Size: int64(len(plain)), Duration: 2 * time.Second}
		batch = append(batch, Upload{Attachment: Attachment{Kind: kind, Media: meta}, Data: plain})
	}
	batch = append(batch, Upload{Attachment: Attachment{Contact: &model.Contact{Phone: "123", FirstName: "Test"}}}, Upload{Attachment: Attachment{Place: &model.Place{Lat: 1, Long: 2, Title: "Test"}}})
	api.fail = true
	if _, err := a.h.Messages(t.Context(), id, Operation{Kind: SendFiles, Files: batch, Text: "caption"}); !errors.Is(err, offline) {
		t.Fatal("expected interrupted upload", err)
	}
	a.restart(t)
	api.fail = false
	a.h.api = api
	if err := a.h.resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(a.wire) != len(batch)+1 || !bytes.Equal(a.wire[0].GetBytes(), a.wire[1].GetBytes()) {
		t.Fatal("retry changed packet")
	}
	b.sync(t, Established)
	messages := b.op(t, id, Operation{})
	if len(messages) != len(batch) || messages[0].Text != "caption" {
		t.Fatal("missing files or caption")
	}
	for _, data := range api.parts {
		if len(data) != 32 || bytes.Contains(data, plain) {
			t.Fatal("unexpected ciphertext")
		}
	}
	for i, kind := range kinds {
		v := messages[i]
		if v.UnsupportedMedia || v.Attachment == nil || v.Attachment.Kind != kind {
			t.Fatalf("missing media of kind %d", kind)
		}
		if _, err := b.local.Media(t.Context(), id, v.LocalID, "secret/other", nil); !errors.Is(err, ErrOperation) {
			t.Fatal("foreign media reference", err)
		}
		data, err := b.local.Media(t.Context(), id, v.LocalID, v.Attachment.Media.ID, func(_ context.Context, dc int, loc tg.InputFileLocationClass, size int64) ([]byte, error) {
			ref := loc.(*tg.InputEncryptedFileLocation)
			if dc != 2 || ref.AccessHash != 77 || size != 32 {
				t.Fatal("bad file reference")
			}
			return api.parts[ref.ID], nil
		})
		if err != nil || !bytes.Equal(plain, data) {
			t.Fatal("file round trip", err)
		}
	}
	if messages[8].Attachment.Contact.Phone != "123" || messages[9].Attachment.Place.Title != "Test" {
		t.Fatal("structured attachment")
	}
	b.restart(t)
	first := messages[0]
	if data, err := b.local.Media(t.Context(), id, first.LocalID, first.Attachment.Media.ID, nil); err != nil || !bytes.Equal(plain, data) {
		t.Fatal("offline media", err)
	}
	b.op(t, id, Operation{Kind: ClearHistory})
	var n int
	if err := b.local.db.QueryRow("SELECT count(*) FROM secret_media").Scan(&n); err != nil || n != 0 {
		t.Fatal("retained private file", err)
	}
}

func TestPrivateStickerDocument(t *testing.T) {
	a, b, id := conversation(t)
	body := []byte("public sticker")
	media := &model.MessageMedia{MIMEType: "application/x-tgsticker", Width: 128, Height: 128, Size: int64(len(body)), Emoji: "😺", StickerSet: &model.StickerSetRef{Type: "id", ID: 77, ShortName: "TestCats"}}
	u := Upload{Attachment: Attachment{Kind: model.MessageSticker, Media: media}, Sticker: &StickerDocument{ID: 33, AccessHash: 51, DC: 3}, Data: body}
	a.op(t, id, Operation{Kind: SendFiles, Files: []Upload{u}})
	b.sync(t, Established)
	v := b.want(t, id, "")[0]
	if v.Attachment == nil || v.Attachment.Kind != model.MessageSticker || v.Attachment.Media.Emoji != "😺" {
		t.Fatal("missing external sticker")
	}
	b.restart(t)
	v = b.want(t, id, "")[0]
	if ref := v.Attachment.Media.StickerSet; v.StickerID != 33 || ref == nil || ref.Type != "short_name" || ref.ShortName != "TestCats" {
		t.Fatal("secret history lost the sticker set short name")
	}
	// Simulate a snapshot written before the incoming set name was kept.
	if _, err := b.local.db.Exec("UPDATE secret_media SET metadata=CAST(json_remove(CAST(metadata AS TEXT),'$.Media.StickerSet') AS BLOB) WHERE chat=? AND random=?", id, v.RandomID); err != nil {
		t.Fatal(err)
	}
	b.restart(t)
	v = b.want(t, id, "")[0]
	if v.StickerID != 33 || v.Attachment.Media.StickerSet != nil {
		t.Fatal("missing document ID for a legacy sticker")
	}
	got, err := b.local.Media(t.Context(), id, v.LocalID, v.Attachment.Media.ID, func(_ context.Context, dc int, loc tg.InputFileLocationClass, size int64) ([]byte, error) {
		f := loc.(*tg.InputDocumentFileLocation)
		if dc != 3 || f.ID != 33 || f.AccessHash != 51 || size != int64(len(body)) {
			t.Fatal("wrong public sticker location")
		}
		return body, nil
	})
	if err != nil || !bytes.Equal(got, body) {
		t.Fatal("sticker download", err)
	}
}

func TestPrivateAttachmentTimers(t *testing.T) {
	a, b, id := conversation(t)
	a.h.api = &testFileAPI{endpoint: a, parts: map[int64][]byte{}, files: map[int64]*tg.EncryptedFile{}}
	photo := Upload{Attachment: Attachment{Kind: model.MessagePhoto, Media: &model.MessageMedia{
		Width: 120, Height: 120, MIMEType: "image/jpeg", Size: 3,
	}, Group: 91}, Data: []byte("abc")}
	first, second := photo, photo
	first.TTL, second.TTL = 5, 10
	a.op(t, id, Operation{Kind: SendFiles, Files: []Upload{first, second, photo}, Text: "album"})
	a.send(t, id, "no timer")
	a.op(t, id, Operation{Kind: SetTTL, TTL: 30})
	a.op(t, id, Operation{Kind: SendFiles, Files: []Upload{second, photo}})
	a.send(t, id, "chat timer")
	b.sync(t, Established)
	for _, e := range []*endpoint{a, b} {
		rows := e.want(t, id, "album", "", "", "no timer", "", "", "chat timer")
		for i, ttl := range []int{5, 10, 0, 0, 10, 30, 30} {
			if rows[i].TTL != ttl {
				t.Fatalf("message %d: timer %d, want %d", i, rows[i].TTL, ttl)
			}
		}
	}
	rows := b.op(t, id, Operation{Kind: MarkRead, MaxDate: epoch})
	b.op(t, id, Operation{Kind: OpenContent, RandomID: rows[0].RandomID})
	a.sync(t, Established)
	for _, e := range []*endpoint{a, b} {
		e.clock(epoch + 6)
		e.want(t, id, "", "", "no timer", "", "", "chat timer")
	}
}

func TestPrivateMediaExpiry(t *testing.T) {
	a, b, id := conversation(t)
	api := &testFileAPI{endpoint: a, parts: map[int64][]byte{}, files: map[int64]*tg.EncryptedFile{}}
	a.h.api = api
	a.op(t, id, Operation{Kind: SetTTL, TTL: 1})
	u := Upload{Attachment: Attachment{Kind: model.MessageVoice, Media: &model.MessageMedia{MIMEType: "audio/ogg", Duration: 10 * time.Second, Size: 3}}, Data: []byte("ogg")}
	a.op(t, id, Operation{Kind: SendFiles, Files: []Upload{u}})
	b.sync(t, Established)
	v := b.want(t, id, "")[0]
	if v.TTL != 11 || v.Attachment == nil {
		t.Fatal("expiry before playback", v.TTL)
	}
	media := v.Attachment.Media.ID
	fetch := func(context.Context, int, tg.InputFileLocationClass, int64) ([]byte, error) {
		t.Fatal("read invisible file")
		return nil, nil
	}
	if _, err := b.local.Media(t.Context(), id, v.LocalID, media, fetch); err == nil {
		t.Fatal("opened hidden media")
	}
	b.op(t, id, Operation{Kind: MarkRead, MaxDate: v.Date})
	b.clock(epoch + 12)
	if row := b.want(t, id, "")[0]; row.Expires != 0 || !row.Read || row.Opened {
		t.Fatal("reading history started the voice timer")
	}
	b.op(t, id, Operation{Kind: OpenContent, RandomID: v.RandomID})
	b.clock(epoch + 23)
	b.want(t, id)
	if _, err := b.local.Media(t.Context(), id, v.LocalID, media, fetch); err == nil {
		t.Fatal("opened expired media")
	}
}

func TestPrivateMediaReadAndOpen(t *testing.T) {
	a, b, id := conversation(t)
	a.h.api = &testFileAPI{endpoint: a, parts: map[int64][]byte{}, files: map[int64]*tg.EncryptedFile{}}
	a.op(t, id, Operation{Kind: SetTTL, TTL: 60})
	var files []Upload
	for _, kind := range []model.MessageKind{model.MessagePhoto, model.MessageVideo, model.MessageGIF, model.MessageVoice, model.MessageRound, model.MessageFile} {
		files = append(files, Upload{Attachment: Attachment{Kind: kind, Media: &model.MessageMedia{
			FileName: "clip.bin", MIMEType: "video/mp4", Width: 120, Height: 120, Size: 3, Duration: 2 * time.Second,
		}}, Data: []byte("abc")})
	}
	a.op(t, id, Operation{Kind: SendFiles, Files: files})
	a.send(t, id, "text")
	a.op(t, id, Operation{Kind: SetTTL, TTL: 61})
	a.op(t, id, Operation{Kind: SendFiles, Files: files[:1], Text: "long"})
	b.sync(t, Established)
	b.op(t, id, Operation{Kind: MarkRead, MaxDate: epoch})
	a.sync(t, Established)
	for _, e := range []*endpoint{a, b} {
		rows := e.want(t, id, "", "", "", "", "", "", "text", "long")
		for i, row := range rows {
			if !row.Read || row.Opened || (i < 5 && row.Expires != 0) || (i >= 5 && row.Expires != epoch+int64(row.TTL)) {
				t.Fatalf("row %d after chat read: read=%v opened=%v expires=%d", i, row.Read, row.Opened, row.Expires)
			}
		}
		e.clock(epoch + 65)
		e.restart(t)
	}
	photo := b.want(t, id, "", "", "", "", "")[0]
	op := Operation{Kind: OpenContent, RandomID: photo.RandomID}
	b.op(t, id, op)
	a.sync(t, Established)
	if _, err := b.h.Messages(t.Context(), id, op); !errors.Is(err, ErrOperation) {
		t.Fatal("duplicate open", err)
	}
	for _, e := range []*endpoint{a, b} {
		rows := e.want(t, id, "", "", "", "", "")
		if !rows[0].Opened || rows[0].Expires != epoch+125 || rows[1].Expires != 0 {
			t.Fatal("opening one photo must start only its own timer on both sides")
		}
		e.clock(epoch + 125)
		e.want(t, id, "", "", "", "")
	}
}
