// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// slowJournal answers only when it is let to, and counts what it is asked.
type slowJournal struct {
	model.JournalStore
	model.AdminLogStore
	revision atomic.Uint64
	asked    atomic.Int64
	answer   chan struct{}
	extra    atomic.Bool
	none     atomic.Bool
}

func slowly(store any) *slowJournal {
	s := &slowJournal{answer: make(chan struct{})}
	s.JournalStore, _ = store.(model.JournalStore)
	s.AdminLogStore, _ = store.(model.AdminLogStore)
	s.revision.Store(1)
	return s
}

func (s *slowJournal) wait(ctx context.Context) error {
	s.asked.Add(1)
	select {
	case <-s.answer:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *slowJournal) JournalRevision(int64) uint64 { return s.revision.Load() }
func (s *slowJournal) AdminRevision(int64) uint64   { return s.revision.Load() }

func (s *slowJournal) Journal(ctx context.Context, q model.JournalQuery) ([]model.JournalEvent, error) {
	if err := s.wait(ctx); err != nil || s.none.Load() {
		return nil, err
	}
	events, err := s.JournalStore.Journal(ctx, q)
	if s.extra.Load() && q.Before.At.IsZero() {
		events = append([]model.JournalEvent{{ID: 99, Kind: model.JournalChatCleared, ChatID: 2, Name: "Анна Смирнова", At: events[0].At.Add(time.Minute)}}, events...)
	}
	return events, err
}

func (s *slowJournal) AdminLog(ctx context.Context, q model.AdminQuery) ([]model.AdminEvent, error) {
	if err := s.wait(ctx); err != nil || s.none.Load() || q.Disk {
		return nil, err
	}
	return s.AdminLogStore.AdminLog(ctx, q)
}

func (h *columnHarness) loading() bool { return h.shows(h.a.catalog().T("history.loading")) }

// steady draws frames while an answer is waited for, and fails when any
// shows a ring, or not what same tells to be there. It takes a second, over
// ringDelay, when long; else less than it.
func (h *columnHarness) steady(what string, long bool, same func() bool) {
	h.t.Helper()
	n := 12
	if long {
		n = 60
	}
	for i := range n {
		h.frame()
		if h.loading() || !same() {
			h.t.Fatalf("%s: frame %d: ring %v, content kept %v", what, i, h.loading(), same())
		}
	}
}

func (h *columnHarness) asked(s *slowJournal, n int64) {
	h.t.Helper()
	waitFor(h.t, "request", h.frame, func() bool { return s.asked.Load() == n })
}

func TestJournalChatReplacesQuietly(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	h.animated = true
	page := h.chatEvents(2)
	v := &h.a.history.journal
	slow := slowly(v.source.store)
	v.source.store = slow
	keys := func() (out []model.MessageKey) {
		for _, m := range page.messages {
			out = append(out, m.Key)
		}
		return out
	}
	before := keys()
	same := func() bool { return slices.Equal(keys(), before) }

	// Newer events: nothing tells that they are looked for.
	slow.extra.Store(true)
	slow.revision.Add(1)
	h.asked(slow, 1)
	h.steady("refresh", true, same)
	slow.answer <- struct{}{}
	waitFor(t, "the new event", h.frame, func() bool { return len(page.messages) == len(before)+1 })
	if len(page.flights) != 1 {
		t.Fatal("the new event did not fly in", len(page.flights))
	}
	slow.extra.Store(false)

	// Other filters: the events stay until those asked for come, and these
	// take their places at once.
	before = keys()
	h.tap("В сети")
	h.asked(slow, 2)
	h.steady("filter", false, same)
	slow.answer <- struct{}{}
	// The answer comes with no frame drawn, whose clock would bring the ring.
	waitFor(t, "the answer", func() {}, func() bool {
		v.source.mu.Lock()
		defer v.source.mu.Unlock()
		return len(v.source.arrived) > 0
	})
	h.frame()
	if h.loading() || len(page.messages) == 0 || same() {
		t.Fatal("the lists were not swapped in one frame")
	}
	if len(page.flights) != 0 {
		t.Fatal("filtered events flew in")
	}
	for _, m := range page.messages {
		if m.Journal.Kind != model.JournalOnline {
			t.Fatal(m.Journal.Kind)
		}
	}

	// A read that is really long has its ring.
	h.tap("В сети")
	h.asked(slow, 3)
	waitFor(t, "the ring", h.frame, h.loading)
	if len(page.messages) == 0 {
		t.Fatal("the ring took the events away")
	}
	slow.answer <- struct{}{}
	waitFor(t, "all events", h.frame, func() bool { return len(page.messages) > 2 && !h.loading() })

	// So for a list with nothing in it, which says so all along.
	slow.none.Store(true)
	slow.revision.Add(1)
	h.asked(slow, 4)
	slow.answer <- struct{}{}
	empty := h.a.catalog().T("journal.empty")
	waitFor(t, "no events", h.frame, func() bool { return len(page.messages) == 0 && h.shows(empty) })
	slow.revision.Add(1)
	h.asked(slow, 5)
	h.steady("empty refresh", true, func() bool { return h.shows(empty) })
	slow.answer <- struct{}{}
	h.frames(3)
	h.tap("В сети")
	h.asked(slow, 6)
	h.steady("empty filter", false, func() bool { return h.shows(empty) })
	slow.answer <- struct{}{}
}

func TestJournalAdminReplacesQuietly(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	page := h.chatEvents(3)
	v := &h.a.history.journal
	// The older events too, which the page asks for by itself.
	waitFor(t, "Telegram's answer", h.frame, func() bool {
		history := v.source.History(0)
		return !history.LoadingOlder && !history.HasOlder
	})
	slow := slowly(v.admin)
	v.admin, v.source.admin = slow, slow
	n := len(page.messages)
	same := func() bool { return len(page.messages) == n }
	slow.revision.Add(1)
	h.asked(slow, 1)
	h.steady("refresh", true, same)
	slow.answer <- struct{}{}
	h.frames(3)

	// The device has nothing saved for the filter, Telegram answers later.
	h.tap("Удалённые")
	h.asked(slow, 2)
	slow.answer <- struct{}{}
	h.asked(slow, 3)
	h.steady("filter", false, same)
	slow.answer <- struct{}{}
	waitFor(t, "deleted messages", h.frame, func() bool { return !same() })
	for _, m := range page.messages {
		if m.Journal.Admin.Kind != model.AdminDelete {
			t.Fatal(m.Journal.Admin.Kind)
		}
	}
}

func TestJournalAccountReplacesQuietly(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 300))
	h.accountEvents()
	j := h.a.journal
	slow := slowly(j.source)
	j.source = slow
	n := len(j.events)
	same := func() bool { return len(j.events) == n && len(j.rows) > len(j.shown) }

	// The event in view stays there as a newer one comes over it.
	// A date separator can precede the second event around midnight.
	row := slices.Index(j.rows, 1)
	if row < 0 {
		t.Fatal("missing second event", j.rows)
	}
	j.list.Position.First, j.list.Position.Offset = row, 5
	h.frame()
	pos := j.list.Position
	if pos.First != row {
		t.Fatal("could not scroll to the second event", pos, row)
	}
	seen := j.shown[1].ID
	slow.extra.Store(true)
	slow.revision.Add(1)
	h.asked(slow, 1)
	h.steady("refresh", true, same)
	slow.answer <- struct{}{}
	waitFor(t, "the new event", h.frame, func() bool { return len(j.events) == n+1 })
	if now := j.list.Position; now.Offset != pos.Offset || now.First >= len(j.rows) || j.rows[now.First] < 0 || j.shown[j.rows[now.First]].ID != seen {
		t.Fatal("the list moved", pos, now)
	}
	slow.extra.Store(false)

	n++
	h.tap("В сети")
	h.asked(slow, 2)
	h.steady("filter", false, same)
	slow.none.Store(true)
	slow.answer <- struct{}{}
	empty := h.a.catalog().T("journal.empty")
	waitFor(t, "no events", h.frame, func() bool { return len(j.events) == 0 && h.shows(empty) })
	slow.revision.Add(1)
	h.asked(slow, 3)
	h.steady("empty refresh", true, func() bool { return h.shows(empty) })
	slow.answer <- struct{}{}
	waitFor(t, "the answer", h.frame, func() bool { return j.result == nil })
	h.tap("В сети")
	h.asked(slow, 4)
	waitFor(t, "the ring", h.frame, h.loading)
	slow.none.Store(false)
	slow.answer <- struct{}{}
	waitFor(t, "all events", h.frame, func() bool { return len(j.events) > 3 && !h.loading() })
}
