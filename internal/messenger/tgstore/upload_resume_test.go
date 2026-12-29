// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

func TestCloudPartResume(t *testing.T) {
	s := New(nil)
	defer s.Close()
	ctx := t.Context()
	calls := 0
	api := composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		calls++
		if _, ok := in.(*tg.UploadSaveBigFilePartRequest); !ok {
			t.Fatal("unexpected upload request")
		}
		return &tg.BoolTrue{}, nil
	})
	e := new(outgoingEntry)
	u := s.resumeUpload(api, e, 3)
	q := &tg.UploadSaveBigFilePartRequest{FileID: u.state.ID, FilePart: 2, FileTotalParts: 8, Bytes: []byte("file")}
	if _, err := u.UploadSaveBigFilePart(ctx, q); err != nil {
		t.Fatal(err)
	}
	buf, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	restored := new(outgoingEntry)
	if err := json.Unmarshal(buf, restored); err != nil {
		t.Fatal(err)
	}
	v := s.resumeUpload(api, restored, 3)
	if v.state.ID != q.FileID {
		t.Fatal("lost file handle")
	}
	if _, err := v.UploadSaveBigFilePart(ctx, q); err != nil || calls != 1 {
		t.Fatal("repeated confirmed chunk", calls, err)
	}
	q.Bytes = []byte("edit")
	if _, err := v.UploadSaveBigFilePart(ctx, q); err != nil || calls != 2 {
		t.Fatal("ignored changed chunk", calls, err)
	}
	v.complete()
	if restored.Uploads[3] != nil {
		t.Fatal("consumed file handle retained")
	}
}

func TestPreviewRequest(t *testing.T) {
	s := New(nil)
	defer s.Close()
	target := "https://example.org/article"
	var requests int
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		requests++
		r, ok := in.(*tg.MessagesGetWebPagePreviewRequest)
		if !ok || r.Message != target || len(r.Entities) != 0 {
			t.Fatal("unexpected preview context")
		}
		return &tg.MessagesWebPagePreview{Media: &tg.MessageMediaWebPage{Webpage: &tg.WebPage{Title: "Example", URL: target}}}, nil
	})
	for _, unsafe := range []string{"file:///tmp/x", "https://alice@example.org", "https://example.org/ private"} {
		if _, err := s.PreviewLink(t.Context(), unsafe); err == nil {
			t.Fatal("invalid address")
		}
	}
	page, err := s.PreviewLink(t.Context(), target)
	if err != nil || page.Title != "Example" || page.URL != target || requests != 1 {
		t.Fatal("preview", err)
	}
	s.SetReadOnly()
	if _, err := s.PreviewLink(t.Context(), target); err == nil || requests != 1 {
		t.Fatal("read-only request")
	}
}

func TestSecretLargeSource(t *testing.T) {
	path := t.TempDir() + "/large.bin"
	if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, model.MaxMediaBytes+1); err != nil {
		t.Fatal(err)
	}
	files := &model.OutgoingFiles{Paths: []string{path}, Documents: true}
	u, err := secretUpload(t.Context(), path, model.OutgoingMessage{Files: files}, files, 0, secretchat.MaxFileSize)
	if err != nil || u.Open == nil || len(u.Data) != 0 || u.Media.Size != model.MaxMediaBytes+1 {
		t.Fatal("large source not streamed", err)
	}
}

func TestCloudPreviewChoice(t *testing.T) {
	s := testStore(t)
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	const chosen = "https://example.org/second"
	msg := model.OutgoingMessage{RandomID: 1, Text: "https://example.org/first " + chosen}
	var plain, preview bool
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesSendMessageRequest:
			plain = r.NoWebpage && r.RandomID == 1
			return &tg.UpdateShortSentMessage{ID: 9, Date: 10}, nil
		case *tg.MessagesSendMediaRequest:
			page, ok := r.Media.(*tg.InputMediaWebPage)
			preview = ok && page.URL == chosen && r.RandomID == 2 && r.Message == msg.Text
			return &tg.UpdateShortSentMessage{ID: 10, Date: 11}, nil
		default:
			return nil, errNotConnected
		}
	})
	if err := s.Send(t.Context(), 5, msg); err != nil || !plain {
		t.Fatal("automatic preview enabled", err)
	}
	msg.RandomID = 2
	msg.WebPage = &model.WebPreview{URL: chosen}
	if err := s.Send(t.Context(), 5, msg); err != nil || !preview {
		t.Fatal("approved link missing", err)
	}
}
