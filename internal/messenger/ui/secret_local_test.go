// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

type localDraftDemo struct {
	*privateDemo
	saved *model.Draft
}

func (d *localDraftDemo) SecretDraft(context.Context, int64) (*model.Draft, error) {
	return d.saved, nil
}
func (d *localDraftDemo) SaveSecretDraft(_ context.Context, _ int64, v *model.Draft) error {
	d.saved = v
	return nil
}

func TestSecretLocalDraft(t *testing.T) {
	p := demoSecretPage("chat", secretchat.Established)
	store := &localDraftDemo{privateDemo: p.store.(*privateDemo)}
	p.store = store
	p.data = &secretConversation{store: store, id: p.chat.ID}
	p.page = newChatPage(p.data, func() {})
	defer p.clear()
	p.draftLoaded = true
	d := p.page.composer.draft(p.chat.ID)
	d.reply = &model.Message{Key: model.MessageKey{ChatID: p.chat.ID, MessageID: -2}, Text: "expires"}
	d.editor.SetText("draft")
	d.entities = []model.Entity{{Kind: model.EntityBold, Length: 5}}
	p.saveDraft(layout.Context{}, true)
	if store.saved == nil || store.saved.ReplyTo != -2 || store.saved.Text != "draft" {
		t.Fatal("missing reply draft")
	}
	delete(p.page.composer.drafts, p.chat.ID)
	p.restoreDraft([]model.Message{*d.reply})
	restored := p.page.composer.draft(p.chat.ID)
	if restored.reply == nil || restored.reply.Key.MessageID != -2 || restored.editor.Text() != "draft" || len(restored.entities) != 1 {
		t.Fatal("draft not restored")
	}
	p.data.restored = false
	delete(p.page.composer.drafts, p.chat.ID)
	p.restoreDraft(nil)
	if p.page.composer.draft(p.chat.ID).reply != nil {
		t.Fatal("expired target restored")
	}
}

type timerDemo struct {
	*menuStore
	periods chan int
}

func (*timerDemo) CanSetHistoryTimer(int64) bool { return true }
func (d *timerDemo) SetHistoryTimer(_ context.Context, _ int64, period int) error {
	d.periods <- period
	return nil
}

func TestCloudTimerMenu(t *testing.T) {
	var demo *timerDemo
	h := newMenuHarnessOn(t, nil, func(s *menuStore) model.ConversationStore { demo = &timerDemo{s, make(chan int, 1)}; return demo })
	l := localization.For("en")
	frame := func() { headFrame(h) }
	h.page.chatMenu.open = true
	for range 24 {
		frame()
	}
	clickLabel(t, &h.router, l.T("chat_menu.auto_delete"), 0)
	for range 24 {
		frame()
	}
	if !h.page.historyTimer.modal.Shown() {
		t.Fatal("timer did not open")
	}
	clickLabel(t, &h.router, l.Count("duration.days", 7, nil), 0)
	waitFor(t, "auto-delete setting", frame, func() bool { return len(demo.periods) == 1 })
	if got := <-demo.periods; got != 604800 {
		t.Fatal(got)
	}
}

func TestRenderCloudTimer(t *testing.T) {
	dir := os.Getenv("ACCOUNTS_PNG_DIR")
	if dir == "" {
		t.Skip("set ACCOUNTS_PNG_DIR")
	}
	rendering(t, func(t *testing.T) {
		h := newMenuHarnessOn(t, nil, func(s *menuStore) model.ConversationStore { return &timerDemo{menuStore: s} })
		p := h.page
		p.historyTimer.open(1)
		l := localization.For("ru")
		c := model.Chat{ID: 1, Title: "Анна", Kind: model.KindUser}
		renderFrames(t, image.Pt(410, 700), filepath.Join(dir, "cloud-timer.png"), func(gtx layout.Context) {
			p.images.BeginFrame()
			p.media.BeginFrame()
			layoutChatPage(gtx, c, l, avatar, nil, nil, func(gtx layout.Context) layout.Dimensions { return p.Layout(gtx, c, l, false) }, p)
			p.media.EndFrame()
			p.images.EndFrame()
		})
	})
}
