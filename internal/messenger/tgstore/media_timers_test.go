// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
	"komarugram/internal/testenv"
)

func timedPhoto(t *testing.T, s *Store, ttl int) model.Message {
	t.Helper()
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, FirstName: "Ann"}}, nil)
	s.history.histories[5] = &model.History{}
	raw := &tg.Message{ID: 10, PeerID: &tg.PeerUser{UserID: 5}, Date: 10, Media: &tg.MessageMediaPhoto{
		TTLSeconds: ttl, Photo: &tg.Photo{ID: 91, DCID: 2, Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "x", W: 10, H: 10, Size: 3}}},
	}}
	if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateNewMessage{Message: raw}}); err != nil {
		t.Fatal(err)
	}
	m := shown(t, s, 5, 10)
	if !m.TimedMedia() || !m.MediaSpoiler || m.MediaTTL != ttl {
		t.Fatalf("photo lost its timer: %+v", m)
	}
	if err := s.Cache().SaveMedia(t.Context(), m.Media.ID, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	return m
}

func awaitMediaExpiry(t *testing.T, s *Store, m model.Message) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, running := s.MediaDeadline(m.Key); !running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timer still running")
		}
		time.Sleep(time.Millisecond)
	}
}

// Kept after its time is out, an attachment is shown with pictures the history
// had no use for before: a video's poster, a photo's smaller sizes. They come
// while Telegram still gives them, before it is told that it was opened.
func TestCloudMediaPictures(t *testing.T) {
	for _, keep := range []bool{true, false} {
		s := testStore(t)
		s.SetKeep(model.Keep{Deleted: keep})
		s.SetGhost(model.Ghost{SendRead: true})
		read := make(chan struct{})
		var mu sync.Mutex
		var files []string
		s.history.pool = testMediaPool{tg.NewClient(telegram.InvokeFunc(func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
			mu.Lock()
			defer mu.Unlock()
			select {
			case <-read:
				return errors.New("asked for after the receipt")
			default:
			}
			size := ""
			switch l := in.(*tg.UploadGetFileRequest).Location.(type) {
			case *tg.InputPhotoFileLocation:
				size = "photo " + l.ThumbSize
			case *tg.InputDocumentFileLocation:
				size = "video " + l.ThumbSize
			}
			files = append(files, size)
			var b bin.Buffer
			if err := (&tg.UploadFile{Type: &tg.StorageFileJpeg{}, Bytes: []byte("abc")}).Encode(&b); err != nil {
				return err
			}
			return out.Decode(&b)
		}))}
		s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
			if _, ok := in.(*tg.MessagesReadMessageContentsRequest); ok {
				mu.Lock()
				close(read)
				mu.Unlock()
			}
			return &tg.MessagesAffectedMessages{}, nil
		})
		s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, FirstName: "Ann"}}, nil)
		s.history.histories[5] = &model.History{}
		sizes := []tg.PhotoSizeClass{&tg.PhotoSize{Type: "m", W: 10, H: 10, Size: 3}, &tg.PhotoSize{Type: "x", W: 80, H: 80, Size: 3}}
		message := func(id int, media tg.MessageMediaClass) model.Message {
			raw := &tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: 5}, Date: id, Media: media}
			if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateNewMessage{Message: raw}}); err != nil {
				t.Fatal(err)
			}
			return shown(t, s, 5, model.MessageID(id))
		}
		m := message(10, &tg.MessageMediaPhoto{TTLSeconds: 10, Photo: &tg.Photo{ID: 91, DCID: 2, Sizes: sizes}})
		if keep {
			m = message(11, &tg.MessageMediaDocument{TTLSeconds: 10, Document: &tg.Document{ID: 92, DCID: 2, Size: 3, MimeType: "video/mp4", Thumbs: sizes,
				Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeVideo{W: 80, H: 80, Duration: 1}}}})
		}
		if _, ok := s.OpenTimedMedia(m); !ok {
			t.Fatal("not opened")
		}
		select {
		case <-read:
		case <-time.After(10 * time.Second):
			t.Fatal("no receipt")
		}
		mu.Lock()
		got := slices.Clone(files)
		mu.Unlock()
		if !keep {
			if len(got) != 0 {
				t.Fatal("pictures of what is not kept", got)
			}
			continue
		}
		if m.Media.Thumbnail == nil || len(got) == 0 {
			t.Fatal("no poster before the receipt", got)
		}
		s.mediaTimers.mu.Lock()
		s.mediaTimers.items[0].Until = time.Now()
		s.mediaTimers.signal()
		s.mediaTimers.mu.Unlock()
		awaitMediaExpiry(t, s, m)
		kept := shown(t, s, 5, 11)
		if !kept.Deleted || kept.Media.Thumbnail == nil {
			t.Fatal("not kept")
		}
		poster := kept.WithMedia(kept.Media.Thumbnail)
		if b, err := s.CachedMedia(t.Context(), poster); err != nil || string(b) != "abc" {
			t.Fatalf("the poster is asked of Telegram again: %q %v", b, err)
		}
	}
}

