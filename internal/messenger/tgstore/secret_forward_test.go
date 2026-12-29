// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"testing"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// What goes to a secret chat is a copy: the text with the formatting the
// protocol has, the files as they are, nothing of who wrote it, in order.
func TestForwardSecret(t *testing.T) {
	s := testStore(t)
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, FirstName: "Ann", AccessHash: 1}}, nil)
	ctx := t.Context()
	keep := func(id string, data []byte) *model.MessageMedia {
		t.Helper()
		if err := s.Cache().SaveMedia(ctx, id, data); err != nil {
			t.Fatal(err)
		}
		return &model.MessageMedia{ID: id, Size: int64(len(data))}
	}
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 120, 80)), nil); err != nil {
		t.Fatal(err)
	}
	photo := keep("photo/1", picture.Bytes())
	photo.Width, photo.Height = 120, 80
	voice := keep("document/2", []byte("opus"))
	voice.Duration, voice.Waveform, voice.MIMEType = 3*time.Second, []byte{7}, "audio/ogg"
	file := keep("document/3", []byte("report"))
	file.FileName = "../report.pdf"

	message := func(id model.MessageID, m model.Message) model.Message {
		m.Key = model.MessageKey{ChatID: 5, MessageID: id}
		m.SenderID, m.SenderName, m.ForwardName = 5, "Ann", "Bob"
		return m
	}
	msgs := []model.Message{
		message(1, model.Message{Text: "🙂 hi @ann", Entities: []model.Entity{{Kind: model.EntityEmoji, Length: 2, DocumentID: 9}, {Kind: model.EntityBold, Offset: 3, Length: 2}, {Kind: "mention", Offset: 6, Length: 4}},
			WebPage: &model.WebPreview{URL: "https://example.org/", Title: "Example", Photo: &model.MessageMedia{ID: "photo/8"}}}),
		message(2, model.Message{Kind: model.MessagePhoto, Media: photo, Text: "caption", GroupedID: 40}),
		message(3, model.Message{Kind: model.MessagePhoto, Media: photo, GroupedID: 40}),
		message(4, model.Message{Kind: model.MessageVoice, Media: voice}),
		message(5, model.Message{Kind: model.MessageFile, Media: file, Text: "read"}),
		message(6, model.Message{Contact: &model.Contact{FirstName: "Bob", Phone: "+1"}}),
		message(7, model.Message{Place: &model.Place{Lat: 1, Long: 2, Live: time.Hour}}),
	}
	type sent struct {
		op   secretchat.Operation
		u    secretchat.Upload
		data []byte
	}
	var got []sent
	done := make(chan struct{})
	forward := func(msgs []model.Message, options model.ForwardOptions) error {
		return s.forwardSecret(ctx, msgs, options, func(_ context.Context, op secretchat.Operation) error {
			v := sent{op: op}
			if len(op.Files) == 1 {
				v.u = op.Files[0]
				if v.u.Prepare != nil {
					u, err := v.u.Prepare()
					if err != nil {
						return err
					}
					v.u, v.data = u, u.Data
				}
				if v.u.Open != nil {
					r, err := v.u.Open()
					if err != nil {
						return err
					}
					v.data, _ = io.ReadAll(r)
					r.Close()
				}
			}
			got = append(got, v)
			if len(got) == cap(got) {
				close(done)
			}
			return nil
		})
	}
	wait := func() {
		t.Helper()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			f, _ := s.TakeSendFailure()
			t.Fatal("not all was sent", len(got), f.Text)
		}
	}
	got = make([]sent, 0, len(msgs)+1)
	if err := forward(msgs, model.ForwardOptions{Silent: true}); err != nil {
		t.Fatal(err)
	}
	// A text alone does not overtake the files before it.
	if err := forward([]model.Message{message(8, model.Message{Text: "last"})}, model.ForwardOptions{}); err != nil {
		t.Fatal(err)
	}
	wait()

	text := got[0].op
	if text.Kind != secretchat.SendText || !text.Silent || text.Text != "🙂 hi @ann" || len(text.Entities) != 2 || text.Entities[0].DocumentID != 9 || text.Entities[1].Kind != model.EntityBold || text.WebPage == nil || text.WebPage.Photo != nil || text.WebPage.Title != "Example" {
		t.Fatalf("text %+v", text)
	}
	if v := got[1]; v.op.Text != "caption" || v.u.Kind != model.MessagePhoto || !bytes.Equal(v.data, picture.Bytes()) || v.u.ThumbW == 0 || v.u.Group == 0 || v.u.Group == 40 || v.u.Group != got[2].u.Group {
		t.Fatalf("album %+v", v.op)
	}
	if v := got[3]; v.u.Kind != model.MessageVoice || string(v.data) != "opus" || v.u.Media.FileName != "voice.ogg" || v.u.Media.Duration != 3*time.Second || len(v.u.Media.Waveform) != 1 || v.u.Group != 0 {
		t.Fatalf("voice %+v", v.u.Media)
	}
	if v := got[4]; string(v.data) != "report" || v.u.Media.FileName != "report.pdf" || v.u.Media.ID != "" || v.op.Text != "read" {
		t.Fatalf("file %+v", v.u.Media)
	}
	if got[5].u.Contact == nil || got[6].u.Place == nil || got[6].u.Place.Live != 0 || got[7].op.Text != "last" {
		t.Fatal("contact, place or order")
	}
	if b, err := s.Media(ctx, msgs[1]); err != nil || !bytes.Equal(b, picture.Bytes()) {
		t.Fatal("the photo kept was wiped", err)
	}

	got, done = make([]sent, 0, 1), make(chan struct{})
	if err := forward(msgs[1:2], model.ForwardOptions{DropAuthor: true, DropCaptions: true}); err != nil {
		t.Fatal(err)
	}
	wait()
	if got[0].op.Text != "" || got[0].u.Group != 0 {
		t.Fatal("caption or album kept")
	}
	if _, failed := s.TakeSendFailure(); failed {
		t.Fatal("told of a failure")
	}
}

