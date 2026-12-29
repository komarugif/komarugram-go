// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"image"
	"io"
	"os"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/terminal"
	"komarugram/internal/testenv"
)

// testFilm is a GIF of so many frames, broken at one of them unless that is 0.
type testFilm struct{ at, frames, broken int }

func (f *testFilm) next(context.Context) (image.Image, error) {
	switch {
	case f.broken > 0 && f.at == f.broken:
		return nil, errors.New("broken")
	case f.at >= f.frames:
		return nil, io.EOF
	}
	f.at++
	return image.NewRGBA(image.Rect(0, 0, 8, 8)), nil
}

func (f *testFilm) close() {}

// gifStore has the file of any GIF.
type gifStore struct{ *oneStore }

func (gifStore) Media(context.Context, model.Message) ([]byte, error) { return []byte("gif"), nil }

// gifHarness has a chat of one GIF, of a length, open on a terminal with
// pictures among the messages. Its film has so many frames.
func gifHarness(t *testing.T, media model.MessageMedia, of testFilm, on func(*pixelScreen) tcell.Screen) (*harness, *pixelScreen) {
	var screen *pixelScreen
	media.ID, media.MIMEType, media.Width, media.Height = "gif", "video/mp4", 320, 240
	store := gifStore{&oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Kind: model.MessageGIF, Media: &media}}}}
	h := newHarnessOn(t, store, nil, func(s *terminal.Screen) tcell.Screen {
		screen = &pixelScreen{Screen: s}
		return on(screen)
	})
	h.a.film = func(filmSource) (openFilm, func(), error) {
		return func(_ context.Context, at time.Duration) (film, error) {
			f := of
			f.at = int(at / motionStep)
			return &f, nil
		}, func() {}, nil
	}
	h.a.Preferences.SetTerminal(preferences.Terminal{PicturesInHistory: true})
	h.open("Мама")
	return h, screen
}

func onItself(s *pixelScreen) tcell.Screen { return s }

// wait draws until ok, as what goes on aside comes.
func (h *harness) wait(what string, ok func() bool) {
	h.t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); {
		select {
		case f := <-h.done:
			f()
			h.draw()
		case <-time.After(5 * time.Millisecond):
		}
		if time.Now().After(end) {
			one := h.reelOf()
			h.t.Fatalf("%s: %+v\n%s", what, one, h.draw())
		}
	}
}

// reelOf is the GIF there is, nil for none.
func (h *harness) reelOf() *picture {
	for _, one := range h.a.pictures.kept {
		if one.reel != nil {
			return one
		}
	}
	return nil
}

// A GIF is sent once, and goes round by the clock of the emoji; out of the
// screen it stays with the terminal, which has it whole.
func TestGIFPlays(t *testing.T) {
	h, screen := gifHarness(t, model.MessageMedia{Duration: 2 * time.Second}, testFilm{frames: 20}, onItself)
	h.wait("it is not sent whole", func() bool { one := h.reelOf(); return one != nil && one.reel.whole && one.rows != nil })
	if frames, reels := screen.sent(); frames != 20 || reels != 1 || screen.passing || screen.ended != 1 {
		t.Errorf("%d frames of %d sent, passing %v, %d ended", frames, reels, screen.passing, screen.ended)
	}
	if !h.due() || len(screen.steps) == 0 {
		t.Error("it stands still")
	}
	h.a.chat = nil
	h.draw()
	if h.reelOf() == nil {
		t.Error("let go of whole")
	}
	h.open("Мама")
	if frames, reels := screen.sent(); frames != 20 || reels != 1 {
		t.Errorf("sent again: %d frames of %d", frames, reels)
	}
	h.a.Preferences.SetTerminal(preferences.Terminal{PicturesInHistory: true, StillGIFs: true})
	shown := h.draw()
	h.draw()
	if one := h.reelOf(); one.used > h.a.pictures.frame {
		t.Errorf("it plays turned off:\n%s", shown)
	}
}

// A GIF too long to be kept is sent as it plays, round and round, and let go
// of as it leaves the screen.
func TestLongGIFPasses(t *testing.T) {
	h, screen := gifHarness(t, model.MessageMedia{Duration: time.Hour}, testFilm{frames: 12}, onItself)
	h.wait("nothing is sent", func() bool { n, _ := screen.sent(); return n == 5 })
	if !screen.passing || h.reelOf().reel.room != 0 {
		t.Error("it is kept")
	}
	screen.mu.Lock()
	screen.played = 25
	screen.mu.Unlock()
	h.wait("it ends", func() bool { n, _ := screen.sent(); return n == 30 })
	freed := screen.freed
	h.a.chat = nil
	h.draw()
	if h.reelOf() != nil || screen.freed == freed {
		t.Error("it goes on out of sight")
	}
}

