// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func visit(id, chat int64, at, until time.Time) model.JournalEvent {
	return model.JournalEvent{ID: id, Kind: model.JournalOnline, ChatID: chat, Name: "Ann", At: at, Until: until}
}

func TestJoinVisits(t *testing.T) {
	day := time.Date(2026, 12, 26, 12, 0, 0, 0, time.Local)
	at := func(minutes int) time.Time { return day.Add(time.Duration(minutes) * time.Minute) }
	online := func(id, chat int64, minutes int) model.JournalEvent {
		return visit(id, chat, at(minutes), at(minutes+1))
	}
	mention := func(id, chat int64, minutes int) model.JournalEvent {
		return model.JournalEvent{ID: id, Kind: model.JournalMention, ChatID: chat, At: at(minutes)}
	}
	// Newest first: user 1 again and again, parted by user 2, by a mention
	// elsewhere, and by the day.
	events := []model.JournalEvent{
		online(9, 1, 90), online(8, 1, 80), online(7, 1, 75), online(6, 2, 70), online(5, 1, 60),
		mention(4, 3, 50), online(3, 1, 40), online(2, 1, 30), online(1, 1, -13*60),
	}
	var got [][]int64
	for _, e := range joinVisits(events) {
		ids := []int64{e.ID}
		if len(e.Visits) > 0 {
			ids = nil
		}
		for _, v := range e.Visits {
			ids = append(ids, v.ID)
		}
		got = append(got, ids)
	}
	want := [][]int64{{9, 8, 7}, {6}, {5}, {4}, {3, 2}, {1}}
	if !slices.EqualFunc(got, want, slices.Equal[[]int64]) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for _, e := range events {
		if e.Visits != nil {
			t.Fatal("the events read were changed")
		}
	}
}

func TestVisitWords(t *testing.T) {
	l := localization.For("ru")
	at := time.Date(2026, 12, 26, 12, 0, 5, 0, time.Local)
	for _, tc := range []struct {
		until time.Time
		want  string
	}{
		{time.Time{}, "Ann в сети с 12:00:05"},
		{at, "Ann в сети в 12:00:05"},
		{at.Add(7 * time.Second), "Ann в сети 12:00:05–12:00:12, 7 с"},
		{at.Add(2 * time.Minute), "Ann в сети 12:00:05–12:02:05, 2 мин"},
		{at.Add(time.Hour + 61*time.Second), "Ann в сети 12:00:05–13:01:06, 1 ч 1 мин 1 с"},
	} {
		if got := l.Journal(visit(1, 1, at, tc.until)); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
	both := joinVisits([]model.JournalEvent{visit(2, 1, at.Add(time.Minute), time.Time{}), visit(1, 1, at, at.Add(7*time.Second))})
	if got, want := l.Journal(both[0]), "Ann в сети:\nс 12:01:05\n12:00:05–12:00:12, 7 с"; len(both) != 1 || got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The sessions of a chat's journal have a plate each under one with the
// name, and stay the same rows as newer or older ones join them.
func TestVisitsKeepTheirRows(t *testing.T) {
	h := new(journalHistory)
	h.clear()
	at := time.Date(2026, 12, 26, 12, 0, 0, 0, time.Local)
	online := func(id int64) model.JournalEvent {
		return visit(id, 1, at.Add(time.Duration(id)*time.Minute), at.Add(time.Duration(id)*time.Minute+time.Second))
	}
	l := localization.For("ru")
	keys := map[string]model.MessageID{}
	for i, step := range []struct {
		do   func()
		want []string
	}{
		{func() { h.merge([]model.JournalEvent{online(5)}, false) }, []string{"Ann в сети 12:05:00–12:05:01, 1 с"}},
		{func() { h.merge([]model.JournalEvent{online(6), online(5)}, false) }, []string{"Ann в сети:", "12:05:00–12:05:01, 1 с", "12:06:00–12:06:01, 1 с"}},
		{func() { h.merge([]model.JournalEvent{online(4)}, true) }, []string{"Ann в сети:", "12:04:00–12:04:01, 1 с", "12:05:00–12:05:01, 1 с", "12:06:00–12:06:01, 1 с"}},
	} {
		first := h.h.Messages
		step.do()
		var got []string
		used := map[model.MessageID]bool{}
		for _, m := range h.h.Messages {
			text := l.Journal(*m.Journal)
			got = append(got, text)
			id := m.Key.MessageID
			if old, ok := keys[text]; ok && old != id || used[id] {
				t.Fatal("another row", i, text)
			}
			keys[text], used[id] = id, true
		}
		if !slices.Equal(got, step.want) {
			t.Fatalf("step %d: got %q, want %q", i, got, step.want)
		}
		if i == 1 && (h.h.Messages[1].Key != first[0].Key || h.h.Messages[1].ContentRevision == first[0].ContentRevision || h.h.Messages[0].Key.MessageID > first[0].Key.MessageID) {
			t.Fatal("the first session is another row, not drawn anew, or the name over it flies in")
		}
	}
}

func TestJournalJoinsVisits(t *testing.T) {
	day := time.Date(2026, 12, 26, 0, 0, 0, 0, time.Local)
	t.Run("same day", func(t *testing.T) {
		checkJournalVisits(t, day.Add(12*time.Hour), []int64{2, 3, 9, 2, 2, 0}, 4)
	})
	t.Run("across midnight", func(t *testing.T) {
		// The visit 30 minutes ago belongs to yesterday in both journals.
		checkJournalVisits(t, day.Add(25*time.Minute), []int64{2, 3, 9, 2}, 3)
	})
}

func checkJournalVisits(t *testing.T, at time.Time, wantRows []int64, sessions int) {
	t.Helper()
	h := newColumnHarness(t, image.Pt(1000, 800))
	store := mockstore.New(at, 0)
	h.a.store, h.a.history.source = store, store
	h.accountEvents()
	j := h.a.journal
	var rows []int64
	for _, e := range j.shown {
		if e.Kind == model.JournalOnline && sameDay(e.At, at) {
			rows = append(rows, e.ChatID, int64(len(e.Visits)))
		}
	}
	if !slices.Equal(rows, wantRows) {
		t.Fatalf("rows of who was online: got %v, want %v", rows, wantRows)
	}
	// Its row opens the chat, whichever session it began with.
	h.tap("Анна Смирнова")
	waitFor(t, "chat", h.frame, func() bool { return h.a.selected == 2 && h.a.history.chat == 2 })

	page := h.chatEvents(2)
	var plates []string
	for _, m := range page.messages {
		if m.Journal.Kind == model.JournalOnline && sameDay(m.Date, at) {
			text := page.serviceText(m, h.a.catalog())
			plates = append(plates, text)
			if strings.Contains(text, "\n") {
				t.Fatal("not a plate of its own", text)
			}
		}
	}
	if len(plates) != sessions+1 || plates[0] != "Анна Смирнова в сети:" {
		t.Fatalf("want the name and %d sessions, got %v", sessions, plates)
	}
}
