// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"gio-mw/defaults/schemes"
	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/unit"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/audio"

	"gioui.org/layout"
)

// TestRenderAudio draws the demo's voice messages and music in the history:
// voice messages with the waveform Telegram sends and without, whose
// waveforms are worked out as they show (the M4A one's decoder is fetched),
// and music with its bar, paused at 60%: one plays at a time, and the bar
// over the chat tells which; and the video message, before it plays and
// while it does (its decoders are fetched). In the light and the dark
// theme, into AUDIO_PNG_DIR; and a tooltip of the bar's:
//
//	AUDIO_PNG_DIR=/tmp/voice go test ./internal/messenger/ui -run RenderAudio
func TestRenderAudio(t *testing.T) { rendering(t, audioRender) }

func audioRender(t *testing.T) {
	dir := os.Getenv("AUDIO_PNG_DIR")
	if dir == "" {
		t.Skip("set AUDIO_PNG_DIR to a directory")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("../../..")
	l := localization.For("ru")
	for _, dark := range []bool{false, true} {
		p, _, find := audioHarnessPage(t)
		p.images = &imageOps{}
		p.openMusic = func() {}
		voiced := find("demo/voice")
		// Scroll so that the voice messages are at the top.
		draw := func(gtx layout.Context) {
			p.images.BeginFrame()
			p.media.BeginFrame()
			p.Layout(gtx, model.Chat{ID: 2}, l, false)
			p.media.EndFrame()
			p.images.EndFrame()
		}
		renderToast(t, filepath.Join(dir, "scratch.png"), image.Pt(600, 820), dark, draw)
		for i, m := range p.messages {
			if m.Key == voiced.Key {
				p.list.Position = layout.Position{First: i, BeforeEnd: true}
			}
		}
		music := find("demo/music")
		p.audio.toggle(p, music, 0.6)
		waitAudio(t, "the music did not start", func() bool { return p.audio.state(music).playing })
		p.audio.toggle(p, music, -1)
		theme := "light"
		if dark {
			theme = "dark"
		}
		renderToast(t, filepath.Join(dir, "audio-"+theme+".png"), image.Pt(600, 820), dark, draw)
		// The order music plays in, shuffled and repeating the track, the
		// pointer over the shuffle button: its tooltip and its hover.
		p.audio.setOrder(repeatOne, true)
		var orderRouter input.Router
		hovered := false
		renderToast(t, filepath.Join(dir, "audio-order-"+theme+".png"), image.Pt(600, 820), dark, func(gtx layout.Context) {
			gtx.Source = orderRouter.Source()
			draw(gtx)
			orderRouter.Frame(gtx.Ops)
			if !hovered {
				hovered = true
				orderRouter.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(380, 30)})
			}
		})
		p.audioBar.tips = tooltips{}
		p.audio.setOrder(repeatOff, false)
		window := &musicWindow{player: p.audio, l: l, media: p.media}
		renderToast(t, filepath.Join(dir, "music-window-"+theme+".png"), image.Pt(500, 675), dark, window.Layout)
		window.menu.page = "speed"
		window.scrub.active, window.scrub.fraction = true, 0.75
		renderToast(t, filepath.Join(dir, "music-window-controls-"+theme+".png"), image.Pt(420, 540), dark, window.Layout)
		window.menu.page, window.scrub.active = "", false
		window.images.Release()
		// A voice message at one and a half its speed: the bar over the
		// chat has the button of the speed.
		p.audio.nextSpeed()
		p.audio.toggle(p, voiced, 0.3)
		waitAudio(t, "the voice message did not start", func() bool { return p.audio.state(voiced).playing })
		p.audio.toggle(p, voiced, -1)
		// With the volume slider held at 60%.
		p.audio.setVolume(0.6, false)
		p.audioBar.slider.dragging = true
		renderToast(t, filepath.Join(dir, "audio-voice-"+theme+".png"), image.Pt(600, 820), dark, draw)
		p.audioBar.slider.dragging = false
		p.audio.setVolume(1, false)
		// The pointer over the bar's button that ends it, its tooltip shown
		// below the bar, over the chat.
		var router input.Router
		moved := false
		renderToast(t, filepath.Join(dir, "audio-tip-"+theme+".png"), image.Pt(600, 820), dark, func(gtx layout.Context) {
			gtx.Source = router.Source()
			draw(gtx)
			router.Frame(gtx.Ops)
			if !moved {
				// Once the bar's areas are there to meet it.
				moved = true
				router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(565, 30)})
			}
		})
		p.audioBar.tips = tooltips{}
		// The music while its file opens: the ring of a file's download
		// on its button, the voice message's bar still over the chat.
		play := p.audio.prepare
		opened := make(chan struct{})
		p.audio.prepare = func(src audio.Source) (audioPlayback, error) {
			<-opened
			return play(src)
		}
		untagged := music
		media := *music.Media
		media.Thumbnail, media.Duration = nil, 0
		untagged.Media = &media
		p.audio.toggle(p, untagged, -1)
		window.menu.page, window.scrub.active = "", false
		renderToast(t, filepath.Join(dir, "music-window-loading-"+theme+".png"), image.Pt(440, 460), dark, window.Layout)
		window.images.Release()
		renderToast(t, filepath.Join(dir, "audio-loading-"+theme+".png"), image.Pt(600, 820), dark, draw)
		p.audio.stop()
		close(opened)
		p.audio.prepare = play

		// A video message: its thumbnail while it does not play, not seen
		// yet; then paused at 40%, its picture and the ring of what was
		// seen, the bar over the chat telling of it.
		round := find("demo/round")
		p.audio.stop()
		for i, m := range p.messages {
			if m.Key == round.Key {
				p.list.Position = layout.Position{First: max(0, i-2), BeforeEnd: true}
			}
		}
		renderToast(t, filepath.Join(dir, "scratch.png"), image.Pt(600, 820), dark, draw)
		waitAudio(t, "the thumbnail did not load", func() bool {
			target := round
			target.Kind, target.Media = model.MessagePhoto, round.Media.Thumbnail
			return p.media.StatusFit(target, false, image.Pt(240, 240), true).Frame != nil
		})
		renderToast(t, filepath.Join(dir, "round-idle-"+theme+".png"), image.Pt(600, 820), dark, draw)
		p.audio.toggle(p, round, 0.4)
		waitAudio(t, "the video message did not start", func() bool { return p.audio.state(round).playing })
		p.audio.toggle(p, round, -1)
		waitAudio(t, "the video message has no picture", func() bool {
			renderToast(t, filepath.Join(dir, "scratch.png"), image.Pt(600, 820), dark, draw)
			p.audio.mu.Lock()
			video := p.audio.video
			p.audio.mu.Unlock()
			return video != nil && time.Duration(video.shownAt.Load()) > 14*time.Second
		})
		renderToast(t, filepath.Join(dir, "round-"+theme+".png"), image.Pt(600, 820), dark, draw)
		p.audio.stop()
	}
	os.Remove(filepath.Join(dir, "scratch.png"))
}

