// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// keepStore has the edits of messages.
type keepStore struct {
	*menuStore
}

func (s *keepStore) SetKeep(model.Keep) {}
func (s *keepStore) MessageEdits(_ context.Context, m model.Message) ([]model.Message, error) {
	first := m
	first.Text, first.EditedAt = "first", time.Time{}
	return []model.Message{first}, nil
}

// A message kept deleted takes no reply, forward or reaction, and says it
// was deleted; an edited one offers the history of its edits.
func TestKeptMessages(t *testing.T) {
	h := newMenuHarnessOn(t, func(_ *menuStore, messages []model.Message) {
		messages[4].Deleted = true
		messages[5].EditedAt = time.Unix(2000, 0)
	}, func(s *menuStore) model.ConversationStore {
		return &keepStore{menuStore: s}
	})
	p := h.page
	p.newEditsPage = func(source model.ConversationStore) *chatPage { return newChatPage(source, func() {}) }
	deleted, _ := p.messageByID(5)
	if p.canReact(deleted) || p.canReply(deleted) {
		t.Fatal("a deleted message takes a reaction or a reply")
	}
	h.openMenu(5)
	for _, a := range []menuAction{actionReply, actionForward} {
		if slices.Contains(p.messageMenu.shown, a) {
			t.Fatalf("a deleted message offers %d", a)
		}
	}
	p.closeMenu()
	h.frames(30)
	h.openMenu(6)
	if !slices.Contains(p.messageMenu.shown, actionEdits) {
		t.Fatal("an edited message does not offer its edits")
	}
	h.choose(actionEdits)
	if !p.edits.open() || p.edits.shown.Key.MessageID != 6 {
		t.Fatal("the history of edits did not open")
	}
	if got := localization.For("ru").T("history.deleted_mark"); got != "🧹" {
		t.Fatalf("the mark is %q", got)
	}
}

// translateStore translates.
type translateStore struct {
	*menuStore
	asked []model.MessageID
}

func (s *translateStore) Translate(_ context.Context, _ int64, id model.MessageID, text string, to string) (string, error) {
	s.asked = append(s.asked, id)
	return to + ": " + text, nil
}

// The menu translates a message into the interface's language, where it is.
func TestTranslateMenu(t *testing.T) {
	store := &translateStore{}
	h := newMenuHarnessOn(t, nil, func(s *menuStore) model.ConversationStore {
		store.menuStore = s
		return store
	})
	p := h.page
	h.openMenu(4)
	if !slices.Contains(p.messageMenu.shown, actionTranslate) {
		t.Fatal("the menu does not translate")
	}
	h.choose(actionTranslate)
	shown := func() model.Message {
		return p.messages[slices.IndexFunc(p.messages, func(m model.Message) bool { return m.Key.MessageID == 4 })]
	}
	waitFor(t, "the translation", h.frame, func() bool { return shown().Translated == model.TranslationShown })
	if shown().Text != "en: Message 4" {
		t.Fatalf("translated %q", shown().Text)
	}
	// The same item of the menu gives the original back, and the translation
	// again with nothing asked for.
	h.openMenu(4)
	if label := p.menuLabel(actionTranslate, localization.For("en")); label != localization.For("en").T("translate.show_original") {
		t.Errorf("the menu of a message translated says %q", label)
	}
	h.choose(actionTranslate)
	waitFor(t, "the original", h.frame, func() bool { return shown().Translated == 0 && shown().Text == "Message 4" })
	h.openMenu(4)
	h.choose(actionTranslate)
	waitFor(t, "the translation again", h.frame, func() bool { return shown().Text == "en: Message 4" })
	if len(store.asked) != 1 {
		t.Errorf("Telegram was asked %v", store.asked)
	}
}
