// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
	"testing"
)

func demoPrivateMedia(id int64) []model.Message {
	var rows []model.Message
	for i, k := range []model.MessageKind{model.MessagePhoto, model.MessageVideo, model.MessageFile, model.MessageMusic, model.MessageVoice} {
		rows = append(rows, model.Message{Key: model.MessageKey{ChatID: id, MessageID: model.MessageID(-2 - i)}, Kind: k, Media: &model.MessageMedia{FileName: "file", Size: 250}})
	}
	return rows
}

func TestSecretProfileSections(t *testing.T) {
	s := demoSecretPage("chat", secretchat.Established)
	defer s.clear()
	id := s.chat.ID
	messages := append(demoPrivateMedia(id), demoPrivateMedia(model.SecretDialogID(92))...)
	messages = append(messages, model.Message{Key: model.MessageKey{ChatID: id, MessageID: 55}, Kind: model.MessagePhoto, Media: &model.MessageMedia{}, MediaSpoiler: true})
	s.data = &secretConversation{id: id, history: model.History{Revision: 1, Messages: messages}}
	p := &chatInfo{secretView: s, chat: model.Chat{ID: 2, Kind: model.KindUser}, private: privateIndex{id: id}, kinds: privateSections}
	for j, k := range privateSections {
		p.section = k
		p.load(false)
		if p.loading || p.counts[k] != 1 || len(p.private.keys) != 1 || p.private.keys[0] != model.MessageID(-2-j) || p.selectable() {
			t.Fatal("mixed or missing private section", k)
		}
	}
	s.data.history = model.History{Revision: 2}
	p.indexPrivate()
	if len(p.visibleKinds()) != 0 || len(p.private.keys) != 0 {
		t.Fatal("deleted media retained")
	}
}

type previewDemo struct {
	*privateDemo
	requests chan string
}

func (s *previewDemo) PreviewLink(_ context.Context, target string) (*model.WebPreview, error) {
	s.requests <- target
	return &model.WebPreview{URL: target, Title: "Example"}, nil
}
func TestSecretPreviewConsent(t *testing.T) {
	p := demoSecretPage("chat", secretchat.Established)
	store := &previewDemo{p.store.(*privateDemo), make(chan string, 2)}
	c := newMessageComposer(&secretConversation{id: p.chat.ID, store: store}, func() {})
	defer c.cancel()
	c.chat = p.chat.ID
	c.draft(c.chat).editor.SetText("🔑 private https://example.org/a?x=3, extra https://example.com")
	c.submitText()
	if !c.consent.modal.Shown() || len(store.requests) != 0 || c.draft(c.chat).sending {
		t.Fatal("sent before consent")
	}
	c.consent.request(c)
	if page := <-c.consent.done; page == nil || page.Title != "Example" || <-store.requests != "https://example.org/a?x=3" {
		t.Fatal("preview was not scoped to the displayed URL")
	}
	c.consent.reset()
}