// TestRenderMusicQueue captures the profile queue and its reorder animation.
func TestRenderMusicQueue(t *testing.T) { rendering(t, musicQueueRender) }

func musicQueueRender(t *testing.T) {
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
	t.Chdir("../../..")
	p, _, _ := audioHarnessPage(t)
	profile, err := p.source.(model.SharedCollectionSource).SharedCollection(t.Context(), 2, model.SharedSavedMusic, "", 60)
	if err != nil || len(profile.Messages) < 3 {
		t.Fatal("demo playlist:", err)
	}
	p.audioList = func() []model.Message { return profile.Messages }
	p.audio.toggle(p, profile.Messages[0], -1)
	waitAudio(t, "profile song did not start", func() bool { return p.audio.state(profile.Messages[0]).playing })
	w := &musicWindow{player: p.audio, l: localization.For("ru"), media: p.media, source: p.source, ownerChanged: func() {}}
	defer w.images.Release()
	w.queuePanel.open = true
	for _, theme := range []string{"light", "dark"} {
		renderToast(t, filepath.Join(dir, "music-queue-"+theme+".png"), image.Pt(500, 675), theme == "dark", w.Layout)
	}
	renderQueueReorder(t, dir, w)
}

// Drive the normal queue handle with Gio input and capture the same list at
// four points in one drag. The filmstrip keeps the transition easy to inspect.
func renderQueueReorder(t *testing.T, dir string, w *musicWindow) {
	t.Helper()
	var router input.Router
	ops := new(op.Ops)
	size := image.Pt(400, 540)
	now := time.Now()
	gtx := layout.Context{Now: now, Ops: ops, Source: router.Source(), Constraints: layout.Exact(size), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
	theme := testTheme(gtx, schemes.SchemeBaselineLight())
	film := image.NewRGBA(image.Rect(0, 0, size.X*4, 290))
	frame := func(delta time.Duration, shot int) {
		settleBubble()
		t.Helper()
		gtx.Now = gtx.Now.Add(delta)
		ops.Reset()
		wdk.InitMaterialThemeInContext(gtx, theme)
		w.Update(gtx)
		w.Layout(gtx)
		router.Frame(ops)
		if shot >= 0 {
			img, err := renderSnapshot(ops, size)
			if err != nil {
				t.Fatal(err)
			}
			x := shot * size.X
			draw.Draw(film, image.Rect(x, 0, x+size.X, 290), img, image.Point{}, draw.Src)
		}
	}
	send := func(kind pointer.Kind, y float32) {
		buttons := pointer.ButtonPrimary
		if kind == pointer.Release {
			buttons = 0
		}
		router.Queue(pointer.Event{Source: pointer.Mouse, Kind: kind, Buttons: buttons, Position: f32.Pt(362, y)})
	}
	frame(0, 0)
	original := slices.Clone(w.queuePanel.visible)
	send(pointer.Press, 235)
	frame(16*time.Millisecond, -1)
	send(pointer.Move, 173)
	frame(16*time.Millisecond, -1)
	frame(60*time.Millisecond, 1)
	send(pointer.Move, 128)
	frame(16*time.Millisecond, -1)
	send(pointer.Release, 128)
	frame(16*time.Millisecond, -1)
	frame(50*time.Millisecond, 2)
	frame(350*time.Millisecond, 3)
	if got := w.queuePanel.visible; len(got) != 3 || got[0] != original[2] {
		t.Fatalf("queue after handle drag %v, before %v", got, original)
	}
	f, err := os.Create(filepath.Join(dir, "music-queue-reorder.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, film); err != nil {
		t.Fatal(err)
	}
	// A track under the pointer: its cover and handle keep off the edges
	// of its highlight. The hover is seen in the frame after the move,
	// and its layer fades in over the frames after that.
	hoverLabel(t, &router, "Рассвет над Байкалом")
	for range 3 {
		frame(time.Second, -1)
	}
	img, err := renderSnapshot(ops, size)
	if err != nil {
		t.Fatal(err)
	}
	hover, err := os.Create(filepath.Join(dir, "music-queue-hover.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer hover.Close()
	if err := png.Encode(hover, img.SubImage(image.Rect(0, 0, size.X, 290))); err != nil {
		t.Fatal(err)
	}
}
