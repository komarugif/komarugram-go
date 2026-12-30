// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"testing"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/terminal"
)

// fileStore has one file, of any media.
type fileStore struct {
	*oneStore
	data []byte
}

func (s fileStore) Media(context.Context, model.Message) ([]byte, error) { return s.data, nil }

// stickerHarness has a chat of one sticker open, in a file of the assets, or
// with name empty one that does not move: a red disk in the middle of nothing.
func stickerHarness(t *testing.T, name, mime string, look preferences.Terminal, on func(*pixelScreen) tcell.Screen) (*harness, *pixelScreen) {
	data, err := os.ReadFile("../../../assets/stickers/" + name)
	if name == "" {
		im := image.NewNRGBA(image.Rect(0, 0, 512, 512))
		for y := range 512 {
			for x := range 512 {
				if at := image.Pt(x-256, y-256); at.X*at.X+at.Y*at.Y < 200*200 {
					im.SetNRGBA(x, y, color.NRGBA{255, 0, 0, 255})
				}
			}
		}
		var b bytes.Buffer
		err = png.Encode(&b, im)
		data = b.Bytes()
	}
	if err != nil {
		t.Fatal(err)
	}
	var screen *pixelScreen
	store := fileStore{&oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "sticker", MIMEType: mime, Width: 512, Height: 512}}}}, data}
	h := newHarnessOn(t, store, nil, func(s *terminal.Screen) tcell.Screen {
		screen = &pixelScreen{Screen: s}
		if on == nil {
			return s
		}
		return on(screen)
	})
	h.a.Preferences.SetTerminal(look)
	h.open("Мама")
	return h, screen
}

var inHistory = preferences.Terminal{PicturesInHistory: true}

// drawnSticker is the picture there is of the sticker by one frame.
func (h *harness) drawnSticker() *picture {
	for key, one := range h.a.pictures.kept {
		if key.media == "sticker" && one.rows != nil {
			return one
		}
	}
	return nil
}

// A sticker is a picture as large as its box, see-through where it shows nothing.
func TestStickerShows(t *testing.T) {
	h, screen := stickerHarness(t, "", "image/webp", inHistory, onItself)
	h.wait("no picture", func() bool { return h.drawnSticker() != nil })
	if len(screen.sizes) != 1 || screen.cells[0] != stickerBox || screen.sizes[0] != image.Pt(200, 200) {
		t.Fatalf("sent as %v for %v", screen.sizes, screen.cells)
	}
	if _, _, _, corner := screen.last.At(2, 2).RGBA(); corner != 0 {
		t.Error("the corner is not transparent")
	}
	if r, g, _, a := screen.last.At(100, 100).RGBA(); r != 0xffff || g != 0 || a != 0xffff {
		t.Error("the middle is not red")
	}
	if _, reels := screen.sent(); reels != 0 {
		t.Error("it plays, with one frame")
	}
	// With no pictures in the history there are none of stickers either.
	h, screen = stickerHarness(t, "", "image/webp", preferences.Terminal{}, onItself)
	h.want(h.draw(), "[Стикер]")
	if len(h.a.pictures.kept) != 0 {
		t.Error("it is drawn, not asked for")
	}
}

// Both kinds that move show by a frame at first and then play; the setting has
// them stand still, shown as before.
func TestStickerPlays(t *testing.T) {
	for name, mime := range map[string]string{"sample.tgs": "application/x-tgsticker", "circle.webm": "video/webm"} {
		h, screen := stickerHarness(t, name, mime, inHistory, onItself)
		h.wait(name+" does not play", func() bool { one := h.reelOf(); return one != nil && one.reel.whole && one.rows != nil })
		want := map[string]int{"sample.tgs": 30, "circle.webm": 10}[name]
		if n, _ := screen.sent(); n != want || screen.passing || len(screen.sizes) != 1 {
			t.Errorf("%s: %d frames, passing %v, %d stills", name, n, screen.passing, len(screen.sizes))
		}
		// What it takes of the terminal, not what it might have.
		if one := h.reelOf(); one.reel.room != want*4*200*200 {
			t.Errorf("%s: takes %d", name, one.reel.room)
		}
		if h.a.stickers.playing != 0 {
			t.Errorf("%s: %d decoders left open", name, h.a.stickers.playing)
		}

		still := inHistory
		still.StillStickers = true
		h, screen = stickerHarness(t, name, mime, still, onItself)
		h.wait(name+" does not show still", func() bool { return h.drawnSticker() != nil })
		if _, reels := screen.sent(); reels != 0 || len(screen.sizes) != 1 {
			t.Errorf("%s turned off: %d reels, %d stills", name, reels, len(screen.sizes))
		}
	}
}

