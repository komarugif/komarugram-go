// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"

	"komarugram/internal/testenv"
)

// filesServer records what sending files asks of Telegram.
type filesServer struct {
	mu          sync.Mutex
	uploads     int
	parts       map[int64][][]byte
	uploaded    []tg.InputMediaClass
	singles     []*tg.MessagesSendMediaRequest
	albums      []*tg.MessagesSendMultiMediaRequest
	nextPhotoID int64
}

func (f *filesServer) handle(in bin.Encoder) (bin.Encoder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r := in.(type) {
	case *tg.UploadSaveFilePartRequest:
		f.uploads++
		if f.parts == nil {
			f.parts = map[int64][][]byte{}
		}
		parts := f.parts[r.FileID]
		for len(parts) <= r.FilePart {
			parts = append(parts, nil)
		}
		parts[r.FilePart] = bytes.Clone(r.Bytes)
		f.parts[r.FileID] = parts
		return &tg.BoolTrue{}, nil
	case *tg.UploadSaveBigFilePartRequest:
		return &tg.BoolTrue{}, nil
	case *tg.MessagesUploadMediaRequest:
		f.uploaded = append(f.uploaded, r.Media)
		f.nextPhotoID++
		if _, ok := r.Media.(*tg.InputMediaUploadedPhoto); ok {
			return &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: f.nextPhotoID, AccessHash: 7, FileReference: []byte{1}, Date: 1, DCID: 2}}, nil
		}
		return &tg.MessageMediaDocument{Document: &tg.Document{ID: 100 + f.nextPhotoID, AccessHash: 8, FileReference: []byte{2}, Date: 1, MimeType: "text/plain", DCID: 2}}, nil
	case *tg.MessagesSendMediaRequest:
		f.singles = append(f.singles, r)
		return &tg.Updates{}, nil
	case *tg.MessagesSendMultiMediaRequest:
		f.albums = append(f.albums, r)
		return &tg.Updates{}, nil
	}
	return nil, fmt.Errorf("unexpected %T", in)
}

func picture(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 50, A: 255})
		}
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func filesStore(t *testing.T) (*Store, *filesServer) {
	s := testStore(t)
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	server := new(filesServer)
	s.history.api = composerAPI(server.handle)
	return s, server
}

