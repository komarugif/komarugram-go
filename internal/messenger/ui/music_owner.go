// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"

	"komarugram/internal/messenger/model"
)

// Music is an account's player of voice messages, video messages and
// music, with the window of its music: it outlives the account's main
// window, as Telegram Desktop's player (Media::Player::Instance) belongs to
// the application and not to a window. What plays goes on while the main
// window is closed to the tray, and the music window stays open, with the
// queue going on. The account's session keeps it (Services.Music); each
// main window attaches to it while it is open. Close ends it with the
// account.
type Music struct {
	player *audioPlayer
	window musicWindowSlot

	mu sync.Mutex
	// owner is the main window attached, nil while there is none.
	owner *App
	// openOwner opens the account's main window; nil where none can be
	// opened from here, as in tests.
	openOwner func()
	// writer saves to the account's playlist while no main window is
	// attached, whose own profile does then: see profileInfo.
	writer *chatInfo
	source model.ConversationStore
	closed bool
	// controls are the desktop's media controls, which show what plays;
	// nil until a main window gives them.
	controls atomic.Pointer[MediaControls]
	// locked is set while the account is locked, which the controls keep
	// what plays from telling; nil for never.
	locked atomic.Pointer[atomic.Bool]
}

// NewMusic is the player of an account. openWindow opens the account's main
// window, for what the music window cannot do alone: forwarding a song,
// saving it where the user picks, and collapsing into the main window's
// bar.
func NewMusic(openWindow func()) *Music {
	m := &Music{player: newAudioPlayer(), openOwner: openWindow}
	m.player.changed = func(music bool) {
		m.window.changed(music)
		m.controls.Load().poke()
	}
	m.player.redrawOwner = m.ownerChanged
	return m
}

// Close stops what plays and closes the music window: the account stops.
func (m *Music) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed, m.owner = true, nil
	m.mu.Unlock()
	m.window.close()
	m.player.stop()
	m.controls.Load().remove(m)
}

// CloseWindow closes the music window, if it is open, and leaves what
// plays: as the main window does when it locks, so that the song and its
// queue are not shown over a locked account.
func (m *Music) CloseWindow() {
	if m != nil {
		m.window.close()
	}
}

// attach makes a the main window that tells what plays, has the player's
// settings and does what the music window asks of it.
func (m *Music) attach(a *App) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.owner = a
	if a.history != nil {
		m.source = a.history.source
	}
}

// detach lets a go, as it closes: what plays goes on, and what was played
// from its pages keeps its queue without holding them.
func (m *Music) detach(a *App) {
	m.mu.Lock()
	if m.owner == a {
		m.owner = nil
	}
	m.mu.Unlock()
	pages := []*chatPage{a.history, a.comments}
	for _, p := range pages[:2] {
		if p != nil && p.welcome.page != nil {
			pages = append(pages, p.welcome.page)
		}
		if p != nil && p.scheduled.page != nil {
			pages = append(pages, p.scheduled.page)
		}
		if p != nil && p.journal.page != nil {
			pages = append(pages, p.journal.page)
		}
		if p != nil && p.edits.page != nil {
			pages = append(pages, p.edits.page)
		}
	}
	if a.info != nil {
		pages = append(pages, a.info.renderer)
	}
	if a.profile != nil && a.profile.info != nil {
		pages = append(pages, a.profile.info.renderer)
	}
	m.player.detach(pages, m.profileInfo)
}

// attached reports whether a main window is attached.
func (m *Music) attached() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.owner != nil
}

// ownerChanged redraws the main window attached, if any, whose bar tells
// what plays.
func (m *Music) ownerChanged() {
	m.mu.Lock()
	a := m.owner
	m.mu.Unlock()
	if a != nil {
		a.window.Invalidate()
	}
}

// showOwner raises the main window, or opens it when there is none; false
// when it can do neither.
func (m *Music) showOwner() bool {
	m.mu.Lock()
	a, open, closed := m.owner, m.openOwner, m.closed
	m.mu.Unlock()
	switch {
	case closed:
		return false
	case a != nil:
		a.window.Invalidate()
		return true
	case open != nil:
		open()
		return true
	}
	return false
}

// request asks the main window to forward song or save it where the user
// picks: it alone has the chat picker and the dialog of the system. With
// none attached, the main window opens, and does it on its first frame.
func (m *Music) request(action *musicAction) {
	m.window.action.Store(action)
	if !m.showOwner() {
		m.window.action.CompareAndSwap(action, nil)
	}
}

// profileInfo is what saves songs to the account's playlist: the main
// window's own profile while one is attached, whose page then shows what
// was saved, and otherwise a writer of the player's own.
func (m *Music) profileInfo() *chatInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.owner != nil && m.owner.profile != nil && m.owner.profile.info != nil {
		return m.owner.profile.info
	}
	if m.writer == nil && m.source != nil {
		w := &chatInfo{invalidate: func() {}}
		w.source, _ = m.source.(model.SharedMediaSource)
		m.writer = w
	}
	return m.writer
}

// errNoPlaylist is what saving to the playlist fails with when the store
// has none.
var errNoPlaylist = errors.New("audio: no playlist to save to")

// detach replaces the page what plays was played from, if it is one of
// pages, which are closing, with one of the player's own: it has the same
// store and the list kept, and saves to the playlist with profile, so that
// the queue goes on without holding the closed window.
func (v *audioPlayer) detach(pages []*chatPage, profile func() *chatInfo) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.page == nil || !slices.Contains(pages, v.page) {
		return
	}
	old := v.page
	d := &chatPage{source: old.source, audio: v, sharedAudio: true, invalidate: func() {}}
	if old.audioList != nil {
		queue := slices.Clone(v.queue)
		d.audioList = func() []model.Message { return queue }
	}
	if old.audioListOrigin != nil && v.music != nil {
		origin := v.music.origin
		d.audioListOrigin = func() musicListOrigin { return origin }
	}
	if old.saveProfileSong != nil {
		d.saveProfileSong = func(song model.Message, owner int64, done func(model.Message, error)) {
			if p := profile(); p != nil {
				p.saveProfileSong(song, owner, done)
			} else {
				done(model.Message{}, errNoPlaylist)
			}
		}
	}
	if old.saveProfileMove != nil {
		d.saveProfileMove = func(move savedSongMove, done func(error)) {
			if p := profile(); p != nil {
				p.saveSongMove(move, done)
			} else {
				done(errNoPlaylist)
			}
		}
	}
	v.page = d
}

// redraw redraws page, which what plays was played from, and the main
// window attached, which may be another by now.
func (v *audioPlayer) redraw(page *chatPage) {
	if page != nil && page.invalidate != nil {
		page.invalidate()
	}
	if v.redrawOwner != nil {
		v.redrawOwner()
	}
}
