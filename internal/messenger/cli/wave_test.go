// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/preferences"
	"komarugram/internal/terminal"
)

// waveScreen is a screen in pixels with Braille.
type waveScreen struct{ *pixelScreen }

func (waveScreen) Braille() bool { return true }

// spoiledPhoto is a chat with a photo under a spoiler, on a clock of the test's,
// and what of the photo's cells is dust.
func spoiledPhoto(t *testing.T, on func(*terminal.Screen) tcell.Screen) (h *harness, now *time.Time, dust func() (n int, near, far bool)) {
	store := newPhotoStore(t, 1, 1)
	store.messages[0].MediaSpoiler = true
	clock := testNow
	h = newHarnessOn(t, store, func(o *Options) {
		o.Now = func() time.Time { return clock }
		o.Preferences.SetTerminal(preferences.Terminal{PicturesInHistory: true})
	}, on)
	h.open("Мама")
	left, top, _, _ := h.a.history.GetRect()
	return h, &clock, func() (n int, near, far bool) {
		h.draw()
		area, seen := h.a.chat.media[0][0], h.a.chat.visible()[0]
		size := image.Pt(h.a.chat.rows[0][area.picture.Y].width()-area.picture.X, area.at.Max.Y-area.picture.Y)
		at := func(x, y int) bool {
			r, _, _, _ := h.screen.GetContent(left+1+area.picture.X+x, top+1+seen.start+area.picture.Y+y)
			return isDust(r)
		}
		for y := range size.Y {
			for x := range size.X {
				if at(x, y) {
					n++
				}
			}
		}
		return n, at(1, 1), at(size.X-1, size.Y-1)
	}
}

// clickPhoto clicks on the cell of the photo one from its corner.
func (h *harness) clickPhoto() {
	left, top, _, _ := h.a.history.GetRect()
	area, seen := h.a.chat.media[0][0], h.a.chat.visible()[0]
	h.click(left+1+area.picture.X+1, top+1+seen.start+area.picture.Y+1)
}

// A click on a covered picture uncovers it from there on, once it has come.
func TestWaveUncoversAPicture(t *testing.T) {
	h, now, dust := spoiledPhoto(t, func(s *terminal.Screen) tcell.Screen { return brailleScreen{s} })
	all, _, _ := dust()
	if all < 100 {
		t.Fatalf("%d cells of dust", all)
	}
	was := h.a.chat.media[0][0].at
	h.clickPhoto()
	*now = now.Add(10 * time.Second)
	if n, _, _ := dust(); n != all || h.a.shown != nil {
		t.Fatalf("%d of %d cells are covered before the picture has come", n, all)
	}
	h.settle()
	if n, _, _ := dust(); n != all || !h.a.waving {
		t.Fatalf("%d of %d cells are covered as the wave starts", n, all)
	}
	*now = now.Add(150 * time.Millisecond)
	last, near, far := dust()
	if near || !far || last >= all {
		t.Errorf("under way %d of %d cells are covered, near %v, far %v", last, all, near, far)
	}
	steps := 1
	for ; last > 0 && steps < 100; steps++ {
		*now = now.Add(frameTime)
		n, _, _ := dust()
		if n > last {
			t.Errorf("%d cells are covered after %d", n, last)
		}
		last = n
	}
	if took := time.Duration(steps) * frameTime; took < 200*time.Millisecond || took > waveLong+2*frameTime {
		t.Errorf("it took %v", took)
	}
	*now = now.Add(frameTime)
	if screen := h.draw(); blocks(screen) < 100 || h.a.waving || len(h.a.chat.waves) != 0 {
		t.Errorf("the wave goes on: %v\n%s", h.a.waving, screen)
	}
	if got := h.a.chat.media[0][0].at; got != was {
		t.Errorf("the picture is at %v, was at %v", got, was)
	}
	// Covered again, it is at once.
	h.press(up, ctrlP)
	if n, _, _ := dust(); n != all {
		t.Errorf("%d of %d cells are covered again", n, all)
	}
}

// Where pictures are in pixels the wave goes over one of characters, and the
// sharp one comes in its place when the wave is over, not before.
func TestWaveThenPixels(t *testing.T) {
	var screen *pixelScreen
	h, now, dust := spoiledPhoto(t, func(s *terminal.Screen) tcell.Screen {
		screen = &pixelScreen{Screen: s}
		return waveScreen{screen}
	})
	cellOf, _ := new(terminal.Graphic).Cell(0, 0)
	pixels := func(screen string) int { return strings.Count(screen, cellOf[:len("\U0010eeee")]) }
	h.press(up, ctrlP)
	h.settle() // The rough one,
	h.draw()   // with which the wave starts and the sharp one is asked for.
	*now = now.Add(200 * time.Millisecond)
	if n, _, _ := dust(); n == 0 {
		t.Error("nothing is covered under way")
	}
	*now = now.Add(waveLong)
	if s := h.draw(); blocks(s) < 100 || pixels(s) != 0 {
		t.Errorf("without the sharp picture yet:\n%s", s)
	}
	h.settle()
	if s := h.draw(); blocks(s) != 0 || pixels(s) < 100 || len(screen.sizes) != 1 {
		t.Errorf("the sharp picture did not come, %d sent:\n%s", len(screen.sizes), s)
	}

	// Come while the wave goes, it waits.
	h.press(ctrlP, ctrlP)
	*now = now.Add(200 * time.Millisecond)
	if s := h.draw(); pixels(s) != 0 || !h.a.waving {
		t.Errorf("the sharp picture is there under the wave:\n%s", s)
	}
	*now = now.Add(waveLong)
	if s := h.draw(); pixels(s) < 100 || h.a.waving {
		t.Errorf("the sharp picture is not there after it:\n%s", s)
	}
}

// Turned off with the dust, the picture is uncovered at once.
func TestNoWaveWithoutDust(t *testing.T) {
	h, _, _ := spoiledPhoto(t, func(s *terminal.Screen) tcell.Screen { return brailleScreen{s} })
	h.a.Preferences.SetTerminal(preferences.Terminal{PicturesInHistory: true, StillSpoilers: true})
	h.draw()
	h.clickPhoto()
	h.settle()
	if s := h.draw(); blocks(s) < 100 || h.a.waving || strings.ContainsRune(s, spoilerMark) {
		t.Errorf("not uncovered at once:\n%s", s)
	}
}
