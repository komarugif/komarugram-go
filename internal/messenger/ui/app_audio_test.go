// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/miniappprefs"
	"komarugram/internal/motion"
	"komarugram/pkg/audio"
	"komarugram/pkg/miniapp"
)

// What plays has its bar over the settings and the profile too, and a
// click on it there goes back to the chat at the message.
func TestAudioBarOverOtherPages(t *testing.T) {
	w := &appwindow.Window{Motion: motion.Unwatched()}
	defer w.Motion.Close()
	store := mockstore.New(time.Now(), 0)
	a := New(w, store, Services{MiniApps: miniappprefs.New(miniapp.Shared)})
	t.Cleanup(a.Close)
	a.history.audio.prepare = func(src audio.Source) (audioPlayback, error) { return &silentPlayback{src: src}, nil }
	var voice model.Message
	for _, m := range store.History(2).Messages {
		if m.Kind == model.MessageVoice {
			voice = m
			break
		}
	}
	a.history.chat = 2
	a.history.audio.toggle(a.history, voice, -1)
	waitAudio(t, "it did not start", func() bool { return a.history.audio.state(voice).playing })

	var page image.Point
	frame := func(gtx layout.Context) {
		settleBubble()
		a.withAudioBar(gtx, a.catalog(), func(gtx layout.Context) layout.Dimensions {
			page = gtx.Constraints.Max
			return a.settings.Layout(gtx, a.themeMode(), a.window.Appearance.Scheme(), a.dark(), a.catalog())
		})
	}
	if path := os.Getenv("AWAY_PNG"); path != "" {
		renderFrames(t, image.Pt(700, 500), path, frame)
	}
	gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(700, 500)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
	a.withAudioBar(gtx, a.catalog(), func(gtx layout.Context) layout.Dimensions {
		page = gtx.Constraints.Max
		return layout.Dimensions{Size: page}
	})
	if page.Y != 500-48 {
		t.Fatalf("the page under the bar is %v", page)
	}
	a.section = section{kind: sectionSettings}
	a.history.openAudio(voice)
	if a.section.kind == sectionSettings || a.selected != 2 {
		t.Fatalf("section %+v, chat %d", a.section, a.selected)
	}
}

// The song on a profile opens the playlist, whose songs play one after
// another in the window's player, told in its bar, which goes on through
// them once the dialog closed; a click on the bar goes back to the
// playlist, in no chat: the account's own on its page, another's in the
// info.
func TestProfilePlaylistPlays(t *testing.T) {
	w := &appwindow.Window{Motion: motion.Unwatched()}
	defer w.Motion.Close()
	store := mockstore.New(time.Now(), 0)
	a := New(w, store, Services{MiniApps: miniappprefs.New(miniapp.Shared)})
	t.Cleanup(a.Close)
	var played []*silentPlayback
	var mu sync.Mutex
	a.history.audio.prepare = func(src audio.Source) (audioPlayback, error) {
		s := &silentPlayback{src: src}
		mu.Lock()
		played = append(played, s)
		mu.Unlock()
		return s, nil
	}
	me := store.Me()
	gtx := layout.Context{Ops: new(op.Ops), Now: time.Now(), Constraints: layout.Exact(image.Pt(900, 800)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
	for _, c := range []struct {
		name string
		info *chatInfo
		open func()
	}{
		{"own", a.profile.info, func() { a.section = section{kind: sectionProfile}; a.profile.open(me) }},
		{"another's", a.info, func() { chat, _ := chatByID(store.Chats(), 2); a.info.Open(chat) }},
	} {
		mu.Lock()
		played = nil
		mu.Unlock()
		c.open()
		awaitShared(t, c.info)
		waitAudio(t, c.name+": the profile did not come", func() bool { c.info.drainProfile(); return c.info.profile.Music != nil })
		c.info.music.click.Click()
		c.info.update(gtx, a.catalog())
		awaitShared(t, c.info)
		if c.info.section != model.SharedSavedMusic || len(c.info.messages) < 2 || !c.info.messages[0].Playlist {
			t.Fatalf("%s: the song opened section %q with %d songs", c.name, c.info.section, len(c.info.messages))
		}
		first, second := c.info.messages[0], c.info.messages[1]
		// What a click on the song's button does.
		c.info.renderer.audio.toggle(c.info.renderer, first, -1)
		waitAudio(t, c.name+": the song did not play", func() bool { return a.history.audio.state(first).playing })
		if !a.history.audioBarLive() {
			t.Fatalf("%s: the bar does not tell the song", c.name)
		}
		mu.Lock()
		song := played[0]
		mu.Unlock()
		song.end()
		waitAudio(t, c.name+": the playlist did not go on", func() bool { return a.history.audio.state(second).playing })

		// Away from the playlist, the bar goes on through it, and goes
		// back to it.
		c.info.goBack()
		a.info.Close()
		if before, _ := a.history.audio.around(); !before {
			t.Fatalf("%s: away from the playlist, the bar sees no song before the second", c.name)
		}
		a.history.audio.skipFrom(second.Key, -1)
		waitAudio(t, c.name+": the bar did not go back to the first", func() bool { return a.history.audio.state(first).playing })
		a.history.audio.seekMusic(second.Key, 0.8)
		if state := a.history.audio.state(first); state.progress != 0 || !state.playing {
			t.Fatalf("a drag from the previous song changed its successor: %+v", state)
		}
		a.section = section{kind: sectionSettings}
		bar := func() {
			gtx.Ops.Reset()
			a.withAudioBar(gtx, a.catalog(), func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: gtx.Constraints.Max} })
		}
		bar()
		a.history.audioBar.bar.click.Click()
		bar()
		if c.info.section != model.SharedSavedMusic || !c.info.visible {
			t.Fatalf("%s: the bar opened section %q, shown %v", c.name, c.info.section, c.info.visible)
		}
		if c.info == a.profile.info && a.section.kind != sectionProfile {
			t.Fatalf("the bar opened section %+v, not the profile", a.section)
		}
		a.history.audio.stop()
	}
}