func TestForwardSecretRefused(t *testing.T) {
	s := testStore(t)
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, AccessHash: 1}}, []tg.ChatClass{&tg.Channel{ID: 6, Broadcast: true, Noforwards: true, AccessHash: 1}})
	never := func(context.Context, secretchat.Operation) error { t.Fatal("sent"); return nil }
	protected := peerID(&tg.PeerChannel{ChannelID: 6})
	for name, m := range map[string]model.Message{
		"poll":            {Kind: model.MessagePoll, Text: "?"},
		"service":         {Kind: model.MessageService, Text: "joined"},
		"article":         {Text: "summary", Rich: &model.RichPage{}},
		"timed":           {Kind: model.MessagePhoto, Media: &model.MessageMedia{}, MediaTTL: 5},
		"protected":       {Text: "x", NoForwards: true},
		"protected chat":  {Text: "x", Key: model.MessageKey{ChatID: protected}},
		"of a secret one": {Text: "x", Key: model.MessageKey{ChatID: model.SecretDialogID(3)}},
	} {
		if m.Key.ChatID == 0 {
			m.Key.ChatID = 5
		}
		m.Key.MessageID = 1
		// With one that may go: none does.
		msgs := []model.Message{{Key: model.MessageKey{ChatID: 5, MessageID: 2}, Text: "fine"}, m}
		if err := s.forwardSecret(t.Context(), msgs, model.ForwardOptions{}, never); !errors.Is(err, model.ErrSecretForward) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := s.ForwardToSecret(t.Context(), []model.Message{{Text: "x"}}, model.SecretDialogID(3), model.ForwardOptions{}); err == nil {
		t.Fatal("sent to a chat that is not there")
	}

	// A file that does not come is told later, and the rest goes.
	sent := make(chan string, 2)
	msgs := []model.Message{
		{Key: model.MessageKey{ChatID: 5, MessageID: 1}, Kind: model.MessageFile, Media: &model.MessageMedia{ID: "document/404", Size: 10}},
		{Key: model.MessageKey{ChatID: 5, MessageID: 2}, Text: "after"},
	}
	if err := s.forwardSecret(t.Context(), msgs, model.ForwardOptions{}, func(_ context.Context, op secretchat.Operation) error {
		if len(op.Files) == 1 {
			u, err := op.Files[0].Prepare()
			if err == nil {
				_, err = u.Open()
			}
			return err
		}
		sent <- op.Text
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if text := <-sent; text != "after" {
		t.Fatal(text)
	}
	for i := 0; ; i++ {
		if f, ok := s.TakeSendFailure(); ok {
			if !f.Secret {
				t.Fatalf("%+v", f)
			}
			break
		}
		if i > 500 {
			t.Fatal("the failure was not told")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
