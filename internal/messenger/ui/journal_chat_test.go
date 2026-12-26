// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

func (h *columnHarness) chatEvents(chat int64) *chatPage {
	h.a.open(chatPick{ID: chat})
	p := h.a.history
	waitFor(h.t, "open chat", h.frame, func() bool { return p.chat == chat })
	if !slices.Contains(p.chatMenuActions(), chatMenuJournal) {
		h.t.Fatal("no journal in the menu")
	}
	p.openJournal()
	waitFor(h.t, "journal messages", h.frame, func() bool { return p.top() != p && len(p.top().messages) > 0 })
	return p.top()
}

func TestJournalChat(t *testing.T) {
	for _, size := range []image.Point{image.Pt(1000, 800), phoneSize} {
		h := newColumnHarness(t, size)
		page := h.chatEvents(2)
		if page.composer != nil || h.shows("На устройстве") {
			t.Fatal("unexpected controls")
		}
		switch page.source.(type) {
		case model.Reactor, model.MessageDeleter, model.GhostStore, model.PollStore:
			t.Fatal("journal can change messages")
		}
		for _, m := range page.messages {
			if !m.Local() {
				t.Fatal("non-local row")
			}
			if m.Kind != model.MessageService && !slices.Contains(page.menuActions(m), actionJournalShow) {
				t.Fatal("no jump to message")
			}
		}
		p := h.a.history
		h.tap("Назад")
		if p.top() != p || h.a.selected != 2 {
			t.Fatal("back left the chat")
		}
		h.chatEvents(7)
		h.escape()
		if p.top() != p || h.a.selected != 7 {
			t.Fatal("escape left the chat")
		}
		h.chatEvents(7)
		h.a.open(chatPick{ID: 2})
		h.frame()
		if p.top() != p {
			t.Fatal("journal stayed open")
		}
	}
}

func TestJournalKeys(t *testing.T) {
	h := new(journalHistory)
	h.clear()
	event := func(id int64) model.JournalEvent {
		return model.JournalEvent{At: time.Unix(id, 0), ID: id, Kind: model.JournalChatNew}
	}
	h.merge([]model.JournalEvent{event(2)}, false)
	middle := h.h.Messages[0].Key.MessageID
	h.merge([]model.JournalEvent{event(1)}, true)
	if h.h.Messages[1].Key.MessageID != middle || h.h.Messages[0].Key.MessageID >= middle {
		t.Fatal("older page moved keys")
	}
	h.merge([]model.JournalEvent{event(3), event(2), event(1)}, false)
	if h.h.Messages[1].Key.MessageID != middle || h.h.Messages[2].Key.MessageID <= middle {
		t.Fatal("new event moved keys")
	}
}

func TestJournalRecovery(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	page := h.chatEvents(2)
	page.dayStart = nil
	failed := false
	func() { defer func() { failed = recover() != nil }(); h.frame() }()
	if !failed || !h.a.RecoverFrame() || h.a.history.top() != h.a.history || h.a.selected != 2 {
		t.Fatal("journal failed to recover")
	}
}

func TestJournalFlight(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	h.animated = true
	page := h.chatEvents(2)
	if len(page.flights) != 0 {
		t.Fatal("the initial page flew in")
	}
	history := h.a.history.journal.source
	history.mu.Lock()
	event := model.JournalEvent{ID: 99, Kind: model.JournalChatCleared, ChatID: 2, At: history.events[0].At.Add(time.Minute)}
	history.merge(append([]model.JournalEvent{event}, history.events...), false)
	history.h.Revision++
	history.mu.Unlock()
	waitFor(t, "new journal event", h.frame, func() bool { return len(page.messages) > 0 && page.messages[len(page.messages)-1].Journal.ID == 99 })
	if len(page.flights) != 1 {
		t.Fatalf("%d flights for a single new event", len(page.flights))
	}
}

func TestJournalViewport(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	p := h.chatEvents(2)
	history := h.a.history.journal.source
	add := func(newest, n int64, older bool) {
		var events []model.JournalEvent
		for i := newest; i > newest-n; i-- {
			events = append(events, model.JournalEvent{ID: i, At: time.Unix(i, 0), ChatID: 2, Kind: model.JournalChatNew})
		}
		history.mu.Lock()
		history.merge(events, older)
		history.h.Revision++
		history.mu.Unlock()
	}
	add(200, 80, false)
	waitFor(t, "first page", h.frame, func() bool { return len(p.messages) == 80 })
	p.list.Position.BeforeEnd, p.list.Position.First, p.list.Position.Offset = true, 20, 7
	h.frame()
	pos := p.list.Position
	key := p.messages[pos.First].Key
	add(120, 20, true)
	waitFor(t, "older page", h.frame, func() bool { return len(p.messages) == 100 })
	after := p.list.Position
	if p.messages[after.First].Key != key || after.Offset != pos.Offset {
		t.Fatal("older events moved the visible row", pos, after)
	}
}
