// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// autoReadStore is the demo's store that notes what is marked read, fails
// while fail is set, and is connected while offline is not.
type autoReadStore struct {
	*mockstore.Store
	mu            sync.Mutex
	read          []autoReadKey
	fail, offline bool
}

func (s *autoReadStore) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.offline
}

func (s *autoReadStore) ReadMarked(ctx context.Context, chat int64, kind model.UnreadMark) error {
	s.mu.Lock()
	s.read = append(s.read, autoReadKey{chat, kind})
	fail := s.fail
	s.mu.Unlock()
	if fail {
		return errors.New("slow down")
	}
	return s.Store.ReadMarked(ctx, chat, kind)
}

func (s *autoReadStore) reads() []autoReadKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.read)
}

func (s *autoReadStore) set(fail, offline bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail, s.offline = fail, offline
}

func newAutoRead(t *testing.T, height int) (*folderMenuFixture, *autoReadStore) {
	f := newFolderMenuFixture(t, "auto-read", image.Pt(1150, height))
	store := &autoReadStore{Store: f.app.store.(*mockstore.Store)}
	f.app.store = store
	f.app.section = section{kind: sectionAll}
	return f, store
}

// idle draws frames enough for a read that is not to be made to show, and
// for one on its way to come back.
func (f *folderMenuFixture) idle() {
	for range 10 {
		f.frame()
		time.Sleep(time.Millisecond)
	}
}