// By characters what a sticker does not show is left to the terminal; by sixels
// it is over the color behind the text, and left to characters without one.
func TestStickerWithoutKitty(t *testing.T) {
	h, _ := stickerHarness(t, "sample.tgs", "application/x-tgsticker", inHistory, nil)
	h.wait("nothing is drawn", func() bool { return h.drawnSticker() != nil })
	h, _ = stickerHarness(t, "", "image/webp", inHistory, nil)
	h.wait("nothing is drawn", func() bool { return h.drawnSticker() != nil })
	rows := h.drawnSticker().rows
	if corner := rows[0][0]; corner.text != " " || corner.style != plain {
		t.Errorf("the corner is %q", corner.text)
	}
	middle := rows[len(rows)/2][len(rows[0])/2]
	if fg, bg, _ := middle.style.Decompose(); fg == tcell.ColorDefault && bg == tcell.ColorDefault {
		t.Error("the middle has no color")
	}
	if n := blocks(h.draw()); n == 0 {
		t.Error("no blocks on the screen")
	}

	ground := color.RGBA{10, 20, 30, 255}
	h, screen := stickerHarness(t, "", "image/webp", inHistory, func(s *pixelScreen) tcell.Screen { return groundScreen{sixelScreen{s}, ground} })
	h.wait("no sixels", func() bool {
		screen.mu.Lock()
		defer screen.mu.Unlock()
		return len(screen.sizes) == 1
	})
	if r, g, b, a := screen.last.At(2, 2).RGBA(); r>>8 != 10 || g>>8 != 20 || b>>8 != 30 || a != 0xffff {
		t.Error("the corner is not the ground")
	}
	h, screen = stickerHarness(t, "", "image/webp", inHistory, func(s *pixelScreen) tcell.Screen { return groundScreen{sixelScreen{s}, nil} })
	h.wait("not refused", func() bool {
		for _, one := range h.a.pictures.kept {
			if errors.Is(one.err, errNoGround) {
				return true
			}
		}
		return false
	})
	if s := h.draw(); blocks(s) == 0 || len(screen.sizes) != 0 {
		t.Errorf("without a ground:\n%s", s)
	}
}

// The edge of a sticker by characters is over the color behind the text; where
// that is not told, what it shows little in is left out, for no black to frame
// it.
func TestStickerEdge(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		for x := range 10 {
			im.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	// The second cell shows a quarter, the others nothing.
	for _, ground := range []color.Color{nil, color.RGBA{0, 0, 255, 255}} {
		row := stickerRows(im, image.Pt(4, 1), 1<<24, ground)[0]
		if empty := row[1].style == plain; empty != (ground == nil) || row[0].style == plain || row[2].style != plain || row[3].style != plain {
			t.Errorf("over %v: %+v", ground, row)
		}
	}
}

// A film goes on from a step, and the decoders stay while one is open.
func TestStickerFilm(t *testing.T) {
	data, err := os.ReadFile("../../../assets/stickers/sample.tgs")
	if err != nil {
		t.Fatal(err)
	}
	var s stickers
	defer s.close()
	ctx := context.Background()
	f, err := s.film(ctx, filmSource{sticker: &model.MessageMedia{ID: "a", MIMEType: "application/x-tgsticker"}, data: data, size: image.Pt(40, 20)}, 28)
	if err != nil {
		t.Fatal(err)
	}
	if s.close(); s.lottie == nil {
		t.Error("the decoder of one that plays is let go of")
	}
	n := 0
	for ; ; n++ {
		im, err := f.next(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || im.Bounds().Size() != image.Pt(40, 20) {
			t.Fatalf("frame %d: %v", n, err)
		}
	}
	if n != 2 {
		t.Errorf("%d frames from the 29th of 30 on", n)
	}
	f.close()
	if s.close(); s.lottie != nil {
		t.Error("the decoder is kept")
	}
}
