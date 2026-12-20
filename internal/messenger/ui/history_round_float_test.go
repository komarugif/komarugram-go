// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"os"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func TestFloatingRound(t *testing.T) {
	var m model.Message
	h := newMenuHarness(t, func(_ *menuStore, messages []model.Message) {
		r := &messages[1]
		r.Kind, r.Text = model.MessageRound, ""
		r.Media = &model.MessageMedia{ID: "round", Width: 240, Height: 240, Duration: 30 * time.Second}
		m = *r
	})
	p := h.page
	p.audioList = func() []model.Message { return p.messages }
	var opened model.MessageKey
	p.openRounds = func(msg model.Message) { opened = msg.Key }
	circle := func() f32.Point {
		t.Helper()
		return center(semanticsOf(&h.router).control(t, semantic.Button, "Video message").Desc.Bounds)
	}
	h.press(pointer.ButtonTertiary, circle())
	if opened != m.Key || p.audio.state(m).active {
		t.Fatal("middle click on the message must open its strip without starting audio")
	}
	// Stand in for a decoder that already supplied a frame, and the
	// device playing its sound. Scrolling must not open another player.
	data, err := mockstore.New(h.now, 0).Media(t.Context(), model.Message{Media: &model.MessageMedia{ID: "demo/photo"}})
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	frame := image.NewRGBA(im.Bounds())
	draw.Draw(frame, frame.Bounds(), im, image.Point{}, draw.Src)
	sound := silenceOf(m.Media.Duration)
	sound.pos = sound.samples / 3
	play := &silentPlayback{src: sound, playing: true}
	a := p.audio
	a.key, a.msg, a.list, a.page = m.Key, m, p.chat, p
	a.video, a.playback, a.samples = &roundVideo{picture: frame}, play, sound.samples
	h.frame()
	if p.floatingRound.key != (model.MessageKey{}) {
		t.Fatal("duplicate player while the row is visible")
	}
	p.jumpTo(19)
	h.frame()
	if p.floatingRound.key != m.Key || a.playback != play || !play.Playing() {
		t.Fatal("scrolling away did not float the same player")
	}
	if path := os.Getenv("ROUND_FLOAT_PNG"); path != "" {
		img, err := renderSnapshot(h.ops, image.Pt(500, 700))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	opened = model.MessageKey{}
	h.press(pointer.ButtonTertiary, circle())
	if opened != m.Key || !play.Playing() {
		t.Fatal("floating middle click did not open the same video")
	}
	h.press(pointer.ButtonPrimary, circle())
	if play.Playing() {
		t.Fatal("floating click did not pause playback")
	}
	h.now = h.now.Add(time.Second)
	h.press(pointer.ButtonPrimary, circle())
	if !play.Playing() {
		t.Fatal("floating click did not resume playback")
	}
	drag := func(to f32.Point) {
		h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: circle()})
		h.frame()
		h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: to})
		h.frame()
		h.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: to})
		h.frame()
	}
	drag(f32.Pt(100, 480))
	if !p.floatingRound.left || !p.floatingRound.bottom || !play.Playing() {
		t.Fatal("drag did not dock at the nearest corner")
	}
	h.now = h.now.Add(time.Second)
	h.press(pointer.ButtonPrimary, circle())
	h.press(pointer.ButtonPrimary, circle())
	h.frame()
	if p.floatingRound.key != (model.MessageKey{}) || !play.Playing() {
		t.Fatal("double click did not return to the playing row")
	}
	p.jumpTo(19)
	h.frame()
	drag(f32.Pt(-100, 400))
	h.frame()
	if !play.isClosed() || p.floatingRound.key != (model.MessageKey{}) {
		t.Fatal("drag out did not dismiss playback")
	}
}