func TestSendFilesTimers(t *testing.T) {
	testenv.WithoutIntegrations(t)
	s, server := filesStore(t)
	photo := picture(t, t.TempDir(), "first.png", 50, 50)
	msg := model.OutgoingMessage{RandomID: 73, Text: "caption", Files: &model.OutgoingFiles{
		Paths: []string{photo, repoVideo, photo}, Group: true, TTLs: []int{10, model.ViewOnce, 0}, Spoilers: []int{0},
	}}
	pending, err := s.outgoingMessages(t.Context(), 5, msg, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range pending {
		if m.msg.GroupedID != 0 || m.msg.MediaSpoiler != (i < 2) {
			t.Fatalf("unexpected grouping or preview at %d", i)
		}
	}
	if err := s.Send(t.Context(), 5, msg); err != nil {
		t.Fatal(err)
	}
	if len(server.singles) != 3 || len(server.albums) != 0 || len(server.uploaded) != 0 {
		t.Fatal("timed selection was grouped")
	}
	first := server.singles[0].Media.(*tg.InputMediaUploadedPhoto)
	video := server.singles[1].Media.(*tg.InputMediaUploadedDocument)
	last := server.singles[2].Media.(*tg.InputMediaUploadedPhoto)
	if ttl, set := first.GetTTLSeconds(); !set || ttl != 10 || !first.Spoiler {
		t.Fatalf("photo ttl %d, set %v, spoiler %v", ttl, set, first.Spoiler)
	}
	if ttl, set := video.GetTTLSeconds(); !set || ttl != model.ViewOnce || video.ForceFile {
		t.Fatalf("video ttl %d, set %v, force file %v", ttl, set, video.ForceFile)
	}
	if _, set := last.GetTTLSeconds(); set || server.singles[2].Message != "caption" {
		t.Fatal("untimed photo got a timer or lost its caption")
	}
}

func TestSendFilesTimersRefuseFallback(t *testing.T) {
	testenv.WithoutIntegrations(t)
	s, server := filesStore(t)
	dir := t.TempDir()
	photo := picture(t, dir, "photo.png", 30, 30)
	broken := filepath.Join(dir, "bad.mp4")
	if err := os.WriteFile(broken, []byte("invalid video"), 0600); err != nil {
		t.Fatal(err)
	}
	for i, f := range []model.OutgoingFiles{
		{Paths: []string{photo}, Documents: true, TTLs: []int{10}},
		{Paths: []string{photo, broken}, TTLs: []int{0, 3}},
		{Paths: []string{photo}, TTLs: []int{61}},
		{Paths: []string{photo, photo}, TTLs: []int{3}},
	} {
		if err := s.Send(t.Context(), 5, model.OutgoingMessage{RandomID: int64(80 + i), Files: &f}); err == nil {
			t.Fatalf("accepted invalid timers at %d", i)
		}
	}
	msg := model.OutgoingMessage{RandomID: 99, Files: &model.OutgoingFiles{Paths: []string{photo}, TTLs: []int{5}}}
	s.SetGhost(model.Ghost{SendLater: true})
	if err := s.Send(t.Context(), 5, msg); !errors.Is(err, model.ErrTimerScheduled) {
		t.Fatalf("scheduled timer: %v", err)
	}
	s.SetGhost(model.Ghost{})
	msg.RandomID, msg.Schedule = 100, model.Schedule{At: time.Now().Add(time.Hour)}
	if err := s.Send(t.Context(), 5, msg); !errors.Is(err, model.ErrTimerScheduled) {
		t.Fatalf("timer with a date: %v", err)
	}
	if server.uploads != 0 || len(server.singles)+len(server.albums) != 0 {
		t.Fatal("invalid selection reached Telegram")
	}
}

// Photos that can be grouped go in one album, in their order, the caption
// on the first of them; a picture too large for a photo is scaled down.
func TestSendFilesAsAnAlbum(t *testing.T) {
	s, server := filesStore(t)
	dir := t.TempDir()
	paths := []string{picture(t, dir, "a.png", 2000, 1000), picture(t, dir, "b.png", 30, 20), picture(t, dir, "c.png", 40, 40)}
	err := s.Send(context.Background(), 5, model.OutgoingMessage{Silent: true, RandomID: 1000, Text: " Holiday ", ReplyTo: 4,
		Files: &model.OutgoingFiles{Paths: paths, Group: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(server.singles) != 0 || len(server.albums) != 1 || server.uploads != 3 || len(server.uploaded) != 3 {
		t.Fatalf("%d singles, %d albums, %d uploads, %d uploaded", len(server.singles), len(server.albums), server.uploads, len(server.uploaded))
	}
	for i, media := range server.uploaded {
		if _, ok := media.(*tg.InputMediaUploadedPhoto); !ok {
			t.Fatalf("file %d uploaded as %T", i, media)
		}
	}
	album := server.albums[0]
	if !album.Silent {
		t.Fatal("album sent with sound")
	}
	if reply, ok := album.ReplyTo.(*tg.InputReplyToMessage); !ok || reply.ReplyToMsgID != 4 {
		t.Fatalf("reply %+v", album.ReplyTo)
	}
	for i, item := range album.MultiMedia {
		photo, ok := item.Media.(*tg.InputMediaPhoto)
		if !ok || photo.ID.(*tg.InputPhoto).ID != int64(i+1) {
			t.Fatalf("item %d: %+v", i, item.Media)
		}
		if item.RandomID != 1000+int64(i) {
			t.Errorf("item %d has identity %d", i, item.RandomID)
		}
		if want := map[bool]string{true: "Holiday"}[i == 0]; item.Message != want {
			t.Errorf("item %d caption %q, want %q", i, item.Message, want)
		}
	}
	// Sending it again after a failure asks for the same identities.
	if err := s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 1000, Text: "Holiday", ReplyTo: 4, Files: &model.OutgoingFiles{Paths: paths, Group: true}}); err != nil {
		t.Fatal(err)
	}
	for i, item := range server.albums[1].MultiMedia {
		if item.RandomID != album.MultiMedia[i].RandomID {
			t.Fatalf("the second try has other identities: %d, %d", item.RandomID, album.MultiMedia[i].RandomID)
		}
	}
}

// An acknowledgement replaces each album item with its own server message
// while the still already read by the history keeps the same cache key.
func TestSentAlbumKeepsLocalPreviews(t *testing.T) {
	s, server := filesStore(t)
	ctx := context.Background()
	s.history.histories[5] = &model.History{}
	var pending []model.Message
	var accepted []*tg.Message
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.MessagesSendMultiMediaRequest)
		if !ok {
			return server.handle(in)
		}
		pending = s.History(5).Messages
		res := &tg.Updates{}
		for i, item := range r.MultiMedia {
			id := i + 20
			local := pending[i].Media
			photo := &tg.Photo{ID: item.Media.(*tg.InputMediaPhoto).ID.(*tg.InputPhoto).ID, AccessHash: 7, DCID: 2,
				Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "m", W: local.Width, H: local.Height, Size: 123}}}
			m := &tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: 5}, Out: true, Date: 100, GroupedID: 10, Media: &tg.MessageMediaPhoto{Photo: photo}}
			accepted = append(accepted, m)
			res.Updates = append(res.Updates, &tg.UpdateMessageID{ID: id, RandomID: item.RandomID}, &tg.UpdateNewMessage{Message: m})
		}
		return res, nil
	})
	dir := t.TempDir()
	paths := []string{picture(t, dir, "first.png", 30, 20), picture(t, dir, "second.png", 50, 40)}
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 120, Files: &model.OutgoingFiles{Paths: paths, Group: true}}); err != nil {
		t.Fatal(err)
	}
	sent := s.History(5).Messages
	if len(pending) != 2 || len(sent) != 2 {
		t.Fatalf("before and after: %d and %d messages", len(pending), len(sent))
	}
	for i, m := range sent {
		before, after := pending[i].Media.LocalPreview, m.Media.LocalPreview
		if m.Sending || before == nil || after == nil || after.ID != before.ID {
			t.Fatalf("item %d changed preview: %+v -> %+v", i, before, after)
		}
		data, err := s.Media(ctx, m.WithMedia(after))
		if err != nil {
			t.Fatalf("item %d: %v", i, err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != m.Media.Width || cfg.Height != m.Media.Height {
			t.Fatalf("item %d got a different preview: %+v, %v", i, cfg, err)
		}
		cached, ok, err := s.Cache().Message(ctx, 5, int(m.Key.MessageID))
		if err != nil || !ok || cached.Media.LocalPreview == nil || cached.Media.LocalPreview.ID != before.ID {
			t.Fatalf("item %d lost its preview on disk: %v", i, err)
		}
	}
	accepted[0].Message = "caption edit"
	if err := s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateEditMessage{Message: accepted[0]}}); err != nil {
		t.Fatal(err)
	}
	if m := s.History(5).Messages[0]; m.Media.LocalPreview == nil || m.Media.LocalPreview.ID != sent[0].Media.LocalPreview.ID {
		t.Fatal("caption edit lost the local preview")
	}
	accepted[0].Media.(*tg.MessageMediaPhoto).Photo.(*tg.Photo).ID += 100
	if err := s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateEditMessage{Message: accepted[0]}}); err != nil {
		t.Fatal(err)
	}
	if s.History(5).Messages[0].Media.LocalPreview != nil {
		t.Fatal("replaced photo kept the old photo's preview")
	}
}

