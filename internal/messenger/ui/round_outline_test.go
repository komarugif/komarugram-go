// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func TestRoundShapeTiming(t *testing.T) {
	m := &model.MessageMedia{}
	if outlineAt(m, 0, 0).radius(100, .22) != 100 {
		t.Fatal("ordinary recording lost its circle")
	}
	m.RoundShapes = []model.RoundShapeEvent{
		{Shape: model.RoundHeart, Instant: true},
		{Shape: model.RoundHexagon, PTS: 48000},
		{Shape: model.RoundSquircle, PTS: 52800},
		{Shape: model.RoundCircle, PTS: 144000, Instant: true},
	}
	at := func(ms int) roundOutline { return outlineAt(m, time.Duration(ms)*time.Millisecond, 48000) }
	if at(1000) != (roundOutline{0, 1}) || at(2100) != (roundOutline{0, 0, 0, 1}) || at(3000) != (roundOutline{1}) {
		t.Fatal("wrong shape or transition time")
	}
	w := at(1100)
	if w[model.RoundHeart] <= 0 || w[model.RoundHexagon] <= 0 || w[model.RoundSquircle] != 0 || at(1110)[model.RoundSquircle] <= 0 {
		t.Fatalf("interrupted transition jumped: %v", w)
	}
	if at(500) != outlineAt(m, 0, 0) || at(500).radius(120, 0) >= at(500).radius(120, .5) {
		t.Fatal("seeking back did not restore the upright heart")
	}
	if got := outlineAt(m, time.Second, 90000); got[model.RoundSquircle] < .9 {
		t.Fatalf("ignored the video clock: %v", got)
	}
}

// The curves an outline is drawn with stay on the shape hit testing knows,
// in the middle of a transition too, and a part of it ends where the knob is.
func TestRoundOutlineCurves(t *testing.T) {
	const half = 240
	for _, w := range []roundOutline{{}, {1}, {0, 1}, {0, 0, 1}, {0, 0, 0, 1}, {0, .4, .6}, {.3, 0, 0, .7}} {
		weights := w.weights(half)
		at := func(points func(shape int) f32.Point) (p f32.Point) {
			for shape, weight := range weights {
				p = p.Add(points(shape).Mul(weight))
			}
			return p
		}
		table := roundTable()
		from := at(func(shape int) f32.Point { return table[roundCurves-1][shape].to })
		for i, c := range table {
			ctrl, to := at(func(shape int) f32.Point { return c[shape].ctrl }), at(func(shape int) f32.Point { return c[shape].to })
			for part := range 8 {
				turn := (float32(i) + float32(part+1)/8) / roundCurves
				_, end := cutCurve(from, ctrl, to, float64(turn)*2*math.Pi)
				if want := w.point(f32.Point{}, half, 0, turn); math.Hypot(float64(end.X-want.X), float64(end.Y-want.Y)) > .25 {
					t.Fatalf("%v at %.3f of the turn: %v, want %v", w, turn, end, want)
				}
			}
			from = to
		}
	}
}

// Draw a playing message, a transition and the same player after scrolling.
// ROUND_SHAPES_PNG saves the two themes side by side in rows.
func TestRoundShapes(t *testing.T) {
	renderingWith(t, "ROUND_SHAPES_PNG", func(t *testing.T) {
		data, err := mockstore.New(time.Now(), 0).Media(t.Context(), model.Message{Media: &model.MessageMedia{ID: "demo/photo"}})
		if err != nil {
			t.Fatal(err)
		}
		im, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		frame := image.NewRGBA(im.Bounds())
		draw.Draw(frame, frame.Bounds(), im, image.Point{}, draw.Src)
		const width, height = 302, 312
		path := os.Getenv("ROUND_SHAPES_PNG")
		var sheet *image.RGBA
		if path != "" {
			sheet = image.NewRGBA(image.Rect(0, 0, 3*width, 4*height))
		}
		for mode := range 2 {
			h := newMenuHarness(t, func(_ *menuStore, messages []model.Message) {
				m := &messages[0]
				m.Kind, m.Text = model.MessageRound, ""
				m.Media = &model.MessageMedia{ID: "round", Width: 240, Height: 240, MIMEType: "video/mp4", Duration: 10 * time.Second, RoundShapes: []model.RoundShapeEvent{
					{Shape: model.RoundHeart, PTS: 2000, Instant: true},
					{Shape: model.RoundHexagon, PTS: 4000},
					{Shape: model.RoundSquircle, PTS: 6000, Instant: true},
					{Shape: model.RoundHeart, PTS: 8000, Instant: true},
				}}
			})
			h.dark, h.width = mode == 1, width
			p := h.page
			p.audioList = func() []model.Message { return p.messages }
			m := p.messages[0]
			a := p.audio
			sound := silenceOf(m.Media.Duration)
			a.key, a.msg, a.page, a.list = m.Key, m, p, p.chat
			a.video, a.playback, a.samples = &roundVideo{picture: frame, timescale: 1000}, &silentPlayback{src: sound, playing: true}, sound.samples
			for index, ms := range []int{1600, 3700, 5100, 7600, 4100, 8600} {
				a.video.shownAt.Store(int64(time.Duration(ms) * time.Millisecond))
				sound.pos = sound.samples * int64(ms) / 10000
				if index == 5 {
					p.jumpTo(19)
				}
				h.frames(3)
				if index == 1 {
					// The hollow at the top does not take clicks. The ring below it does.
					s := &p.rows[1].audio.round
					if s.outline != (roundOutline{0, 1}) {
						t.Fatal("wrong playing frame")
					}
					origin := center(semanticsOf(&h.router).control(t, semantic.Button, "Video message").Desc.Bounds)
					h.press(pointer.ButtonPrimary, origin.Sub(f32.Pt(0, s.radius-2)))
					if !a.playback.Playing() || sound.pos != sound.samples*int64(ms)/10000 {
						t.Fatal("accepted a press in the hollow")
					}
					h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: origin.Sub(f32.Pt(0, s.outline.radius(s.radius, 0)-10))})
					h.frame()
					if !s.seeking {
						t.Fatal("cannot grab the shaped ring")
					}
					h.router.Queue(pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse})
					h.frames(2)
				}
				if index == 5 && p.floatingRound.key != m.Key {
					t.Fatal("no floating player")
				}
				if sheet != nil {
					img, err := renderSnapshot(h.ops, image.Pt(width, 700))
					if err != nil {
						t.Fatal(err)
					}
					tile := image.Rect(0, 0, width, height).Add(image.Pt(index%3*width, (mode*2+index/3)*height))
					draw.Draw(sheet, tile, img, image.Pt(0, 48), draw.Src)
				}
			}
			a.stop()
		}
		if sheet != nil {
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, sheet); err != nil {
				t.Fatal(err)
			}
		}
	})
}
