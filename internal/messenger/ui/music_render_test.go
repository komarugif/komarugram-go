// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/lyrics"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/audio"
)

// Use a fixed playback position and frame clock for comparisons with the recording.
func TestRenderMusicPlayer(t *testing.T) { rendering(t, musicPlayerRender) }

func musicPlayerRender(t *testing.T) {
	dir := os.Getenv("AUDIO_PNG_DIR")
	if dir == "" {
		t.Skip("set AUDIO_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	p, playedAt, find := audioHarnessPage(t)
	m := find("demo/music")
	p.chat = m.Key.ChatID
	p.audio.toggle(p, m, 0.46)
	waitAudio(t, "song did not start", func() bool { return p.audio.state(m).playing })
	var cover audioRow
	waitAudio(t, "cover did not load", func() bool { return cover.songCover(p.media, m, image.Pt(400, 400)) != nil })
	for _, dark := range []bool{false, true} {
		name, sc := "light", schemes.SchemeBaselineLight()
		if dark {
			name, sc = "dark", schemes.SchemeBaselineDark()
		}
		w := &musicWindow{player: p.audio, l: localization.For("ru"), media: p.media, source: p.source}
		var router input.Router
		gtx := layout.Context{Source: router.Source(), Now: time.Unix(100, 0), Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		theme := testTheme(gtx, sc)
		full, small := image.Pt(420, 820), image.Pt(320, 460)
		frame := func(size image.Point, delta time.Duration) {
			settleBubble()
			gtx.Ops.Reset()
			gtx.Constraints = layout.Exact(size)
			gtx.Now = gtx.Now.Add(delta)
			wdk.InitMaterialThemeInContext(gtx, theme)
			w.Layout(gtx)
			router.Frame(gtx.Ops)
		}
		film := func(view string) {
			t.Helper()
			if !dark && view != "rhythm" {
				return
			}
			size := image.Pt(380, 680)
			if view == "rhythm" {
				size = full
			}
			strip := image.NewRGBA(image.Rect(0, 0, 5*size.X, size.Y))
			for i, ms := range []int{0, 55, 55, 70, 350} {
				if view == "rhythm" {
					// Drive the silent output with real decoded demo frames. Advance
					// both clocks at 30 Hz, taking every third frame for the strip.
					var pcm [audio.Rate / 30]audio.Frame
					for range 3 {
						if n, err := playedAt(0).src.Read(pcm[:]); err != nil || n != len(pcm) {
							t.Fatalf("demo audio: %d samples, %v", n, err)
						}
						frame(size, time.Second/30)
					}
				} else {
					frame(size, time.Duration(ms)*time.Millisecond)
				}
				im, err := renderSnapshot(gtx.Ops, size)
				if err != nil {
					t.Fatal(err)
				}
				draw.Draw(strip, image.Rectangle{Max: size}.Add(image.Pt(i*size.X, 0)), im, image.Point{}, draw.Src)
			}
			if view == "rhythm" {
				view += "-" + name
			}
			file, err := os.Create(filepath.Join(dir, "music-motion-"+view+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if err = png.Encode(file, strip); err != nil {
				t.Fatal(err)
			}
		}
		save := func(view string, size image.Point) {
			t.Helper()
			im, err := renderSnapshot(gtx.Ops, size)
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(filepath.Join(dir, "music-"+view+"-"+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err = png.Encode(f, im); err != nil {
				t.Fatal(err)
			}
		}
		shot := func(view string, size image.Point) {
			t.Helper()
			for range 2 {
				frame(size, time.Second)
			}
			save(view, size)
		}
		shot("cover", full)
		if dark {
			wide := image.Pt(1440, 1000)
			shot("wide", wide)
			w.menu.show("more")
			shot("wide-menu", wide)
			shot("restored-menu", image.Pt(420, 760))
			w.menu.show("details")
			shot("wide-details", wide)
			w.menu.show("speed")
			shot("wide-speed", wide)
			w.menu.show("")
			frame(image.Pt(380, 680), time.Second)
			w.menu.show("more")
			film("menu-open")
			w.menu.show("")
			film("menu-close")
			w.menu.show("settings")
			film("settings-open")
			w.menu.show("")
			film("settings-close")
			shot("tall", image.Pt(1400, 1400))
			frame(full, time.Second)
		}
		film("rhythm")
		p.audio.seekMusic(m.Key, 0.46)
		for _, page := range []string{"more", "details", "settings", "speed"} {
			w.menu.show(page)
			shot(page, full)
		}
		// A detail under the pointer, its ripple as it is pressed, and the
		// toast of its value copied once released.
		w.menu.show("details")
		frame(full, time.Second)
		frame(full, time.Second)
		hovered := hoverLabel(t, &router, w.l.T("player.format"))
		frame(full, time.Second)
		shot("details-hover", full)
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: hovered})
		frame(full, 0)
		frame(full, 120*time.Millisecond)
		save("details-press", full)
		router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: hovered})
		w.Update(gtx)
		if _, copied, ok := router.WriteClipboard(); !ok || string(copied) != "MP3" {
			t.Fatalf("a click on the format copied %q, %v", copied, ok)
		}
		shot("details-copied", full)
		// The pointer over a setting and over the sheet's back row: their
		// hover keeps to the card's inset and corners, and to the sheet's.
		// The sheet slides in first: a pointer resting where a row arrives
		// later is not over it until it moves.
		w.menu.show("settings")
		frame(full, time.Second)
		frame(full, time.Second)
		for _, k := range []string{"rhythm", "settings"} {
			hoverLabel(t, &router, w.l.T("player."+k))
			// The hover is seen in the frame after; its layer fades in
			// from the one after that.
			frame(full, time.Second)
			shot("settings-hover-"+k, full)
		}
		// Off the sheet, for the shots after.
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(1, 1)})
		frame(full, time.Second)
		// The transitions between tracks set: the sliders' tracks filled,
		// their values in seconds.
		prefs := w.visual.prefs
		w.visual.prefs.FadeMs, w.visual.prefs.OverlapMs = 2500, 6000
		w.visual.prefs.ManualFadeMs, w.visual.prefs.ManualOverlapMs = 1000, 500
		shot("settings-transitions", full)
		// The sheet shows its switches; the rest is scrolled up to.
		w.menu.list.Position = layout.Position{First: 6}
		shot("settings-scrolled", full)
		w.menu.list.Position = layout.Position{}
		w.visual.prefs = prefs
		shot("settings-compact", small)
		w.menu.show("")
		w.visual.prefs.PlainCover = true
		shot("neutral", full)
		w.visual.prefs.PlainCover = false
		w.visual.prefs.LineProgress = "horizontal"
		shot("compact", small)
		w.scrub.active, w.scrub.fraction = true, 0.71
		shot("seek", full)
		w.scrub.active = false
		// The picker of the chat to forward the song to, over the window.
		w.store, _ = p.source.(model.Store)
		w.openForward(gtx, m)
		shot("forward", full)
		w.forward.modal.Close()
		frame(full, time.Second)
		frame(full, time.Second)
		// The pointer over a button, its hover and its tooltip shown, then
		// off the window for the shots after.
		frame(full, time.Second)
		hoverLabel(t, &router, w.l.T("player.collapse"))
		shot("tip", full)
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(1, 1)})
		frame(full, time.Second)
		if dark {
			// A title too long for its line rests, then runs across it, and
			// its next copy follows it in.
			title := m.Media.Title
			m.Media.Title = "Очень длинное название трека, которое не помещается в строку"
			size := image.Pt(380, 680)
			strip := image.NewRGBA(image.Rect(0, 0, 5*size.X, size.Y))
			for i, d := range []time.Duration{time.Second, 3 * time.Second, 7 * time.Second, 8 * time.Second, 4 * time.Second} {
				frame(size, d)
				im, err := renderSnapshot(gtx.Ops, size)
				if err != nil {
					t.Fatal(err)
				}
				draw.Draw(strip, image.Rectangle{Max: size}.Add(image.Pt(i*size.X, 0)), im, image.Point{}, draw.Src)
			}
			m.Media.Title = title
			f, err := os.Create(filepath.Join(dir, "music-motion-marquee.png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, strip)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
		frame(image.Pt(380, 680), time.Second)
		frame(image.Pt(380, 680), time.Second)
		w.lyrics = musicLyrics{open: true, key: m.Key, mediaID: m.Media.ID, active: -2, list: scroll.List{List: layout.List{Axis: layout.Vertical}, HideScrollbar: true}, result: lyrics.Result{Song: lyrics.Parse("[00:00]Город засыпает\n[00:01]По рельсам скользит свет\n[00:04]Последний трамвай идёт домой")}}
		frame(image.Pt(380, 680), 0)
		film("lyrics")
		shot("lines", full)

		w.visual.prefs.LineProgress = "vertical"
		shot("vertical", full)
		w.lyrics.result = lyrics.Result{Err: lyrics.ErrOffline}
		shot("offline", small)
		w.lyrics.open = false
		w.queuePanel.open = true
		w.queuePanel.search.SetText("No matches")
		shot("empty", small)
		w.queuePanel.search.SetText("")
		shot("queue-compact", small)
		w.queuePanel.open = false
		frame(image.Pt(380, 680), time.Second)
		frame(image.Pt(380, 680), time.Second)
		p.audio.toggleMusic(m.Key)
		film("pause")
		shot("paused", full)
		p.audio.toggleMusic(m.Key)
		if dark {
			page, err := p.source.(model.SharedCollectionSource).SharedCollection(t.Context(), 2, model.SharedSavedMusic, "", 60)
			if err != nil || len(page.Messages) < 2 {
				t.Fatal("demo playlist:", err)
			}
			p.audioList = func() []model.Message { return page.Messages }
			p.audio.toggle(p, page.Messages[0], 0.46)
			waitAudio(t, "song did not start", func() bool { return p.audio.state(page.Messages[0]).playing })
			for range 2 {
				frame(image.Pt(380, 680), time.Second)
			}
			w.queuePanel.open = true
			film("queue")
			w.queuePanel.open = false
			for range 2 {
				frame(image.Pt(380, 680), time.Second)
			}
			p.audio.skipFrom(page.Messages[0].Key, 1)
			waitAudio(t, "skip did not advance", func() bool { return p.audio.state(page.Messages[1]).playing })
			film("skip")
		}
		w.meter(false)
		w.images.Release()
	}
}