// A frame may read the history while the updates for an album are being
// handled. By the first notice, every member of that album must be visible.
func TestAlbumAppearsInHistoryTogether(t *testing.T) {
	s := testStore(t)
	const chat = 5
	s.history.histories[chat] = &model.History{}
	notices := 0
	s.SetNotices(func(model.MessageNotice) {
		notices++
		h, _ := s.HistorySince(chat, 0)
		rows := model.GroupAlbums(h.Messages)
		if len(rows) != 1 || len(rows[0].Attachments) != 2 {
			t.Errorf("notice %d exposed a partial album with %d of 2 attachments", notices, len(h.Messages))
		}
	})
	res := &tg.Updates{}
	for i := range 2 {
		id := 20 + i
		msg := &tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: chat}, Date: int(time.Now().Unix()), GroupedID: 42,
			Media: &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: int64(id)}}}
		res.Updates = append(res.Updates, &tg.UpdateMessageID{ID: id, RandomID: int64(100 + i)}, &tg.UpdateNewMessage{Message: msg})
	}
	if err := s.Handle(context.Background(), res); err != nil {
		t.Fatal(err)
	}
	if notices != 2 {
		t.Fatalf("got %d notices, want 2", notices)
	}
}

// Live updates can deliver the photo and video separately while the send
// RPC is still running. Every snapshot used by the history must show one
// complete album, including the one taken between those updates.
func TestSentAlbumStaysTogetherAcrossLiveUpdates(t *testing.T) {
	t.Run("photo first", func(t *testing.T) {
		checkSentAlbumLiveUpdates(t, [2]int{0, 1})
	})
	t.Run("video first", func(t *testing.T) {
		checkSentAlbumLiveUpdates(t, [2]int{1, 0})
	})
}

