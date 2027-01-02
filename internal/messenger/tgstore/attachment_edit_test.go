// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func attachPhoto(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 64, 48))); err != nil {
		t.Fatal(err)
	}
	return path
}

// albumServer keeps a chat's scheduled messages as Telegram does.
type albumServer struct {
	t         *testing.T
	rows      []*tg.Message
	next      int
	failsGone int
	edits     []*tg.MessagesEditMessageRequest
	sends     []*tg.MessagesSendMultiMediaRequest
}

func queuePhoto(id int64) *tg.MessageMediaPhoto {
	m := &tg.MessageMediaPhoto{}
	m.SetPhoto(&tg.Photo{ID: id, AccessHash: id, FileReference: []byte{1}, Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "x", W: 64, H: 48, Size: 9}}})
	return m
}

func (a *albumServer) all() (out []tg.MessageClass) {
	for _, m := range a.rows {
		out = append(out, m)
	}
	return out
}

func (a *albumServer) serve(in bin.Encoder) (bin.Encoder, error) {
	switch r := in.(type) {
	case *tg.UploadSaveFilePartRequest:
		return &tg.BoolTrue{}, nil
	case *tg.MessagesUploadMediaRequest:
		if _, ok := r.Media.(*tg.InputMediaUploadedPhoto); !ok {
			a.t.Errorf("uploaded %T", r.Media)
		}
		a.next++
		return queuePhoto(int64(1000 + a.next)), nil
	case *tg.MessagesGetScheduledMessagesRequest:
		out := new(tg.MessagesMessages)
		for _, id := range r.ID {
			for _, m := range a.rows {
				if m.ID == id {
					out.Messages = append(out.Messages, m)
				}
			}
		}
		return out, nil
	case *tg.MessagesGetScheduledHistoryRequest:
		return &tg.MessagesMessages{Messages: a.all()}, nil
	case *tg.MessagesSendMultiMediaRequest:
		a.sends = append(a.sends, r)
		up := new(tg.Updates)
		for _, item := range r.MultiMedia {
			a.next++
			m := scheduledRow(a.next, r.ScheduleDate, item.Message)
			m.SetGroupedID(99)
			m.SetMedia(queuePhoto(item.Media.(*tg.InputMediaPhoto).ID.(*tg.InputPhoto).ID))
			a.rows = append(a.rows, m)
			up.Updates = append(up.Updates, &tg.UpdateMessageID{RandomID: item.RandomID, ID: a.next}, &tg.UpdateNewScheduledMessage{Message: m})
		}
		return up, nil
	case *tg.MessagesDeleteScheduledMessagesRequest:
		if a.failsGone > 0 {
			a.failsGone--
			return nil, errors.New("refused")
		}
		var kept []*tg.Message
		for _, m := range a.rows {
			gone := false
			for _, id := range r.ID {
				gone = gone || id == m.ID
			}
			if !gone {
				kept = append(kept, m)
			}
		}
		a.rows = kept
		return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateDeleteScheduledMessages{Peer: &tg.PeerUser{UserID: 5}, Messages: r.ID}}}, nil
	case *tg.MessagesEditMessageRequest:
		a.edits = append(a.edits, r)
		for _, m := range a.rows {
			if m.ID == r.ID {
				a.next++
				m.Message = r.Message
				m.SetMedia(queuePhoto(int64(2000 + a.next)))
				return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewScheduledMessage{Message: m}}}, nil
			}
		}
	}
	return nil, errors.New("unexpected request")
}

func albumStore(t *testing.T) (*Store, *albumServer) {
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), &laterServer{})
	a := &albumServer{t: t, next: 2}
	date := int(time.Now().Add(time.Hour).Unix())
	for id := 1; id <= 2; id++ {
		m := scheduledRow(id, date, "")
		m.SetGroupedID(7)
		m.SetMedia(queuePhoto(int64(id)))
		a.rows = append(a.rows, m)
	}
	a.rows[0].Message, a.rows[0].Silent = "caption", true
	a.rows[0].SetReplyTo(&tg.MessageReplyHeader{ReplyToMsgID: 4})
	s.history.api = composerAPI(a.serve)
	if err := s.RefreshScheduledMessages(t.Context(), 5); err != nil {
		t.Fatal(err)
	}
	return s, a
}

