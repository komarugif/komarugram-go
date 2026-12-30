// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"bytes"
	"context"
	"image"
	"os"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/terminal"
)

// movingStore has a custom emoji that moves.
type movingStore struct{ *oneStore }

func (movingStore) CustomEmoji(context.Context, int64) (model.Message, error) {
	return model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "sample", MIMEType: "application/x-tgsticker"}}, nil
}

func (movingStore) Media(context.Context, model.Message) ([]byte, error) {
	return os.ReadFile("../../../assets/stickers/sample.tgs")
}

func newMovingHarness(t *testing.T, on func(*pixelScreen) tcell.Screen) (*harness, *pixelScreen, *time.Time) {
	const text = "раз 😀 два"
	var screen *pixelScreen
	clock := testNow
	h := newHarnessOn(t, movingStore{&oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: text, Entities: []model.Entity{customEmoji(text, "😀", 1)}},
	}}}, func(o *Options) { o.Now = func() time.Time { return clock } }, func(s *terminal.Screen) tcell.Screen {
		screen = &pixelScreen{Screen: s}
		return on(screen)
	})
	h.open("Мама")
	h.settle()
	h.draw()
	return h, screen, &clock
}

// due does the next step of what moves, and reports whether there was one.
func (h *harness) due() bool {
	select {
	case <-h.a.motion.due:
		h.a.move()
		return true
	case <-time.After(5 * motionStep):
		return false
	}
}

// An emoji that moves shows still first, then all its frames are sent, once, and
// it goes on by the time while the terminal has the keyboard.
func TestEmojiMoves(t *testing.T) {
	h, screen, now := newMovingHarness(t, func(s *pixelScreen) tcell.Screen { return s })
	if n := emojiCount(h.draw()); n != 1 || len(screen.sizes) != 1 {
		t.Errorf("%d emoji of %d stills", n, len(screen.sizes))
	}
	h.settle()
	h.draw()
	// Three seconds.
	if len(screen.frames) != 1 || screen.frames[0] != 30 || screen.last.Bounds() != image.Rect(0, 0, 30*20, 20) {
		t.Fatalf("sent %v frames, in %v", screen.frames, screen.last.Bounds())
	}
	for range 3 {
		*now = now.Add(motionStep)
		if !h.due() {
			t.Fatal("it stands still")
		}
	}
	if n := len(screen.steps); n != 3 || screen.steps[2] != screen.steps[0]+2 {
		t.Errorf("steps %v", screen.steps)
	}
	h.a.Focused(false)
	h.settle()
	h.due() // The one armed before.
	h.draw()
	if h.due() {
		t.Error("it moves out of sight")
	}
	h.a.Focused(true)
	h.settle()
	h.draw()
	if !h.due() {
		t.Error("it does not go on with the keyboard back")
	}
	h.a.Preferences.SetTerminal(preferences.Terminal{StillEmoji: true, StillGIFs: true, StillStickers: true})
	h.due()
	h.draw()
	if h.due() {
		t.Error("it moves turned off")
	}
	if n := emojiCount(h.draw()); n != 1 || len(screen.sizes) != 1 || len(screen.frames) != 1 {
		t.Errorf("%d emoji, sent again as %v and %v", n, screen.sizes, screen.frames)
	}
}

// By sixels each frame would go to the terminal anew: an emoji stands still.
func TestEmojiStandsStillBySixels(t *testing.T) {
	h, screen, _ := newMovingHarness(t, func(s *pixelScreen) tcell.Screen {
		return groundScreen{sixelScreen{s}, image.Black.C}
	})
	h.draw()
	if len(screen.sizes) != 1 || len(screen.frames) != 0 || h.due() {
		t.Errorf("sent %v and %v frames", screen.sizes, screen.frames)
	}
}

func TestStrip(t *testing.T) {
	var s stickers
	defer s.close()
	for name, want := range map[string]struct {
		mime   string
		frames int
	}{"sample.tgs": {"application/x-tgsticker", 30}, "circle.webm": {"video/webm", 10}} {
		data, err := os.ReadFile("../../../assets/stickers/" + name)
		if err != nil {
			t.Fatal(err)
		}
		size := image.Pt(24, 20)
		strip, n, err := s.strip(context.Background(), &model.MessageMedia{ID: name, MIMEType: want.mime}, data, size,
			func(im *image.RGBA) image.Image { return onGround(im, size, nil) })
		if err != nil || n != want.frames || strip.Rect.Size() != image.Pt(n*size.X, size.Y) {
			t.Errorf("%s: %d frames, %v", name, n, err)
			continue
		}
		frame := func(i int) []byte {
			var out []byte
			for y := range size.Y {
				out = append(out, strip.Pix[strip.PixOffset(i*size.X, y):strip.PixOffset(i*size.X, y)+4*size.X]...)
			}
			return out
		}
		different := 0
		for i := 1; i < n; i++ {
			if !bytes.Equal(frame(i), frame(i-1)) {
				different++
			}
		}
		// The circle of the other hardly moves.
		if name == "sample.tgs" && different < n/2 {
			t.Errorf("%s: %d of %d frames differ from the one before", name, different, n)
		}
	}
	if _, _, err := s.strip(context.Background(), &model.MessageMedia{ID: "bad", MIMEType: "video/webm"}, []byte("no"), image.Pt(20, 20), nil); err == nil {
		t.Error("no sticker is taken for one")
	}
}