func checkSentAlbumLiveUpdates(t *testing.T, order [2]int) {
	t.Helper()
	s, server := filesStore(t)
	ctx := context.Background()
	const chat = 5
	s.me.ID = chat
	s.history.histories[chat] = &model.History{}
	check := func(phase string, sending bool) {
		t.Helper()
		h, _ := s.HistorySince(chat, 0)
		rows := model.GroupAlbums(h.Messages)
		if len(rows) != 1 || len(rows[0].Attachments) != 2 {
			t.Errorf("%s: got %d rows for %d attachments, want one complete album", phase, len(rows), len(h.Messages))
			return
		}
		for i, part := range rows[0].Attachments {
			if part.Sending != sending {
				t.Errorf("%s: attachment %d sending = %t, want %t", phase, i, part.Sending, sending)
			}
		}
		if rows[0].Attachments[0].Kind != model.MessagePhoto || rows[0].Attachments[1].Kind != model.MessageVideo {
			t.Errorf("%s: photo and video shown in a different order", phase)
		}
	}
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.MessagesSendMultiMediaRequest)
		if !ok {
			return server.handle(in)
		}
		check("before live updates", true)
		photo := r.MultiMedia[0].Media.(*tg.InputMediaPhoto).ID.(*tg.InputPhoto)
		video := r.MultiMedia[1].Media.(*tg.InputMediaDocument).ID.(*tg.InputDocument)
		media := []tg.MessageMediaClass{
			&tg.MessageMediaPhoto{Photo: &tg.Photo{ID: photo.ID}},
			&tg.MessageMediaDocument{Document: &tg.Document{ID: video.ID, MimeType: "video/mp4",
				Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeVideo{W: 640, H: 360, Duration: 20}}}},
		}
		res := &tg.Updates{}
		for step, i := range order {
			id := 20 + i
			raw := &tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: chat}, Date: int(time.Now().Unix()), GroupedID: 42, Media: media[i]}
			update := &tg.UpdateNewMessage{Message: raw}
			if err := s.Handle(ctx, &tg.UpdateShort{Update: update}); err != nil {
				return nil, err
			}
			if step == 0 {
				check("between the photo and video updates", true)
			}
			res.Updates = append(res.Updates, &tg.UpdateMessageID{ID: id, RandomID: r.MultiMedia[i].RandomID}, update)
		}
		check("after both live updates", false)
		return res, nil
	})
	paths := []string{picture(t, t.TempDir(), "first.png", 30, 20), filepath.Join("..", "..", "..", "assets", "video.mp4")}
	if err := s.Send(ctx, chat, model.OutgoingMessage{RandomID: 140, Files: &model.OutgoingFiles{Paths: paths, Group: true}}); err != nil {
		t.Fatal(err)
	}
	check("after confirmation", false)
}

// A short acknowledgement can contain a video with no Telegram thumbnail.
// Its first frame remains readable under the key used during the upload.
func TestShortSentVideoKeepsLocalPreview(t *testing.T) {
	s, _ := filesStore(t)
	ctx := context.Background()
	s.history.histories[5] = &model.History{}
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewRGBA(image.Rect(0, 0, 32, 18)), nil); err != nil {
		t.Fatal(err)
	}
	preview := s.saveOutgoingPreview(ctx, "outbox/130/0", jpegData.Bytes(), model.MessagePhoto)
	if preview == nil {
		t.Fatal("missing first frame")
	}
	pending := &pendingMessage{chat: 5, msg: model.Message{
		Key: model.MessageKey{ChatID: 5, MessageID: -pendingIDBase}, Kind: model.MessageVideo, Sending: true,
		Media: &model.MessageMedia{ID: "outbox/130/0", LocalPreview: preview, Thumbnail: preview},
	}}
	s.history.pending.list = append(s.history.pending.list, pending)
	e := &outgoingEntry{Chat: 5, Peer: s.history.peers[5], Request: model.OutgoingMessage{RandomID: 130},
		Done: map[int64]int{}, pending: []*pendingMessage{pending}}
	res := &tg.UpdateShortSentMessage{ID: 20, Out: true, Date: 100, Media: &tg.MessageMediaDocument{
		Document: &tg.Document{ID: 300, MimeType: "video/mp4", Size: 8000,
			Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeVideo{W: 640, H: 360, Duration: 3}}},
	}}
	if err := s.acceptOutgoing(ctx, e, res, []int64{130}, 0); err != nil {
		t.Fatal(err)
	}
	s.handleOutgoingMedia(ctx, e, res, 130, "")
	sent := s.History(5).Messages
	if len(sent) != 1 || sent[0].Sending || sent[0].Media.ID != "document/300" || sent[0].Media.LocalPreview == nil {
		t.Fatalf("sent video: %+v", sent)
	}
	if got := sent[0].Media.LocalPreview.ID; got != preview.ID {
		t.Fatalf("first frame changed key from %s to %s", preview.ID, got)
	}
	data, err := s.Media(ctx, sent[0].WithMedia(sent[0].Media.LocalPreview))
	if err != nil || !bytes.Equal(data, jpegData.Bytes()) {
		t.Fatalf("first frame did not survive confirmation: %v", err)
	}
}