func TestCloudMediaReceipt(t *testing.T) {
	testenv.Waits(t, "for the content receipt")
	s := testStore(t)
	m := timedPhoto(t, s, model.ViewOnce)
	s.SetGhost(model.Ghost{SendRead: true})
	reads := make(chan int, 2)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		if req, ok := in.(*tg.MessagesReadMessageContentsRequest); ok {
			for _, id := range req.ID {
				reads <- id
			}
		}
		return &tg.MessagesAffectedMessages{}, nil
	})
	if _, ok := s.OpenTimedMedia(m); !ok {
		t.Fatal("could not open view")
	}
	select {
	case id := <-reads:
		if id != 10 {
			t.Fatalf("receipt for %d", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no content receipt")
	}
	s.contentsRead(0, []int{10}, 0)
	if until, ok := s.MediaDeadline(m.Key); !ok || !until.IsZero() {
		t.Fatal("own receipt closed the view")
	}
	s.CloseTimedMedia(m.Key)
	awaitMediaExpiry(t, s, m)
}

func TestCloudMediaTimers(t *testing.T) {
	for _, keep := range []bool{false, true} {
		s := testStore(t)
		s.SetKeep(model.Keep{Deleted: keep})
		m := timedPhoto(t, s, 10)
		if _, running := s.MediaDeadline(m.Key); running {
			t.Fatal("reading started timer")
		}
		until, ok := s.OpenTimedMedia(m)
		if !ok || until.IsZero() {
			t.Fatal("timer did not start")
		}
		s.CloseTimedMedia(m.Key)
		if again, ok := s.OpenTimedMedia(m); !ok || !again.Equal(until) {
			t.Fatal("reopening extended timer")
		}
		s.mediaTimers.mu.Lock()
		s.mediaTimers.items[0].Until = time.Now()
		s.mediaTimers.signal()
		s.mediaTimers.mu.Unlock()
		awaitMediaExpiry(t, s, m)
		rows := s.History(5).Messages
		if keep && (len(rows) != 1 || !rows[0].Deleted || rows[0].TimedMedia()) || !keep && len(rows) != 0 {
			t.Fatalf("keep=%v: %v", keep, rows)
		}
		b, err := s.Cache().Media(t.Context(), m.Media.ID)
		if err != nil || keep != bytes.Equal(b, []byte("abc")) {
			t.Fatalf("keep=%v: media %q %v", keep, b, err)
		}
		if _, ok := s.OpenTimedMedia(m); ok {
			t.Fatal("reopened stale attachment")
		}
	}
}

func TestCloudMediaRemoteRead(t *testing.T) {
	s := testStore(t)
	m := timedPhoto(t, s, 5)
	if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateReadMessagesContents{Messages: []int{10}, Date: int(time.Now().Unix()) - 10}}); err != nil {
		t.Fatal(err)
	}
	awaitMediaExpiry(t, s, m)
	if len(s.History(5).Messages) != 0 {
		t.Fatal("reading on another device restarted a spent timer")
	}
}

func TestCloudMediaEmptyEdit(t *testing.T) {
	s := testStore(t)
	s.SetKeep(model.Keep{Deleted: true})
	m := timedPhoto(t, s, model.ViewOnce)
	empty := &tg.Message{ID: 10, PeerID: &tg.PeerUser{UserID: 5}, Date: 10, Media: &tg.MessageMediaPhoto{TTLSeconds: model.ViewOnce}}
	if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateEditMessage{Message: empty}}); err != nil {
		t.Fatal(err)
	}
	if got := shown(t, s, 5, 10); !got.Deleted || got.Media == nil || got.Media.ID != m.Media.ID {
		t.Fatalf("empty update replaced local photo: %+v", got)
	}
}

func TestCloudMediaOnceRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	open := func() *Store {
		s := New(nil)
		s.SetKeep(model.Keep{Deleted: true})
		if err := s.Configure(context.Background(), "a", path, nil); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := open()
	m := timedPhoto(t, s, model.ViewOnce)
	if until, ok := s.OpenTimedMedia(m); !ok || !until.IsZero() {
		t.Fatal("one view was not opened")
	}
	if _, ok := s.OpenTimedMedia(m); ok {
		t.Fatal("granted a second simultaneous view")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	awaitMediaExpiry(t, s, m)
	empty := &tg.Message{ID: 10, PeerID: &tg.PeerUser{UserID: 5}, Date: 10, Media: &tg.MessageMediaPhoto{TTLSeconds: model.ViewOnce}}
	if err := s.Handle(t.Context(), &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateEditMessage{Message: empty}, &tg.UpdateDeleteMessages{Messages: []int{10}}}}); err != nil {
		t.Fatal(err)
	}
	row, ok, err := s.Cache().Message(t.Context(), 5, 10)
	if err != nil || !ok || !row.Deleted || row.Media == nil || !s.Cache().ProtectedMedia(m.Media.ID) {
		t.Fatalf("lost retained view after restart: %v %+v", err, row)
	}
	if b, err := s.CachedMedia(t.Context(), row); err != nil || string(b) != "abc" {
		t.Fatalf("lost bytes %q %v", b, err)
	}
}