// One whose length is not told, or that is broken, shows what there is.
func TestGIFOfUnknownLength(t *testing.T) {
	h, screen := gifHarness(t, model.MessageMedia{}, testFilm{frames: 9, broken: 6}, onItself)
	h.wait("it is not shown", func() bool { one := h.reelOf(); return one != nil && one.reel.whole })
	if n, _ := screen.sent(); n != 6 || screen.passing {
		t.Errorf("%d frames, passing %v", n, screen.passing)
	}
	// With none at all it is as if there was no picture.
	h, screen = gifHarness(t, model.MessageMedia{}, testFilm{}, onItself)
	h.wait("no error", func() bool { one := h.reelOf(); return one != nil && one.err != nil })
	h.draw()
	if n, _ := screen.sent(); n != 0 {
		t.Errorf("%d frames", n)
	}
}

// By sixels, and where the store gives it in parts alone, it stands still.
func TestGIFStandsStill(t *testing.T) {
	h, screen := gifHarness(t, model.MessageMedia{}, testFilm{frames: 9}, func(s *pixelScreen) tcell.Screen { return sixelScreen{s} })
	h.draw()
	if _, reels := screen.sent(); reels != 0 {
		t.Error("it plays by sixels")
	}
	h, screen = gifHarness(t, model.MessageMedia{Size: model.MaxMediaBytes + 1}, testFilm{frames: 9}, onItself)
	h.draw()
	if _, reels := screen.sent(); reels != 0 {
		t.Error("it plays, as large as a video")
	}
}

// A GIF opens over the chat, as a photo does, where it plays.
func TestGIFOpensOverTheChat(t *testing.T) {
	h, _ := gifHarness(t, model.MessageMedia{}, testFilm{frames: 9}, onItself)
	h.a.Preferences.SetTerminal(preferences.Terminal{})
	windows := 0
	h.a.Viewable = func(model.Message) bool { return true }
	h.a.View = func(Store, model.Message, []model.Message) error { windows++; return nil }
	h.press(ctrlO)
	if h.a.shown == nil || windows != 0 {
		t.Fatalf("shown %v, in %d windows", h.a.shown, windows)
	}
	h.wait("it does not play", func() bool { one := h.reelOf(); return one != nil && one.rows != nil })
	h.press(enter)
	h.a.Preferences.SetTerminal(preferences.Terminal{StillGIFs: true})
	h.press(ctrlO)
	if h.a.shown != nil || windows != 1 {
		t.Errorf("shown %v, in %d windows", h.a.shown, windows)
	}
}

// The terminal keeps so much: GIFs not shown give way, those shown do not.
func TestReelsGiveWay(t *testing.T) {
	p := newPictures()
	add := func(name string, room int, used uint64) {
		p.kept[pictureKey{media: name}] = &picture{used: used, reel: &reel{room: room, whole: true}}
	}
	p.before = 10
	add("old", mostReel, 1)
	add("older", mostReel, 2)
	add("shown", mostReel, 12)
	if !p.makeRoom(mostReel) || len(p.kept) != 2 || p.kept[pictureKey{media: "old"}] != nil {
		t.Errorf("%d left", len(p.kept))
	}
	add("shown too", mostReel, 13)
	add("and this", mostReel, 14)
	if p.makeRoom(mostReel) || len(p.kept) != 3 {
		t.Errorf("room for more than there is, %d left", len(p.kept))
	}
}

// Both decoders give a frame for each step, from any of them on, and an end.
func TestFilms(t *testing.T) {
	data, err := os.ReadFile("../../../pkg/mp4/testdata/opus.mp4")
	if err != nil {
		t.Fatal(err)
	}
	decode := func(t *testing.T, sandbox bool) {
		var f films
		defer f.close()
		size := image.Pt(80, 60)
		open, release, err := f.source(filmSource{data: data, size: size, sandbox: sandbox})
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		count := func(at time.Duration) (n int) {
			film, err := open(context.Background(), at)
			if err != nil {
				t.Fatal(err)
			}
			defer film.close()
			for {
				im, err := film.next(context.Background())
				if errors.Is(err, io.EOF) {
					return n
				}
				if err != nil || im.Bounds().Size() != size {
					t.Fatalf("frame %d: %v", n, err)
				}
				n++
			}
		}
		all := count(0)
		if rest := count(2 * motionStep); all < 9 || all > 11 || rest < all-3 || rest > all-1 {
			t.Errorf("%d frames, %d from the third on", all, rest)
		}
	}
	t.Run("sandbox", func(t *testing.T) {
		if os.Getenv("KOMARUGRAM_AVCDEC") == "" {
			t.Skip("KOMARUGRAM_AVCDEC is not set")
		}
		decode(t, true)
	})
	t.Run("FFmpeg", func(t *testing.T) {
		testenv.Integration(t, "FFmpeg")
		decode(t, false)
	})
}