// What the settings name is read in every chat, one chat at a time, once.
func TestAutoRead(t *testing.T) {
	f, store := newAutoRead(t, 850)
	a := f.app
	a.SetFocused(true)
	f.idle()
	if got := store.reads(); len(got) != 0 {
		t.Fatalf("read %v by default", got)
	}
	left := func(kind model.UnreadMark) (n int) {
		for _, c := range a.folderDialogs() {
			n += c.Marks(kind)
		}
		return n
	}
	if err := a.preferences.SetAutoRead(preferences.AutoRead{Reactions: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the reactions read", f.frame, func() bool { return left(model.UnreadReactions) == 0 })
	f.idle()
	if got := store.reads(); len(got) != 2 || got[0] == got[1] || got[0].kind != model.UnreadReactions || got[1].kind != model.UnreadReactions {
		t.Fatalf("read %v, want the reactions of two chats, once", got)
	}
	if left(model.UnreadMentions) == 0 {
		t.Fatal("the mentions were read too")
	}
	if err := a.preferences.SetAutoRead(preferences.AutoRead{Mentions: true, Reactions: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the mentions read", f.frame, func() bool { return left(model.UnreadMentions) == 0 })
	if got := store.reads(); len(got) != 3 || got[2].kind != model.UnreadMentions {
		t.Fatalf("read %v", got)
	}
}

// A read shows the account online: nothing is read behind another window,
// nor while Ghost Mode hides that, whatever else it lets be told.
func TestAutoReadAllowed(t *testing.T) {
	for _, tc := range []struct {
		name          string
		focused, read bool
		ghost         preferences.Ghost
	}{
		{name: "active", focused: true, read: true},
		{name: "behind another window"},
		{name: "ghost", focused: true, ghost: preferences.Ghost{On: true, KeepRead: true}},
		{name: "ghost that shows online", focused: true, ghost: preferences.Ghost{On: true, KeepOnline: true}, read: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, store := newAutoRead(t, 850)
			a := f.app
			if err := a.preferences.SetAutoRead(preferences.AutoRead{Mentions: true, Reactions: true}); err != nil {
				t.Fatal(err)
			}
			a.changeVisibility(func(v *preferences.Visibility) { v.Ghost = tc.ghost })
			a.SetFocused(tc.focused)
			if tc.read {
				waitFor(t, "a read", f.frame, func() bool { return len(store.reads()) > 0 })
				return
			}
			f.idle()
			if got := store.reads(); len(got) != 0 {
				t.Fatalf("read %v", got)
			}
			// What kept it from reading over, it reads.
			a.changeVisibility(func(v *preferences.Visibility) { v.Ghost = preferences.Ghost{} })
			a.SetFocused(true)
			waitFor(t, "a read once allowed", f.frame, func() bool { return len(store.reads()) > 0 })
		})
	}
}

// A failure holds the reads back, until the window is active anew; without a
// connection there is nothing to fail.
func TestAutoReadFailure(t *testing.T) {
	f, store := newAutoRead(t, 850)
	a := f.app
	store.set(true, true)
	if err := a.preferences.SetAutoRead(preferences.AutoRead{Reactions: true}); err != nil {
		t.Fatal(err)
	}
	a.SetFocused(true)
	f.idle()
	if got := store.reads(); len(got) != 0 {
		t.Fatalf("read %v without a connection", got)
	}
	store.set(true, false)
	waitFor(t, "a read", f.frame, func() bool { return len(store.reads()) > 0 })
	f.idle()
	if got := store.reads(); len(got) != 1 {
		t.Fatalf("read %v, want one that failed", got)
	}
	store.set(false, false)
	a.SetFocused(false)
	a.SetFocused(true)
	waitFor(t, "the rest read", f.frame, func() bool { return len(store.reads()) == 3 })
}

// The chat that failed waits longer each time, and lets the others go first.
func TestAutoReadOrder(t *testing.T) {
	now := time.Unix(1000, 0)
	chats := []model.Chat{{ID: 1, UnreadMentions: 1}, {ID: 2, UnreadMentions: 1}}
	kinds := preferences.AutoRead{Mentions: true}
	r := &autoRead{doing: autoReadKey{1, model.UnreadMentions}}
	r.finished(now, errors.New("no"))
	now = now.Add(autoReadRetry)
	if key, _, ok := r.choose(now, chats, kinds); !ok || key.chat != 2 {
		t.Fatalf("chose %v %t, want the chat not tried", key, ok)
	}
	r.finished(now, errors.New("no"))
	if _, next, ok := r.choose(now, chats[:1], kinds); ok || !next.Equal(now.Add(2*autoReadRetry)) {
		t.Fatalf("again at %v %t, want after twice the wait", next, ok)
	}
	r.finished(now, nil)
	if _, next, ok := r.choose(now, chats[:1], kinds); ok || !next.Equal(now.Add(autoReadPace)) {
		t.Fatalf("again at %v %t, want after the pace", next, ok)
	}
}

// A mention that comes right after a read waits for its turn, and every frame
// drawn meanwhile asks for the one that reads it.
func TestAutoReadWakes(t *testing.T) {
	f, store := newAutoRead(t, 850)
	a := f.app
	var router input.Router
	a.SetFocused(true)
	if err := a.preferences.SetAutoRead(preferences.AutoRead{Mentions: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	next := now.Add(autoReadPace)
	r := &autoRead{chats: map[autoReadKey]autoReadChat{}}
	for _, c := range a.folderDialogs() {
		r.chats[autoReadKey{c.ID, model.UnreadMentions}] = autoReadChat{at: now, next: next}
	}
	for n := range 3 {
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Now: now.Add(time.Duration(n) * time.Second / 60), Source: router.Source()}
		r.update(gtx, a)
		router.Frame(&ops)
		if at, ok := router.WakeupTime(); !ok || !at.Equal(next) {
			t.Fatalf("frame %d asks for one at %v %t, want %v", n, at, ok, next)
		}
	}
	if got := store.reads(); len(got) != 0 {
		t.Fatalf("read %v before the turn", got)
	}
}

// The boxes of the card change the setting, and do nothing while Ghost Mode
// hides the online status, where they keep what they said.
func TestAutoReadBoxes(t *testing.T) {
	f, _ := newAutoRead(t, 2600)
	a := f.app
	a.settings.chats.setChats = nil // Its cards stand above, and need the assets.
	a.section = section{kind: sectionSettings}
	a.settings.show(settingsChats)
	f.frame()
	l := a.catalog()
	label := l.T("settings.auto_read_mentions")
	press := func() {
		t.Helper()
		clickControlLabel(t, f.router, semantic.CheckBox, label, 0)
		f.frame()
		f.frame()
	}
	press()
	if got := a.preferences.Global().AutoRead; got != (preferences.AutoRead{Mentions: true}) {
		t.Fatalf("the box chose %+v", got)
	}
	a.changeVisibility(func(v *preferences.Visibility) { v.Ghost.On = true })
	f.frame()
	f.frame()
	press()
	if got := a.preferences.Global().AutoRead; got != (preferences.AutoRead{Mentions: true}) {
		t.Fatalf("in Ghost Mode the box chose %+v", got)
	}
	if len(semanticsOf(f.router).labeled(l.T("settings.auto_read_blocked"))) == 0 {
		t.Fatal("the card does not say why it does not work")
	}
}
