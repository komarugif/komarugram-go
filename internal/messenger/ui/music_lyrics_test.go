// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/lyrics"
	"komarugram/internal/messenger/model"
)

func TestRenderMusicLyrics(t *testing.T) { rendering(t, musicLyricsRender) }

func musicLyricsRender(t *testing.T) {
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
	p.chat = m.Key.ChatID
	p.audio.toggle(p, m, 0.5)
	waitAudio(t, "song did not start", func() bool { return p.audio.state(m).playing })
	p.audio.pause()
	w := &musicWindow{w: &appwindow.Window{}, player: p.audio, l: localization.For("ru"), media: p.media, source: p.source, ownerChanged: func() {}}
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
	p.chat = m.Key.ChatID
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

func TestMusicLineProgress(t *testing.T) {
	song := lyrics.Parse("[00:01]First line\n[00:02]Short\n[00:40]Last")
	if lineFraction(song, 0, 1500*time.Millisecond) != 0.5 || lineFraction(song, 1, 6*time.Second) != 1 || lineFraction(song, 2, 39*time.Second) != 0 {
		t.Fatal("line fill escaped its timestamp or lasted into an instrumental break")
	}
}

// A new timestamp may arrive while the preceding line is still moving.
// There must be no instantaneous step, even far into a wrapped song.
func TestMusicLyricsFollowContinuity(t *testing.T) {
	skipFrames(t)
	gtx := layout.Context{Now: time.Unix(100, 0), Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}, Constraints: layout.Exact(image.Pt(320, 290))}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineDark()))
	w := new(musicWindow)
	l := &w.lyrics
	l.reset()
	song := lyrics.Song{Timed: true}
	for i := range 96 {
		text := "Ночной трамвай"
		if i%3 == 0 {
			text = "На повороте длинная дорожка света бежит по рельсам до самого моста"
		}
		song.Lines = append(song.Lines, lyrics.Line{At: time.Duration(i) * time.Second, Text: text})
	}
	l.result.Song = song
	frame := func(delta time.Duration, line int) layout.Position {
		settleBubble()
		gtx.Now = gtx.Now.Add(delta)
		gtx.Ops.Reset()
		w.lyricLines(gtx, time.Duration(line)*time.Second)
		return l.list.Position
	}
	frame(0, 60)
	frame(time.Second, 61)
	mid := frame(70*time.Millisecond, 61)
	next := frame(0, 62)
	if mid.First == 0 && mid.Offset == 0 {
		t.Fatal("lyrics never followed the song")
	}
	if mid.First != next.First || mid.Offset != next.Offset {
		t.Errorf("retarget jumped from row %d + %dpx to %d + %dpx", mid.First, mid.Offset, next.First, next.Offset)
	}
	for i := 62; i < 78; i++ {
		frame(time.Second, i)
		frame(time.Second, i+1)
		before := frame(token.DurationMedium3-time.Millisecond, i+1)
		after := frame(time.Millisecond, i+1)
		top, visible := l.lineTop(i + 1)
		if !visible || (2*top+l.row(i+1).height-l.viewport.Y) > 1 || (2*top+l.row(i+1).height-l.viewport.Y) < -1 {
			t.Fatalf("line %d did not settle in the center", i+1)
		}
		if before.First != after.First || before.Offset != after.Offset {
			t.Fatalf("last millisecond at line %d jumped from row %d + %dpx to %d + %dpx", i+1, before.First, before.Offset, after.First, after.Offset)
		}
	}
}

// Back to following the song after the user scrolled the lyrics, the list
// glides to the active line: from where the line is when it is in sight,
// from the edge it is beyond when it is not; never in a jump.
func TestMusicLyricsGlideBackAfterScroll(t *testing.T) {
	skipFrames(t)
	gtx := layout.Context{Now: time.Unix(100, 0), Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}, Constraints: layout.Exact(image.Pt(320, 290))}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineDark()))
	w := new(musicWindow)
	l := &w.lyrics
	l.reset()
	song := lyrics.Song{Timed: true}
	for i := range 96 {
		song.Lines = append(song.Lines, lyrics.Line{At: time.Duration(i) * time.Second, Text: "Ночной трамвай"})
	}
	l.result.Song = song
	frame := func(delta time.Duration) {
		settleBubble()
		gtx.Now = gtx.Now.Add(delta)
		gtx.Ops.Reset()
		w.lyricLines(gtx, 60*time.Second)
	}
	settled := func(c int) bool { return c >= -1 && c <= 1 }
	center := func() int {
		top, visible := l.lineTop(60)
		if !visible {
			return math.MaxInt
		}
		return 2*top + l.row(60).height - l.viewport.Y
	}
	scrollAndComeBack := func(name string, scroll func()) {
		t.Helper()
		frame(0)
		frame(time.Second)
		if c := center(); !settled(c) {
			t.Fatalf("%s: line 60 not in the center before the scroll: %d", name, c)
		}
		// The user scrolls; three seconds later the lyrics follow again.
		scroll()
		l.manualUntil = gtx.Now.Add(3 * time.Second)
		frame(3 * time.Second)
		if settled(center()) {
			t.Fatalf("%s: the list jumped back to the line at once", name)
		}
		frame(token.DurationMedium3 / 2)
		if c := center(); settled(c) || c == math.MaxInt {
			t.Fatalf("%s: halfway back, the line is at %d", name, c)
		}
		frame(token.DurationMedium3)
		if c := center(); !settled(c) {
			t.Fatalf("%s: the line did not come back to the center: %d", name, c)
		}
	}
	scrollAndComeBack("in sight", func() { l.list.Position.Offset += 60 })
	scrollAndComeBack("out of sight", func() { l.list.Position = layout.Position{} })
}
