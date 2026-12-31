// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

type gigaDemo struct {
	*mockstore.Store
	calls  int
	reject bool
}

func (s *gigaDemo) ConvertToGigagroup(ctx context.Context, id int64) error {
	s.calls++
	if s.reject {
		return model.ErrGroupTooSmall
	}
	return s.Store.ConvertToGigagroup(ctx, id)
}

func (h *columnHarness) gigagroupOffer() *managePage {
	h.t.Helper()
	h.a.store.(*mockstore.Store).AddGigagroups()
	m := h.manageSupergroup(mockstore.DemoLargeGroup)
	l := h.a.catalog()
	m.top().scroll.list.Position.Offset = 5000
	h.frames(3)
	h.tap(m.text(l, "permissions"))
	waitFor(h.t, "permissions", h.frame, func() bool { return m.top().key == "permissions" })
	m.top().scroll.list.Position.Offset = 5000
	h.frames(3)
	waitFor(h.t, "broadcast group offer", h.frame, func() bool { return h.shows(m.text(l, "gigagroup")) })
	return m
}

func TestGigagroupConfirmation(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.gigagroupOffer()
	l := h.a.catalog()
	s := &gigaDemo{Store: h.a.store.(*mockstore.Store)}
	m.store = s
	m.title.editor.SetText("Unsaved title")
	m.takeFields()
	old := s.History(m.id)
	h.tap(m.text(l, "gigagroup"))
	waitFor(t, "broadcast group explanation", h.frame, func() bool { return m.top().key == "gigagroup" && h.shows(m.text(l, "convert")) })
	confirm := func() {
		t.Helper()
		h.tap(m.text(l, "convert"))
		waitFor(t, "permanent warning", h.frame, m.question.Entered)
		if m.prompt != m.text(l, "gigaWarning") {
			t.Fatal(m.prompt)
		}
	}
	confirm()
	h.escape()
	waitFor(t, "cancel", h.frame, func() bool { return !m.question.Shown() })
	if s.calls != 0 || m.original.Gigagroup || m.top().key != "gigagroup" {
		t.Fatal("converted before confirmation")
	}
	s.reject = true
	confirm()
	h.tap(m.text(l, "convert"))
	waitFor(t, "server refusal", h.frame, func() bool { return !m.busy() && h.shows(m.text(l, "tooSmall")) })
	if s.calls != 1 || m.original.Gigagroup || m.draft.Gigagroup {
		t.Fatal("published refused conversion")
	}
	s.reject = false
	confirm()
	h.tap(m.text(l, "convert"))
	waitFor(t, "broadcast group", h.frame, func() bool { return len(m.stack) == 1 && m.original.Gigagroup && !m.busy() })
	if s.calls != 2 || m.id != mockstore.DemoLargeGroup || h.a.selected != m.id || m.draft.Title != "Unsaved title" || !m.dirty() || m.original.Title == m.draft.Title {
		t.Fatal("lost the chat or the draft", s.calls, m.id, m.draft.Title)
	}
	if h.shows(m.text(l, "permissions")) || !m.draft.Gigagroup || !h.shows(m.text(l, "blacklist")) {
		t.Fatal("stale group management")
	}
	if now := s.History(m.id); now.Revision != old.Revision || len(now.Messages) != len(old.Messages) || now.Messages[0].Key != old.Messages[0].Key {
		t.Fatal("history changed")
	}
}

func TestGigagroupMember(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	s := h.a.store.(*mockstore.Store)
	s.AddGigagroups()
	h.a.open(chatPick{ID: mockstore.DemoGigaMember})
	l := h.a.catalog()
	waitFor(t, "notification controls", h.frame, func() bool { return h.shows(l.T("composer.mute")) })
	h.tap(l.T("composer.mute"))
	waitFor(t, "mute", h.frame, func() bool { return s.ChatMuted(mockstore.DemoGigaMember) })
	if s.CanManage(mockstore.DemoGigaMember) || !s.CanManage(mockstore.DemoGigaAdmin) {
		t.Fatal("wrong management access")
	}
}
