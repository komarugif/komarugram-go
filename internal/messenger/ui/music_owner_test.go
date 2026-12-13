// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/miniappprefs"
	"komarugram/pkg/audio"
	"komarugram/pkg/miniapp"
)

// musicOwnerHarness is the account's player as the session keeps it, with
// the main windows that attach to it built the way the client builds them.
type musicOwnerHarness struct {
	t      *testing.T
	store  *mockstore.Store
	music  *Music
	specs  []appwindow.Spec
	opened atomic.Int32 // the main windows the player asked for
	mu     sync.Mutex
	played []*silentPlayback
}

func newMusicOwnerHarness(t *testing.T) *musicOwnerHarness {
	h := &musicOwnerHarness{t: t, store: mockstore.New(time.Now(), 0)}
	h.music = NewMusic(func() { h.opened.Add(1) })
	h.music.player.prepare = func(src audio.Source) (audioPlayback, error) {
		s := &silentPlayback{src: src}
		h.mu.Lock()
		h.played = append(h.played, s)
		h.mu.Unlock()
		return s, nil
	}
	t.Cleanup(h.music.Close)
	return h
}

// window opens a main window of the account, and close closes it, once.
func (h *musicOwnerHarness) window() (a *App, close func()) {
	a = New(testWindow(h.t), h.store, Services{MiniApps: miniappprefs.New(miniapp.Shared), Music: h.music, OpenWindow: func(s appwindow.Spec) { h.specs = append(h.specs, s) }})
	close = sync.OnceFunc(a.Close)
	h.t.Cleanup(close)
	return a, close
}

func (h *musicOwnerHarness) last() *silentPlayback {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.played[len(h.played)-1]
}

// songs plays its songs from the history of a's window as from a list of
// two, as an info's section of music plays: the demo's song, and the same
// file in another message after it.
func (h *musicOwnerHarness) songs(a *App) (first, second model.Message) {
	for _, m := range h.store.History(2).Messages {
		if m.Kind == model.MessageMusic && internalAudio(m) {
			first = m
			break
		}
	}
	if first.Media == nil {
		h.t.Fatal("the demo has no song")
	}
	second = first
	second.Key.MessageID += 1 << 20
	list := []model.Message{first, second}
	a.history.chat = first.Key.ChatID
	a.history.audioList = func() []model.Message { return list }
	return first, second
}

// Closed to the tray, the main window leaves what plays: the song goes on,
// the next one follows it, and the window opened again tells it in its
// bar, without having played it again.
func TestMusicGoesOnWithoutMainWindow(t *testing.T) {
	h := newMusicOwnerHarness(t)
	a, closeA := h.window()
	first, second := h.songs(a)
	a.history.audio.toggle(a.history, first, -1)
	waitAudio(t, "the song did not start", func() bool { return h.music.player.state(first).playing })

	closeA()
	if !h.music.player.state(first).playing {
		t.Fatal("the song stopped with the main window")
	}
	if h.music.attached() {
		t.Fatal("the closed window is still attached to the player")
	}
	h.last().end()
	waitAudio(t, "the queue did not go on without the main window", func() bool { return h.music.player.state(second).playing })

	b, _ := h.window()
	if !b.history.audioBarLive() {
		t.Fatal("the main window opened again does not tell what plays")
	}
	b.history.audio.toggle(b.history, second, -1)
	if h.music.player.state(second).playing {
		t.Fatal("the bar of the new window did not pause the song")
	}
	h.mu.Lock()
	n := len(h.played)
	h.mu.Unlock()
	if n != 2 {
		t.Fatalf("the output opened %d times for two songs", n)
	}
}

// The music window stays when the main window closes, and goes on with the
// player; what needs the main window opens it and is done there; closed by
// the user with no main window left, it stops what plays, collapsed it
// does not.
func TestMusicWindowWithoutMainWindow(t *testing.T) {
	h := newMusicOwnerHarness(t)
	a, closeA := h.window()
	first, second := h.songs(a)
	a.history.audio.toggle(a.history, first, -1)
	waitAudio(t, "the song did not start", func() bool { return h.music.player.state(first).playing })
	a.history.openMusic()
	child := h.specs[0].Build(testWindow(t)).(*musicWindow)

	closeA()
	if h.music.window.current.Load() != child.request || child.request.kept.Load() {
		t.Fatal("the music window closed with the main window")
	}
	child.shown = first.Key
	if before, after := child.player.neighbors(false); before || !after {
		t.Fatalf("without the main window the queue sees before %v, after %v", before, after)
	}
	child.player.skipFrom(first.Key, 1)
	waitAudio(t, "the music window did not skip without the main window", func() bool { return h.music.player.state(second).playing })

	// Forwarding picks the chat in the music window itself, without the
	// main window; going to the chat forwarded to asks for the main
	// window, which goes there once it opens.
	child.openForward(musicContext(), second)
	if !child.forward.modal.Shown() || h.opened.Load() != 0 {
		t.Fatalf("forwarding showed the picker %v, opened %d main windows", child.forward.modal.Shown(), h.opened.Load())
	}
	child.forward.navigate(model.Chat{ID: second.Key.ChatID})
	if h.opened.Load() != 1 || h.music.window.action.Load() == nil {
		t.Fatalf("going to the chat forwarded to opened %d windows, kept %v", h.opened.Load(), h.music.window.action.Load())
	}
	child.forward.modal.Close()
	b, closeB := h.window()
	b.takeMusicAction(musicContext())
	if h.music.window.action.Load() != nil {
		t.Fatal("the main window opened did not take the action")
	}
	closeB()

	// Collapsed, the player goes into the main window, which opens.
	child.shown = second.Key
	child.menu.collapse.click.Click()
	child.updateMenu(musicContext())
	if h.opened.Load() != 2 || !child.request.kept.Load() {
		t.Fatalf("collapsing opened %d main windows, kept %v", h.opened.Load(), child.request.kept.Load())
	}
	child.Close()
	h.specs[0].Closed()
	if !h.music.player.state(second).playing {
		t.Fatal("the collapsed player stopped what plays")
	}

	// Closed by the user with nothing else to stop it, it stops.
	c, closeC := h.window()
	c.history.openMusic()
	reopened := h.specs[1].Build(testWindow(t)).(*musicWindow)
	closeC()
	reopened.Close()
	h.specs[1].Closed()
	if _, _, _, ok := h.music.player.current(); ok {
		t.Fatal("closing the music window with no main window left the song playing")
	}
}

// The account's player stops when the account does.
func TestMusicStopsWithAccount(t *testing.T) {
	h := newMusicOwnerHarness(t)
	a, closeA := h.window()
	first, _ := h.songs(a)
	a.history.audio.toggle(a.history, first, -1)
	waitAudio(t, "the song did not start", func() bool { return h.music.player.state(first).playing })
	closeA()
	h.music.Close()
	if _, _, _, ok := h.music.player.current(); ok {
		t.Fatal("the song went on after the account stopped")
	}
	if h.music.showOwner() {
		t.Fatal("a stopped account opened its main window")
	}
}

// musicContext is a frame's context, for a frame's input and actions.
func musicContext() layout.Context {
	return layout.Context{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
}
