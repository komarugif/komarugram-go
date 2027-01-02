// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func TestEphemeralMenu(t *testing.T) {
	h := newMenuHarness(t, func(_ *menuStore, m []model.Message) {
		m[2].Key.MessageID = -777
		m[2].Ephemeral = &model.Ephemeral{CanReply: true}
	})
	h.openMenu(-777)
	actions := h.page.messageMenu.shown
	if !slices.Contains(actions, actionReply) || !slices.Contains(actions, actionEphemeralAbout) || slices.Contains(actions, actionSelect) || slices.Contains(actions, actionEdit) || slices.Contains(actions, actionCopyLink) {
		t.Fatal(actions)
	}
	h.choose(actionReply)
	d := h.page.composer.draft(1)
	if d.reply == nil || d.reply.Key.MessageID != -777 {
		t.Fatal("missing reply")
	}
	h.frame()
	h.router.Queue(key.EditEvent{Text: "only the bot"})
	h.frame()
	h.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	waitFor(t, "private reply", h.frame, func() bool { return d.reply == nil })
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	if len(h.store.sent) != 1 || h.store.sent[0].ReplyTo != -777 {
		t.Fatal("lost recipient")
	}
}

func TestEphemeralDemo(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	s := h.a.store.(*mockstore.Store)
	s.AddEphemeral()
	h.a.open(chatPick{ID: mockstore.DemoEphemeral})
	p := h.a.history
	waitFor(t, "private answer", h.frame, func() bool { return len(p.messages) == 4 && h.shows("Проверить место") })
	before := s.History(mockstore.DemoEphemeral)
	h.tap("Проверить место")
	waitFor(t, "bot edit", h.frame, func() bool { return len(p.messages) == 4 && len(p.messages[3].Buttons) == 0 })
	if after := s.History(mockstore.DemoEphemeral); len(before.Messages) != 2 || len(after.Messages) != 2 || after.Messages[1].Text != before.Messages[1].Text {
		t.Fatal("bot changed public history")
	}
	l := h.a.catalog()
	d := &p.privateReport
	d.open(p.messages[3].Key)
	waitFor(t, "report prompt", h.frame, d.modal.Entered)
	h.tap(l.T("ephemeral.report"))
	waitFor(t, "report choices", h.frame, func() bool { return h.shows("Спам") })
	h.tap("Спам")
	waitFor(t, "optional comment", h.frame, func() bool { return d.comment != nil && h.shows(l.T("composer.send")) })
	h.tap(l.T("composer.send"))
	waitFor(t, "report sent", h.frame, func() bool { return !d.modal.Shown() })
}

func TestRenderEphemeral(t *testing.T) {
	dir := os.Getenv("EPHEMERAL_PNG_DIR")
	if dir == "" {
		t.Skip("set EPHEMERAL_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		h.a.store.(*mockstore.Store).AddEphemeral()
		h.a.open(chatPick{ID: mockstore.DemoEphemeral})
		waitFor(t, "private message", h.frame, func() bool { return len(h.a.history.messages) >= 4 })
		win, err := headless.NewWindow(phoneSize.X, phoneSize.Y)
		if err != nil {
			t.Fatal(err)
		}
		defer win.Release()
		h.frames(12)
		saveInfoFrame(t, win, &h.ops, phoneSize, filepath.Join(dir, "ephemeral.png"))
	})
}