// Telegram adds nothing to an album: it is scheduled anew, as it was, before
// the old one goes; and when that does not go, the new one is taken back.
func TestAddScheduledFiles(t *testing.T) {
	for _, fails := range []int{0, 1} {
		s, a := albumStore(t)
		date := a.rows[0].Date
		a.failsGone = fails
		var last, total int64
		err := s.AddScheduledFiles(t.Context(), 5, []model.ScheduledID{1, 2}, model.OutgoingFiles{Paths: []string{attachPhoto(t, "a.png")}}, "", func(d, n int64) { last, total = d, n })
		if (err != nil) != (fails > 0) {
			t.Fatal(err)
		}
		if len(a.sends) != 1 {
			t.Fatal("sent", len(a.sends))
		}
		r := a.sends[0]
		reply, _ := r.ReplyTo.(*tg.InputReplyToMessage)
		if len(r.MultiMedia) != 3 || r.ScheduleDate != date || !r.Silent || reply == nil || reply.ReplyToMsgID != 4 || r.MultiMedia[0].Message != "caption" ||
			r.MultiMedia[0].Media.(*tg.InputMediaPhoto).ID.(*tg.InputPhoto).ID != 1 || r.MultiMedia[2].Media.(*tg.InputMediaPhoto).ID.(*tg.InputPhoto).ID < 1000 {
			t.Fatalf("wrong album %+v", r)
		}
		if fails > 0 {
			q := requireSchedule(t, s, "caption", "")
			if q[0].ID != 1 {
				t.Fatal("the old album is not what is left")
			}
			continue
		}
		requireSchedule(t, s, "caption", "", "")
		if last == 0 || last > total {
			t.Fatal("progress", last, total)
		}
	}
}

func TestAddScheduledFilesRefuses(t *testing.T) {
	s, a := albumStore(t)
	if err := s.AddScheduledFiles(t.Context(), 5, []model.ScheduledID{1, 9}, model.OutgoingFiles{Paths: []string{attachPhoto(t, "a.png")}}, "", nil); err == nil {
		t.Fatal("added to a message that is gone")
	}
	paths := make([]string, 9)
	for i := range paths {
		paths[i] = attachPhoto(t, "a.png")
	}
	if err := s.AddScheduledFiles(t.Context(), 5, []model.ScheduledID{1, 2}, model.OutgoingFiles{Paths: paths}, "", nil); err == nil {
		t.Fatal("an album of eleven")
	}
	if len(a.sends) != 0 {
		t.Fatal("sent all the same")
	}
}

// A file of a scheduled message is replaced in the queue, never in the
// history, whose message may have the same id.
func TestEditScheduledAttachment(t *testing.T) {
	s, a := albumStore(t)
	q := requireSchedule(t, s, "caption", "")
	m := q[0].Message
	m.Key.MessageID, m.Scheduled = -77, &q[0]
	got, err := s.EditAttachment(t.Context(), m, model.AttachmentEdit{Path: attachPhoto(t, "b.png"), Text: "new"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.edits) != 1 || a.edits[0].ID != 1 || a.edits[0].ScheduleDate != a.rows[0].Date || a.edits[0].Message != "new" {
		t.Fatalf("asked %+v", a.edits)
	}
	if _, ok := a.edits[0].Media.(*tg.InputMediaUploadedPhoto); !ok {
		t.Fatalf("media %T", a.edits[0].Media)
	}
	if got.Key != m.Key || got.Scheduled == nil || got.Text != "new" || got.Media == nil || got.Media.ID == m.Media.ID {
		t.Fatalf("got %+v", got)
	}
}
