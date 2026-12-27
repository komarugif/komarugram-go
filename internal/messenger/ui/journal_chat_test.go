// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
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

// longJournal has as many events of a chat as three pages and a bit.
type longJournal struct{ model.JournalStore }

const longJournalEvents = 3*model.JournalPageSize + 20

func (longJournal) JournalRevision(int64) uint64 { return 1 }

func (longJournal) Journal(_ context.Context, q model.JournalQuery) (out []model.JournalEvent, _ error) {
	for i := range longJournalEvents {
		e := model.JournalEvent{ID: int64(longJournalEvents - i), Kind: model.JournalMention, ChatID: q.ChatID, Name: "Анна Смирнова", At: time.Unix(1000-int64(i)*60, 0),
			Message: &model.Message{Key: model.MessageKey{ChatID: q.ChatID, MessageID: model.MessageID(longJournalEvents - i)}, Text: "@purple", SenderName: "Анна"}}
		if q.Before.Includes(e) && len(out) < model.JournalPageSize {
			out = append(out, e)
		}
	}
	return out, nil
}

// The journal has a button to its start, as it has no menu: it comes and goes
// with the one to the end, and leads to the first event, through the pages not
// loaded yet. A chat has none.
func TestJournalToStart(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	h.animated = true
	h.a.open(chatPick{ID: 2})
	p := h.a.history
	waitFor(t, "the chat", h.frame, func() bool { return p.chat == 2 && len(p.messages) > 50 })
	label := h.a.catalog().T("history.to_top")
	p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = 50, 0, true
	h.frames(40)
	if h.shows(label) {
		t.Fatal("a chat has a button to its start")
	}

	p.openJournal()
	v := &p.journal
	v.source.store = longJournal{v.source.store}
	v.clearPage()
	v.reset(p)
	page := v.page
	waitFor(t, "the events", h.frame, func() bool { return p.top() == page && len(page.messages) >= model.JournalPageSize })
	h.frames(40)
	if h.shows(label) || h.shows(h.a.catalog().T("chat_menu.more")) {
		t.Fatal("the journal has the button at its end, or a menu")
	}
	page.list.Position.First, page.list.Position.Offset, page.list.Position.BeforeEnd = len(page.messages)-50, 0, true
	h.frames(40)
	h.tap(label)
	waitFor(t, "the first event", h.frame, func() bool { return page.glide == nil && !v.source.History(0).HasOlder })
	if pos := page.list.Position; pos.First != 0 || pos.Offset != 0 || len(v.source.events) != longJournalEvents {
		t.Fatalf("at %d+%d of %d events", pos.First, pos.Offset, len(v.source.events))
	}
	h.frames(40)
	if h.shows(label) {
		t.Error("the button stays at the start")
	}

	// Scrolling on the way keeps the user where they are.
	v.clearPage()
	v.reset(p)
	waitFor(t, "the events again", h.frame, func() bool { return len(page.messages) > 0 && len(v.source.events) == model.JournalPageSize })
	h.frames(40)
	page.scrollToStart(v.source.History(0))
	h.frames(3)
	page.list.Position.First += 5
	page.endGlide()
	if page.glide != nil {
		t.Error("the way to the start goes on against the user")
	}
}
