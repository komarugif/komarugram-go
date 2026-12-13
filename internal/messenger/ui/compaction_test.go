// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/layout"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/motion"
)

// compactingStore is the demo's store with a cache compacted while its
// state says so; what the window reads of the store meanwhile is counted,
// as it would wait for the cache.
type compactingStore struct {
	*mockstore.Store
	state atomic.Pointer[model.Compaction]
	reads atomic.Int32
}

func (s *compactingStore) Compaction() model.Compaction { return *s.state.Load() }

func (s *compactingStore) read() {
	if s.state.Load().Running {
		s.reads.Add(1)
	}
}

func (s *compactingStore) Chats() []model.Chat {
	s.read()
	return s.Store.Chats()
}

func (s *compactingStore) Folders() []model.Folder {
	s.read()
	return s.Store.Folders()
}

// While the account's cache is compacted the window draws the compaction's
// screen, and reads nothing that would wait for the cache: it hung for the
// whole compaction. Once it is done, the window tells what it freed, in
// the toast the chat list's goes to with no chat open.
func TestCompactionCoversTheWindow(t *testing.T) {
	skipFrames(t)
	store := &compactingStore{Store: mockstore.New(time.Now(), 0)}
	store.state.Store(&model.Compaction{})
	w := &appwindow.Window{Window: new(app.Window), Motion: motion.New(func() {})}
	defer w.Motion.Close()
	a := New(w, store, Services{})
	defer a.Close()
	h := &focusHarness{draw: func(gtx layout.Context) { a.Update(gtx); a.Layout(gtx) }}
	h.frame()

	store.state.Store(&model.Compaction{Running: true})
	for range 3 {
		h.frame()
	}
	if n := store.reads.Load(); n != 0 {
		t.Fatalf("the window read the store %d times while the cache was compacted", n)
	}
	if text := a.toast.Text(); text != "" {
		t.Fatalf("toast %q while the cache was compacted", text)
	}

	const freed = 48 << 20
	store.state.Store(&model.Compaction{Done: 1, Freed: freed})
	h.frame()
	l := a.catalog()
	want := l.Format("compaction.done", map[string]string{"size": sizeText(l, freed)})
	if text := a.toast.Text(); text != want {
		t.Fatalf("toast %q after the compaction, want %q", text, want)
	}
	// A compaction the window never showed running is not told of.
	a.toast.Hide()
	store.state.Store(&model.Compaction{Done: 2, Freed: freed})
	h.frame()
	if text := a.toast.Text(); text != "" {
		t.Fatalf("toast %q of a compaction never shown", text)
	}
}