// Opening and closing the music window preserves the playback which owns the
// queue. A child command carries the key it was drawn for.
func TestMusicWindowSharesPlayback(t *testing.T) {
	var specs []appwindow.Spec
	w := testWindow(t)
	store := mockstore.New(time.Now(), 0)
	a := New(w, store, Services{MiniApps: miniappprefs.New(miniapp.Shared), OpenWindow: func(s appwindow.Spec) { specs = append(specs, s) }})
	t.Cleanup(a.Close)
	p := a.history
	var opened atomic.Int32
	p.audio.prepare = func(src audio.Source) (audioPlayback, error) {
		opened.Add(1)
		return &silentPlayback{src: src}, nil
	}
	var m model.Message
	for _, item := range store.History(2).Messages {
		if item.Kind == model.MessageMusic {
			m = item
			break
		}
	}
	p.chat = 2
	p.audio.toggle(p, m, 0.5)
	waitAudio(t, "song did not start", func() bool { return p.audio.state(m).playing })
	initial := p.audio.state(m)
	p.openMusic()
	p.openMusic()
	if len(specs) != 1 {
		t.Fatalf("opened %d windows while Build was pending", len(specs))
	}
	child := specs[0].Build(testWindow(t)).(*musicWindow)
	child.meter(true)
	source := child.visual.metered
	if source == nil || source.meter.Load() == nil {
		t.Fatal("meter did not start")
	}
	child.SetSuspended(true)
	if source.meter.Load() != nil || child.visual.metered != nil {
		t.Fatal("suspended window kept the meter")
	}
	child.SetSuspended(false)
	// The compact action follows the live window bounds, including any
	// app-drawn caption excluded from the content's layout.
	child.menu.show("more")
	gtx := layout.Context{Metric: unit.Metric{PxPerDp: 1.25, PxPerSp: 1.25}}
	opts := specs[0].Options
	initialSize := image.Pt(gtx.Dp(opts.Width), gtx.Dp(opts.Height))
	child.SetNativeView(0, gtx.Dp(30))
	for _, delta := range []image.Point{{}, {X: 1}, {Y: 1}, {X: -30, Y: -80}, {X: 100, Y: 100}, {}} {
		gtx.Constraints = layout.Exact(initialSize.Add(delta).Sub(image.Pt(0, child.caption)))
		visible := false
		for _, row := range child.menuRows(gtx, child.menu.page, m, initial, 1) {
			if row.id == "compact" {
				visible = true
			}
		}
		if visible != (delta.X > 0 || delta.Y > 0) {
			t.Fatalf("window size change %v: compact action visible=%v", delta, visible)
		}
	}
	child.menu.show("")
	child.player.toggleMusic(m.Key)
	paused := p.audio.state(m)
	if paused.playing || paused.elapsed != initial.elapsed {
		t.Fatalf("pausing from the child left %+v", paused)
	}
	p.audio.toggle(p, m, -1)
	if !child.player.state(m).playing {
		t.Fatal("child did not see resume from the mini-player")
	}
	child.Close()
	specs[0].Closed()
	p.openMusic()
	if len(specs) != 2 || p.audio.state(m) != initial {
		t.Fatal("reopening changed playback")
	}
	p.audio.toggle(p, m, -1)
	reopened := specs[1].Build(testWindow(t)).(*musicWindow)
	reopened.player.toggleMusic(model.MessageKey{})
	if p.audio.state(m).playing {
		t.Fatal("a stale command resumed another track")
	}
	reopened.player.seekMusic(m.Key, 0.75)
	moved := p.audio.state(m)
	if moved.playing || moved.progress < 0.74 || moved.progress > 0.76 {
		t.Fatalf("seek while paused: %+v", moved)
	}
	reopened.player.seekMusic(model.MessageKey{}, 0.1)
	if p.audio.state(m) != moved {
		t.Fatal("release of an old drag moved the current song")
	}
	reopened.player.chooseTempo(m.Key, 1.2)
	if prefs := a.preferences.Global(); prefs.MusicSpeed != 1.2 || prefs.VoiceSpeed == 1.2 {
		t.Fatalf("song speed %v, voice speed %v", prefs.MusicSpeed, prefs.VoiceSpeed)
	}
	if opened.Load() != 1 {
		t.Fatalf("opened the output %d times", opened.Load())
	}
	a.music.CloseWindow()
	reopened.Close()
	specs[1].Closed()
}
