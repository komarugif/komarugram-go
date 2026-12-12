// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/layout"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/lyrics"
	"komarugram/internal/messenger/model"
)

func TestRenderMusicLyrics(t *testing.T) {
	dir := os.Getenv("AUDIO_PNG_DIR")
	if dir == "" {
		t.Skip("set AUDIO_PNG_DIR to a directory")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	p, _, find := audioHarnessPage(t)
	m := find("demo/music")
	p.audio.toggle(p, m, 0.5)
	waitAudio(t, "song did not start", func() bool { return p.audio.state(m).playing })
	p.audio.pause()
	w := &musicWindow{w: &appwindow.Window{}, player: p.audio, l: localization.For("ru"), media: p.media, source: p.source, musicControls: newMusicControls(), ownerChanged: func() {}}
	defer w.images.Release()
	defer w.lyrics.reset()
	w.lyrics.open = true
	waitAudio(t, "embedded lyrics did not load", func() bool { w.updateLyrics(layout.Context{}); return len(w.lyrics.result.Song.Lines) == 3 })
	if line := w.lyrics.result.Song.Active(2 * time.Second); line != 1 {
		t.Fatal("unexpected active line", line)
	}
	for _, theme := range []string{"light", "dark"} {
		renderToast(t, filepath.Join(dir, "music-lyrics-"+theme+".png"), image.Pt(500, 675), theme == "dark", w.Layout)
	}
	w.lyrics.online = true
	w.lyrics.result = lyrics.Result{Choices: []lyrics.Recording{
		{ISRC: "GBDUW0700005", Artist: "Демо-оркестр", Title: "Ночной трамвай", Album: "Студийная запись", Duration: 190},
		{ISRC: "US23A8927944", Artist: "Демо-оркестр", Title: "Ночной трамвай (Live)", Album: "Концерт", Duration: 224},
	}}
	w.lyrics.choices = w.lyrics.result.Choices
	w.lyrics.list.Position = layout.Position{}
	renderToast(t, filepath.Join(dir, "music-lyrics-versions.png"), image.Pt(440, 580), false, w.Layout)

}

// A click on a timed line moves the existing playback clock, preserving pause.
// A reply already buffered for the old track is discarded when switching.
func TestMusicLyricsSeekAndTrackChange(t *testing.T) {
	p, _, find := audioHarnessPage(t)
	m := find("demo/music")
	v := p.audio
	start := func(m model.Message) {
		v.toggle(p, m, 0.5)
		waitAudio(t, "song did not start", func() bool { return v.state(m).playing })
		v.pause()
	}
	start(m)
	w := &musicWindow{w: &appwindow.Window{}, player: v, source: p.source, ownerChanged: func() {}}
	defer w.lyrics.reset()
	w.lyrics.open = true
	frame := func() { w.updateLyrics(layout.Context{}) }
	waitAudio(t, "local lyrics did not load", func() bool { frame(); return len(w.lyrics.result.Song.Lines) > 0 })
	w.lyrics.row(1).click.Click()
	frame()
	if state := v.state(m); state.playing || state.elapsed < 1399*time.Millisecond || state.elapsed > 1401*time.Millisecond {
		t.Fatalf("paused line seek: %+v", state)
	}
	late := make(chan lyrics.Result, 1)
	late <- lyrics.Result{Err: lyrics.ErrLimited}
	w.lyrics.reply = late
	m.Key.MessageID++
	start(m)
	frame()
	if w.lyrics.key != m.Key || w.lyrics.result.Err != nil || len(late) != 1 {
		t.Fatal("old result reached the new track")
	}
	waitAudio(t, "new lyrics did not load", func() bool { frame(); return w.lyrics.result.Song.Active(2*time.Second) == 1 })
}