// Photos the box hid go under a spoiler: the upload says so, and in an album
// the photo it refers to says it again; the others go as they are.
func TestSendFilesUnderSpoiler(t *testing.T) {
	s, server := filesStore(t)
	dir := t.TempDir()
	paths := []string{picture(t, dir, "a.png", 30, 20), picture(t, dir, "b.png", 30, 20), picture(t, dir, "c.png", 30, 20)}
	err := s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 70, Files: &model.OutgoingFiles{Paths: paths, Group: true, Spoilers: []int{0, 2}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(server.albums) != 1 || len(server.uploaded) != 3 {
		t.Fatalf("%d albums, %d uploaded", len(server.albums), len(server.uploaded))
	}
	for i, item := range server.albums[0].MultiMedia {
		want := i != 1
		if up := server.uploaded[i].(*tg.InputMediaUploadedPhoto); up.Spoiler != want {
			t.Errorf("upload %d: spoiler %v", i, up.Spoiler)
		}
		if photo := item.Media.(*tg.InputMediaPhoto); photo.Spoiler != want {
			t.Errorf("item %d: spoiler %v", i, photo.Spoiler)
		}
	}
	// One by itself says it too; a document has no picture to hide.
	notes := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(notes, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 80, Files: &model.OutgoingFiles{Paths: []string{paths[0], notes}, Spoilers: []int{0, 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if photo := server.singles[0].Media.(*tg.InputMediaUploadedPhoto); !photo.Spoiler {
		t.Error("the photo went without its spoiler")
	}
	if doc := server.singles[1].Media.(*tg.InputMediaUploadedDocument); doc.Spoiler {
		t.Error("the document went under a spoiler")
	}
	err = s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 90, Files: &model.OutgoingFiles{Paths: paths[:1], Documents: true, Spoilers: []int{0}}})
	if err != nil {
		t.Fatal(err)
	}
	if doc := server.singles[2].Media.(*tg.InputMediaUploadedDocument); doc.Spoiler {
		t.Error("a photo sent as a file went under a spoiler")
	}
}

// Without grouping, each file is a message; the caption goes on the last,
// and a file that is no photo goes as a document.
func TestSendFilesOneByOne(t *testing.T) {
	s, server := filesStore(t)
	dir := t.TempDir()
	text := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(text, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 50, Text: "Look",
		Files: &model.OutgoingFiles{Paths: []string{picture(t, dir, "a.png", 30, 20), text}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(server.albums) != 0 || len(server.singles) != 2 {
		t.Fatalf("%d singles, %d albums", len(server.singles), len(server.albums))
	}
	if _, ok := server.singles[0].Media.(*tg.InputMediaUploadedPhoto); !ok || server.singles[0].Message != "" || server.singles[0].RandomID != 50 {
		t.Fatalf("the photo: %+v", server.singles[0])
	}
	doc, ok := server.singles[1].Media.(*tg.InputMediaUploadedDocument)
	if !ok || !doc.ForceFile || doc.MimeType != "text/plain" || server.singles[1].Message != "Look" || server.singles[1].RandomID != 51 {
		t.Fatalf("the document: %+v", server.singles[1])
	}
	if name := doc.Attributes[0].(*tg.DocumentAttributeFilename).FileName; name != "notes.txt" {
		t.Fatalf("named %q", name)
	}
}

// "Send as documents" keeps photos as they are, as files.
func TestSendPhotosAsDocuments(t *testing.T) {
	s, server := filesStore(t)
	path := picture(t, t.TempDir(), "raw.png", 3000, 2000)
	err := s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 9, Files: &model.OutgoingFiles{Paths: []string{path}, Documents: true}})
	if err != nil {
		t.Fatal(err)
	}
	doc, ok := server.singles[0].Media.(*tg.InputMediaUploadedDocument)
	if !ok || !doc.ForceFile || doc.MimeType != "image/png" {
		t.Fatalf("sent %+v", server.singles[0].Media)
	}
	if server.singles[0].Message != "" {
		t.Fatalf("a caption out of nowhere: %q", server.singles[0].Message)
	}
}

func TestSendFilesTellsWhichFileFailed(t *testing.T) {
	s, server := filesStore(t)
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.png")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 9, Files: &model.OutgoingFiles{Paths: []string{picture(t, dir, "ok.png", 8, 8), empty}}})
	if err == nil || !strings.Contains(err.Error(), "empty.png") {
		t.Fatalf("error %v", err)
	}
	if len(server.singles) != 0 || server.uploads != 0 {
		t.Fatal("something was sent before the files were checked")
	}
	if err := (model.OutgoingMessage{RandomID: 1, Files: &model.OutgoingFiles{}}).Validate(); err == nil {
		t.Fatal("no files validated")
	}
}

// song writes an MP3 of n silent frames, 1152 samples each at 44.1 kHz,
// whose ID3v2.3 tag names it and holds a cover when cover is set.
func song(t *testing.T, dir, name, title string, n int, cover []byte) string {
	t.Helper()
	frame := func(id string, data []byte) []byte {
		return append(append([]byte(id), binary.BigEndian.AppendUint32(nil, uint32(len(data)))...), append([]byte{0, 0}, data...)...)
	}
	body := append(frame("TIT2", append([]byte{3}, title...)), frame("TPE1", []byte("\x03Исполнитель"))...)
	if cover != nil {
		body = append(body, frame("APIC", append([]byte("\x00image/png\x00\x03\x00"), cover...))...)
	}
	size := len(body)
	data := append([]byte{'I', 'D', '3', 3, 0, 0, byte(size >> 21 & 0x7f), byte(size >> 14 & 0x7f), byte(size >> 7 & 0x7f), byte(size & 0x7f)}, body...)
	audio := make([]byte, 417)
	copy(audio, []byte{0xff, 0xfb, 0x90, 0x64})
	data = append(data, bytes.Repeat(audio, n)...)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Music goes as a track, as Telegram Desktop sends it: its tags and length
// in an audio attribute, its cover as the thumbnail; even with "send as
// documents", and tracks grouped go in an album of their own.
func TestSendMusicAsTracks(t *testing.T) {
	s, server := filesStore(t)
	dir := t.TempDir()
	cover, err := os.ReadFile(picture(t, dir, "cover.png", 500, 500))
	if err != nil {
		t.Fatal(err)
	}
	// 1915 frames are 50.02 s: whole seconds are 50.
	one := song(t, dir, "one.mp3", "Первая", 1915, cover)
	err = s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 70, Text: "Послушай", Files: &model.OutgoingFiles{Paths: []string{one}, Documents: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(server.singles) != 1 {
		t.Fatalf("%d singles", len(server.singles))
	}
	doc, ok := server.singles[0].Media.(*tg.InputMediaUploadedDocument)
	if !ok || doc.ForceFile || doc.MimeType != "audio/mpeg" || doc.Thumb == nil || server.singles[0].Message != "Послушай" {
		t.Fatalf("the track: %+v", server.singles[0].Media)
	}
	if name := doc.Attributes[0].(*tg.DocumentAttributeFilename).FileName; name != "one.mp3" {
		t.Fatalf("named %q", name)
	}
	audio, ok := doc.Attributes[1].(*tg.DocumentAttributeAudio)
	if !ok || audio.Voice || audio.Title != "Первая" || audio.Performer != "Исполнитель" || audio.Duration != 50 {
		t.Fatalf("audio %+v", doc.Attributes[1])
	}

	two := song(t, dir, "two.mp3", "Вторая", 100, nil)
	err = s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 80, Files: &model.OutgoingFiles{Paths: []string{one, two, picture(t, dir, "a.png", 30, 20)}, Group: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(server.albums) != 1 || len(server.albums[0].MultiMedia) != 2 || len(server.singles) != 2 {
		t.Fatalf("%d albums, %d singles", len(server.albums), len(server.singles))
	}
	for i, media := range server.uploaded {
		doc, ok := media.(*tg.InputMediaUploadedDocument)
		if !ok || len(doc.Attributes) != 2 {
			t.Fatalf("track %d uploaded as %+v", i, media)
		}
		if _, ok := doc.Attributes[1].(*tg.DocumentAttributeAudio); !ok {
			t.Fatalf("track %d without an audio attribute", i)
		}
	}
	if doc := server.uploaded[1].(*tg.InputMediaUploadedDocument); doc.Thumb != nil {
		t.Fatal("a track without a cover sent with a thumbnail")
	}
}

// While music is being sent it carries its cover as a thumbnail, not the
// whole picture its file holds; a track without a cover carries none.
func TestSendingMusicShowsItsCover(t *testing.T) {
	s, _ := filesStore(t)
	dir := t.TempDir()
	cover, err := os.ReadFile(picture(t, dir, "cover.png", 500, 500))
	if err != nil {
		t.Fatal(err)
	}
	pending, err := s.outgoingMessages(context.Background(), 5, model.OutgoingMessage{RandomID: 1, Files: &model.OutgoingFiles{Paths: []string{song(t, dir, "one.mp3", "Первая", 100, cover), song(t, dir, "two.mp3", "Вторая", 100, nil)}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 {
		t.Fatalf("%d messages", len(pending))
	}
	coverMedia := pending[0].msg.WithMedia(pending[0].msg.Media.LocalPreview)
	data, err := s.Media(context.Background(), coverMedia)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" || cfg.Width != 320 || cfg.Height != 320 {
		t.Fatalf("the cover is %s %dx%d: %v", format, cfg.Width, cfg.Height, err)
	}
	if pending[1].msg.Media.LocalPreview != nil {
		t.Fatal("a track without a cover shows one")
	}
}

// clip makes a short video of the size with FFmpeg.
func clip(t *testing.T, ffmpeg, name, size string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc=s="+size+":d=0.2", path).CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, out)
	}
	return path
}

// sentThumbnail is the size of the JPEG doc was sent with.
func sentThumbnail(t *testing.T, server *filesServer, doc *tg.InputMediaUploadedDocument) image.Point {
	t.Helper()
	file, ok := doc.Thumb.(*tg.InputFile)
	if !ok {
		t.Fatalf("thumbnail %+v", doc.Thumb)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(bytes.Join(server.parts[file.ID], nil)))
	if err != nil || format != "jpeg" {
		t.Fatalf("thumbnail is %q: %v", format, err)
	}
	return image.Pt(cfg.Width, cfg.Height)
}

// A video goes with its first picture as the thumbnail, in a square of 320
// pixels, as media, as a file and in an album: Telegram makes none itself of
// a large file, which shows as an empty box.
func TestSendVideoWithThumbnail(t *testing.T) {
	testenv.Integration(t, "runs FFmpeg")
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	s, server := filesStore(t)
	wide, tall := clip(t, ffmpeg, "wide.mp4", "640x360"), clip(t, ffmpeg, "tall.webm", "360x640")
	send := func(random int64, documents, group bool, paths ...string) {
		t.Helper()
		err := s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: random, FFmpeg: ffmpeg, Files: &model.OutgoingFiles{Paths: paths, Documents: documents, Group: group}})
		if err != nil {
			t.Fatal(err)
		}
	}
	send(1, false, false, wide)
	doc := server.singles[0].Media.(*tg.InputMediaUploadedDocument)
	if got := sentThumbnail(t, server, doc); doc.ForceFile || got != image.Pt(320, 180) {
		t.Fatalf("as media, force file %v, thumbnail %v", doc.ForceFile, got)
	}
	send(2, false, false, tall)
	doc = server.singles[1].Media.(*tg.InputMediaUploadedDocument)
	if got := sentThumbnail(t, server, doc); got != image.Pt(180, 320) {
		t.Fatalf("tall thumbnail %v", got)
	}
	send(3, true, false, wide)
	doc = server.singles[2].Media.(*tg.InputMediaUploadedDocument)
	if got := sentThumbnail(t, server, doc); !doc.ForceFile || got != image.Pt(320, 180) {
		t.Fatalf("as a file, force file %v, thumbnail %v", doc.ForceFile, got)
	}
	send(10, false, true, wide, clip(t, ffmpeg, "tall.mp4", "360x640"))
	if len(server.uploaded) != 2 || len(server.albums) != 1 {
		t.Fatalf("%d uploaded, %d albums", len(server.uploaded), len(server.albums))
	}
	for _, media := range server.uploaded {
		sentThumbnail(t, server, media.(*tg.InputMediaUploadedDocument))
	}
}

// A video a phone recorded turned says the size it shows at, the thumbnail's
// shape, not the size it is stored at.
func TestSendTurnedVideoSaysItsShape(t *testing.T) {
	testenv.Integration(t, "runs FFmpeg")
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	stored := clip(t, ffmpeg, "stored.mp4", "640x360")
	turned := filepath.Join(t.TempDir(), "turned.mp4")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-display_rotation", "90", "-i", stored, "-c", "copy", turned).CombinedOutput(); err != nil {
		t.Skipf("this FFmpeg cannot turn a video: %v %s", err, out)
	}
	s, server := filesStore(t)
	err = s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 1, FFmpeg: ffmpeg, Files: &model.OutgoingFiles{Paths: []string{turned}}})
	if err != nil {
		t.Fatal(err)
	}
	doc := server.singles[0].Media.(*tg.InputMediaUploadedDocument)
	if got := sentThumbnail(t, server, doc); got != image.Pt(180, 320) {
		t.Fatalf("thumbnail %v", got)
	}
	if v, ok := doc.Attributes[1].(*tg.DocumentAttributeVideo); !ok || v.W != 360 || v.H != 640 {
		t.Fatalf("attributes %+v", doc.Attributes)
	}
}

// While a video is being sent it shows as it will once sent: its shape, its
// length and its first picture, which reads as any thumbnail does; as a file,
// it shows none of it.
func TestSendingVideoShowsItsPicture(t *testing.T) {
	testenv.Integration(t, "runs FFmpeg")
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	s, _ := filesStore(t)
	path := clip(t, ffmpeg, "clip.mp4", "640x360")
	ctx := context.Background()
	pending, err := s.outgoingMessages(ctx, 5, model.OutgoingMessage{RandomID: 7, FFmpeg: ffmpeg, Files: &model.OutgoingFiles{Paths: []string{path}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	m := pending[0].msg
	if m.Kind != model.MessageVideo || m.Media.Width != 640 || m.Media.Height != 360 || m.Media.Duration != 200*time.Millisecond || m.Media.Thumbnail == nil {
		t.Fatalf("the video: %+v", m.Media)
	}
	shown := m
	shown.Kind, shown.Media = model.MessagePhoto, m.Media.Thumbnail
	data, err := s.Media(ctx, shown)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" || cfg.Width != 320 || cfg.Height != 180 {
		t.Fatalf("the picture is %s %dx%d: %v", format, cfg.Width, cfg.Height, err)
	}
	pending, err = s.outgoingMessages(ctx, 5, model.OutgoingMessage{RandomID: 8, FFmpeg: ffmpeg, Files: &model.OutgoingFiles{Paths: []string{path}, Documents: true}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if m := pending[0].msg; m.Kind != model.MessageFile || m.Media.Thumbnail != nil {
		t.Fatalf("as a file: %+v", m)
	}
}

// Sending as a file asks nothing of FFmpeg: without one, or with a video it
// cannot read, the file goes without a thumbnail.
func TestSendVideoFileWithoutFFmpeg(t *testing.T) {
	testenv.WithoutIntegrations(t)
	s, server := filesStore(t)
	path := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(path, []byte("not a video"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 1, Files: &model.OutgoingFiles{Paths: []string{path}, Documents: true}})
	if err != nil {
		t.Fatal(err)
	}
	if doc := server.singles[0].Media.(*tg.InputMediaUploadedDocument); !doc.ForceFile || doc.Thumb != nil {
		t.Fatalf("sent %+v", doc)
	}
}

// mp4Box is an ISO media box of kind with body.
func mp4Box(kind string, body ...[]byte) []byte {
	b := bytes.Join(body, nil)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(8+len(b))), kind...), b...)
}

// A video sent as media goes without where it was shot, patched as it is read:
// what Telegram gets is the file's length, without the location, and the file
// on the disk is untouched; one that is not an MP4 goes as it is.
func TestUploadScrubbedVideo(t *testing.T) {
	s, server := filesStore(t)
	video := bytes.Join([][]byte{
		mp4Box("ftyp", []byte("isom")),
		mp4Box("moov", mp4Box("udta", mp4Box("\xa9xyz", []byte("+55.7558+037.6173/")))),
		mp4Box("mdat", []byte("frames")),
	}, nil)
	dir := t.TempDir()
	path := filepath.Join(dir, "phone.mp4")
	if err := os.WriteFile(path, video, 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "clip.webm")
	if err := os.WriteFile(other, []byte("\x1a\x45\xdf\xa3 webm +55.7558"), 0o600); err != nil {
		t.Fatal(err)
	}
	up := uploader.NewUploader(s.history.api)
	for _, p := range []string{path, other} {
		if _, err := uploadScrubbed(context.Background(), up, p); err != nil {
			t.Fatal(err)
		}
	}
	if len(server.parts) != 2 {
		t.Fatalf("%d files uploaded", len(server.parts))
	}
	var sent [][]byte
	for _, parts := range server.parts {
		sent = append(sent, bytes.Join(parts, nil))
	}
	if bytes.HasPrefix(sent[0], []byte("\x1a\x45")) {
		sent[0], sent[1] = sent[1], sent[0]
	}
	if len(sent[0]) != len(video) || bytes.Contains(sent[0], []byte("55.7558")) || !bytes.Contains(sent[0], []byte("frames")) {
		t.Fatalf("sent %q", sent[0])
	}
	if !bytes.Contains(sent[1], []byte("55.7558")) {
		t.Fatal("a WebM was changed")
	}
	if on, _ := os.ReadFile(path); !bytes.Equal(on, video) {
		t.Fatal("the file on the disk changed")
	}
}

func TestOutgoingRound(t *testing.T) {
	s, server := filesStore(t)
	s.history.histories[5] = &model.History{}
	path := filepath.Join(t.TempDir(), "round.mp4")
	if err := os.WriteFile(path, []byte("video bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	var thumb bytes.Buffer
	if err := jpeg.Encode(&thumb, image.NewRGBA(image.Rect(0, 0, 20, 20)), nil); err != nil {
		t.Fatal(err)
	}
	msg := model.OutgoingMessage{Path: path, RandomID: 43, ReplyTo: 7, Round: &model.RoundNote{Side: 400, Duration: 1500 * time.Millisecond, Thumbnail: thumb.Bytes()}}
	topic := s.history.topicChat(5, model.Topic{ID: 3})
	e, err := s.enqueueOutgoing(t.Context(), 5, msg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	pending := s.History(5).Messages
	if len(pending) != 1 || pending[0].Kind != model.MessageRound || pending[0].Media.Thumbnail == nil || pending[0].ReplyToMessageID != 7 {
		t.Fatalf("pending: %+v", pending)
	}
	s.startOutgoing()
	if err := s.waitOutgoingResult(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	if len(server.singles) != 1 || server.uploads != 2 {
		t.Fatalf("%d sends and %d parts", len(server.singles), server.uploads)
	}
	req := server.singles[0]
	doc := req.Media.(*tg.InputMediaUploadedDocument)
	if doc.MimeType != "video/mp4" || doc.ForceFile || doc.Thumb == nil || req.ReplyTo.(*tg.InputReplyToMessage).ReplyToMsgID != 7 {
		t.Fatalf("round: %+v", doc)
	}
	msg.RandomID++
	msg.Path = filepath.Join(t.TempDir(), "topic.mp4")
	if err := os.WriteFile(msg.Path, []byte("topic bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(t.Context(), topic.ID, msg); err != nil {
		t.Fatal(err)
	}
	if len(server.singles) != 2 {
		t.Fatal("missing topic message")
	}
	reply := server.singles[1].ReplyTo.(*tg.InputReplyToMessage)
	if reply.TopMsgID != 3 || reply.ReplyToMsgID != 7 {
		t.Fatalf("topic reply: %+v", reply)
	}
	for _, a := range doc.Attributes {
		if v, ok := a.(*tg.DocumentAttributeVideo); ok && v.RoundMessage && v.SupportsStreaming && v.W == 400 && v.H == 400 && v.Duration == 1.5 {
			return
		}
	}
	t.Fatal("missing video message attribute")
}
